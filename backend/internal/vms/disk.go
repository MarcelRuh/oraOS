package vms

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

// Wird orad während einer Kopie beendet, kann sonst die vollständige
// Platzreservierung unsichtbar zurückbleiben. Nur eigene Zwischenordner
// vor dem ersten Zugriff aufräumen. Veröffentlichte VMs haben andere Namen.
var staging = regexp.MustCompile("^[.](create-[0-9]{1,10}|delete-[0-9a-f]{16})$")

func cleanupInterrupted(dir string) {
	dirs, err := os.ReadDir(dir)
	if err != nil {
		slog.Warn("VM-Zwischenordner nicht lesbar", "err", err)
		return
	}
	for _, d := range dirs {
		if d.IsDir() && vmID.MatchString(d.Name()) {
			if err := finishGrowth(filepath.Join(dir, d.Name())); err != nil {
				slog.Warn("VM-Vergrößerung nicht abgeschlossen", "id", d.Name(), "err", err)
			}
		}
		if d.IsDir() && staging.MatchString(d.Name()) {
			if err := os.RemoveAll(filepath.Join(dir, d.Name())); err != nil {
				slog.Warn("VM-Zwischenordner nicht entfernt", "name", d.Name(), "err", err)
			}
		}
	}
}

// Dateien erst nach vollständigem Schreiben veröffentlichen.
func save(dir, name string, b []byte) error {
	f, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

func config(dir string, c Config) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return save(dir, "config.json", b)
}

func copyISO(ctx context.Context, src *os.File, fi os.FileInfo, dest string) error {
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	for left := fi.Size(); left > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.CopyN(f, src, min(left, 8<<20))
		if err != nil {
			return err
		}
		left -= n
	}
	after, err := src.Stat()
	if err != nil {
		return err
	}
	if after.Size() != fi.Size() || !after.ModTime().Equal(fi.ModTime()) {
		return errors.New("ISO während des Kopierens geändert")
	}
	return f.Sync()
}

// Die Gruppe kvm kann den privaten VM-Ordner (0700) nicht betreten.
// systemd bindet nur die Dateien der jeweiligen Instanz in deren Dienst ein.
func grantDisk(dir, name string, mode os.FileMode) error {
	group, err := user.LookupGroup("kvm")
	if err != nil {
		return svc.Internal("Die Systemgruppe kvm fehlt.", err)
	}
	gid, err := strconv.Atoi(group.Gid)
	if err != nil || gid <= 0 {
		return svc.Internal("Ungültige Gruppe für den VM-Dienst.", err)
	}
	path := filepath.Join(dir, name)
	if err := os.Chown(path, 0, gid); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

func allocate(path string, size int64) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	// Voll reservieren, damit ein Gast später nicht die Systemplatte füllt.
	if err := unix.Fallocate(int(f.Fd()), 0, 0, size); err != nil {
		return err
	}
	return f.Sync()
}

// Windows-Installationsmedien sind teils reine UDF-Abbilder mit einer
// eigenen Erkennungsfolge. Der Test verspricht keine Bootfähigkeit.
func installationImage(src io.ReaderAt, windows bool) bool {
	var header [6]byte
	if _, err := src.ReadAt(header[:], 16*2048); err != nil {
		return false
	}
	switch string(header[1:]) {
	case "CD001":
		return true
	case "BEA01":
		if !windows {
			return false
		}
		for sector := int64(17); sector < 24; sector++ {
			if _, err := src.ReadAt(header[:], sector*2048); err != nil {
				return false
			}
			switch string(header[1:]) {
			case "NSR02", "NSR03":
				return true
			case "TEA01":
				return false
			}
		}
	}
	return false
}

const (
	firmware     = "/usr/share/OVMF/OVMF_CODE_4M.ms.fd"
	firmwareVars = "/usr/share/OVMF/OVMF_VARS_4M.ms.fd"
)

// Nur bei der Erzeugung initialisieren. Ein stiller TPM-Tausch beim
// Start könnte den Zugriff auf eine verschlüsselte Gastplatte verlieren.
func initWindows(dir, source string) error {
	b, err := os.ReadFile(source)
	if err != nil || len(b) == 0 {
		return svc.Unavailable("vm_firmware", "Die UEFI-Vorlage fehlt. Prüfe das Paket ovmf.", err)
	}
	if err := save(dir, "uefi.fd", b); err != nil {
		return err
	}
	return save(dir, "tpm.bin", nil)
}

func (s *Service) Create(ctx context.Context, a plans.Actor, c Config) (VM, error) {
	if !s.create.TryLock() {
		return VM{}, busy()
	}
	defer s.create.Unlock()
	h := s.probe()
	if err := c.validate(h); err != nil {
		return VM{}, err
	}
	if c.Devices != "" {
		return VM{}, svc.Bad("vm_device", "Geräte lassen sich erst nach dem Anlegen der VM auswählen.")
	}
	download := remoteISO(c)
	if !download && (!strings.EqualFold(filepath.Ext(c.ISO), ".iso") || !filepath.IsAbs(c.ISO) || filepath.Clean(c.ISO) != c.ISO) {
		if strings.HasPrefix(c.ISO, "https:") {
			return VM{}, svc.Bad("vm_iso", "Verwende den direkten x64-ISO-Link von Microsoft.")
		}
		return VM{}, svc.Bad("vm_iso", "Wähle eine ISO-Datei aus „Dateien“.")
	}
	s.mu.Lock()
	if err := s.checkPower(); err != nil {
		s.mu.Unlock()
		return VM{}, err
	}
	existing, err := s.inventory()
	s.mu.Unlock()
	if err != nil {
		return VM{}, err
	}
	if len(existing) >= maxGuests {
		return VM{}, svc.Conflict("vm_limit", "Es sind schon 64 Maschinen angelegt.")
	}
	for _, other := range existing {
		if strings.EqualFold(other.Name, c.Name) {
			return VM{}, svc.Conflict("vm_exists", "Dieser Name wird bereits verwendet.")
		}
	}
	required := uint64(c.Disk)*gib + reserve
	var src *os.File
	var fi os.FileInfo
	if !download {
		src, fi, err = s.files.Open(ctx, c.ISO)
		if err != nil {
			return VM{}, err
		}
		defer src.Close()
		if fi.Size() > 16*gib {
			return VM{}, svc.Bad("vm_iso", "Das ISO-Abbild darf höchstens 16 GiB groß sein.")
		}
		if !installationImage(src, c.Template == "windows11") {
			return VM{}, svc.Bad("vm_iso", "Wähle ein bootfähiges x86-64-ISO-Abbild für diese Vorlage.")
		}
		required += uint64(fi.Size())
	}
	c.Storage = normalizeStorage(c.Storage)
	root, free, err := s.storage(c.Storage, h.Free, true)
	if err != nil {
		return VM{}, err
	}
	if free < required {
		return VM{}, svc.Conflict("vm_space", "Zu wenig Platz für die virtuelle Platte, die ISO-Kopie und 2 GiB Reserve auf dem gewählten Speicher.")
	}
	v := VM{ID: randomID(8), Config: c, State: "stopped"}
	v.MAC = macAddress(v.ID)
	err = s.audit(ctx, a, v, "create", "", func() error {
		dir, err := os.MkdirTemp(root, ".create-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if download {
			name, err := downloadISO(ctx, mediaClient(), c, filepath.Join(dir, "boot.iso"), free-required)
			if err != nil {
				return err
			}
			v.ISO = name
			_, remaining, err := s.storage(v.Storage, s.probe().Free, false)
			if err != nil {
				return err
			}
			if remaining < required {
				return svc.Conflict("vm_space", "Zu wenig Platz für die virtuelle Platte und 2 GiB Reserve.")
			}
		}
		if c.Template == "windows11" {
			if err := initWindows(dir, firmwareVars); err != nil {
				return err
			}
		}
		if err := allocate(filepath.Join(dir, "disk.raw"), int64(c.Disk)*gib); err != nil {
			return svc.Internal("Der Platz für die virtuelle Platte konnte nicht reserviert werden.", err)
		}
		if !download {
			if err := copyISO(ctx, src, fi, filepath.Join(dir, "boot.iso")); err != nil {
				return svc.Internal("Die ISO-Datei konnte nicht vollständig kopiert werden.", err)
			}
		}
		if err := config(dir, v.Config); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.publish(dir, v, false)
	})
	if err != nil {
		return VM{}, err
	}
	return v, nil
}

func (s *Service) eject(v VM) error {
	dir := filepath.Join(s.dir, v.ID)
	v.ISO = ""
	// Die Konfiguration zuerst ändern. Auch nach einem Abbruch bootet
	// die VM dann von der Festplatte. Das Original in Dateien bleibt erhalten.
	if err := config(dir, v.Config); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, "boot.iso")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return svc.Internal("Die ISO ist ausgeworfen, die Kopie konnte nicht gelöscht werden.", err)
	}
	return nil
}

func (s *Service) remove(id string) error {
	// Der Ordner verschwindet auf einmal aus dem Inventar.
	dir, storage, err := s.guestPath(id)
	if err != nil {
		return err
	}
	trash := filepath.Join(filepath.Dir(dir), ".delete-"+id)
	if err := os.Rename(dir, trash); err != nil {
		return err
	}
	if storage != "" {
		if err := os.Remove(filepath.Join(s.dir, id)); err != nil {
			return errors.Join(err, os.Rename(trash, dir))
		}
	}
	// Ohne den Ordner gibt es die Instanz nicht mehr; ihre Kennung ist einmalig.
	return errors.Join(os.RemoveAll(trash), s.removeDeviceRules(id))
}
