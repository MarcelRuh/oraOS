package lxc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"oraos/internal/notify"
	"oraos/internal/svc"
)

type Backup struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
	Size    int64     `json:"size"`
}
type manifest struct {
	Backup
	Instance string
	Pool     string
	Auto     bool
	SHA256   string
}

var idRE = regexp.MustCompile("^[a-z2-7]{26}$")

func (s *Service) manifest(id string) (manifest, error) {
	var m manifest
	if !idRE.MatchString(id) {
		return m, invalid()
	}
	dir := filepath.Join(s.dir, id)
	b, err := os.ReadFile(filepath.Join(dir, "info.json"))
	if errors.Is(err, os.ErrNotExist) {
		return m, absent()
	}
	if err != nil {
		return m, err
	}
	if err = json.Unmarshal(b, &m); err != nil {
		return m, err
	}
	if m.ID != id || !nameRE.MatchString(m.Name) || m.Size <= 0 || len(m.SHA256) != 64 ||
		(m.Pool != "oraos-local" && singleID(m.Pool) == "" && (!strings.HasPrefix(m.Pool, "oraos-zfs-") || !zName.MatchString(strings.TrimPrefix(m.Pool, "oraos-zfs-")))) {
		return m, invalid()
	}
	return m, nil
}
func (s *Service) history() ([]manifest, error) {
	dirs, err := os.ReadDir(s.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var out []manifest
	for _, d := range dirs {
		if d.IsDir() && idRE.MatchString(d.Name()) {
			m, err := s.manifest(d.Name())
			if err != nil {
				if s.log != nil {
					s.log.Warn("Unlesbare LXC-Sicherung übersprungen", "id", d.Name(), "error", err)
				}
				continue
			}
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, nil
}
func (s *Service) backups() ([]Backup, error) {
	all, err := s.history()
	out := make([]Backup, 0, len(all))
	for _, m := range all {
		out = append(out, m.Backup)
	}
	return out, err
}

func syncPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func (s *Service) removeBackup(id string) error {
	if !idRE.MatchString(id) {
		return invalid()
	}
	tmp := filepath.Join(s.dir, ".delete-"+token())
	if err := os.Rename(filepath.Join(s.dir, id), tmp); err != nil {
		return err
	}
	if err := syncPath(s.dir); err != nil {
		return err
	}
	return os.RemoveAll(tmp)
}

func (s *Service) backup(ctx context.Context, x instance, auto bool) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	if err := s.preflight(ctx, x); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(s.dir, ".new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	id := token()
	path := "/instances/" + x.Name + "/backups"
	name := "oraos-" + id
	if err = s.change(ctx, "POST", scoped(path), object{"name": name, "instance_only": true, "optimized_storage": false,
		"compression_algorithm": "gzip", "expires_at": time.Now().UTC().Add(4 * time.Hour)}); err != nil {
		return err
	}
	path += "/" + name
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := s.change(clean, "DELETE", scoped(path), nil); err != nil && s.log != nil {
			s.log.Warn("Befristeten Incus-Export aufräumen", "error", err)
		}
	}()
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint+scoped(path+"/export"), nil)
	if err != nil {
		return err
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("Incus-Export: %d", resp.StatusCode)
	}
	free, err := spaceAt(s.dir)
	if err != nil {
		return err
	}
	if free == 0 || resp.ContentLength > free {
		return noSpace()
	}
	f, err := os.OpenFile(filepath.Join(tmp, "backup.tar.gz"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, free+1))
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if size > free {
		return noSpace()
	}
	if size == 0 {
		return io.ErrUnexpectedEOF
	}
	m := manifest{Backup: Backup{id, x.Name, time.Now().UTC(), size}, Pool: x.Devices["root"]["pool"], Instance: x.Config["volatile.uuid"], Auto: auto, SHA256: fmt.Sprintf("%x", h.Sum(nil))}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(tmp, "info.json"), data, 0600); err != nil {
		return err
	}
	if err = syncPath(filepath.Join(tmp, "info.json")); err != nil {
		return err
	}
	if err = syncPath(tmp); err != nil {
		return err
	}
	if err = os.Rename(tmp, filepath.Join(s.dir, id)); err != nil {
		return err
	}
	return syncPath(s.dir)
}

func (s *Service) prepareBackup(ctx context.Context, q Request) (string, func() error, error) {
	m, err := s.manifest(q.Name)
	if err != nil {
		return "", nil, err
	}
	dir := filepath.Join(s.dir, m.ID)
	if q.Action == "delete-backup" {
		return m.SHA256, func() error { return s.removeBackup(m.ID) }, nil
	}
	if !nameRE.MatchString(q.Target) {
		return "", nil, invalid()
	}
	return m.SHA256, func() error {
		f, err := os.OpenFile(filepath.Join(dir, "backup.tar.gz"), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		damaged := svc.Conflict("lxc_checksum", "Die Sicherung ist unvollständig oder beschädigt.")
		if !info.Mode().IsRegular() || info.Size() != m.Size {
			return damaged
		}
		sum := sha256.New()
		n, err := io.Copy(sum, svc.ContextReader(ctx, f))
		if err != nil {
			return err
		}
		if n != m.Size || fmt.Sprintf("%x", sum.Sum(nil)) != m.SHA256 {
			return damaged
		}
		if _, err = f.Seek(0, 0); err != nil {
			return err
		}
		required := svc.Conflict("lxc_restore_pool", "Der ursprüngliche Incus-Speicher fehlt. Lege zuerst einen Container auf demselben Speicher an und prüfe das Netzwerk.")
		if err = s.project(ctx, false); errors.Is(err, missing) {
			return required
		} else if err != nil {
			return err
		}
		driver := "zfs"
		if m.Pool == "oraos-local" {
			driver = "dir"
		}
		if id := singleID(m.Pool); id != "" {
			err = s.ensureSingle(ctx, id, false)
		} else {
			err = s.ensure(ctx, "storage-pools", m.Pool, fields{}, driver, false)
		}
		if errors.Is(err, missing) {
			return required
		} else if err != nil {
			return err
		}
		path := scoped("/instances/" + q.Target)
		var x instance
		if err = s.get(ctx, path, &x); err == nil {
			return svc.Conflict("lxc_exists", "Dieser Name ist bereits vergeben.")
		} else if !errors.Is(err, missing) {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, "POST", endpoint+scoped("/instances"), io.LimitReader(f, n))
		if err != nil {
			return err
		}
		req.ContentLength = n
		req.Header.Set("Content-Type", "application/octet-stream")
		// Unter dem Zielnamen erst sichtbar machen, nachdem MAC, UUID,
		// Netz und Autostart sicher von der Quelle getrennt sind.
		key := token()
		stage := stagePrefix + key
		path = scoped("/instances/" + stage)
		marker := filepath.Join(s.dir, markerPrefix+key)
		if err := os.Mkdir(marker, 0700); err != nil {
			return err
		}
		if err := syncPath(s.dir); err != nil {
			return err
		}
		req.Header.Set("X-Incus-name", stage)
		req.Header.Set("X-Incus-pool", m.Pool)
		resp, err := s.http.Do(req)
		if err != nil {
			return err
		}
		r, err := response(resp)
		if err != nil {
			return err
		}
		if err = s.wait(ctx, r); err != nil {
			return err
		}
		defer s.cleanImport(key)
		if err = s.get(ctx, path, &x); err != nil {
			return err
		}
		if x.Name != stage || !x.managedGuest() || x.Status != "Stopped" {
			return absent()
		}
		// Incus 6 übernimmt beim Import selbst unter neuem Namen UUID und
		// MAC. Auslassen würde bei PUT die alte volatile-Adresse behalten.
		resetNetwork(x.Devices, x.Config)
		id := uuid.New()
		x.Config["volatile.uuid"] = id.String()
		x.Config["volatile.uuid.generation"] = id.String()
		x.Config["volatile.eth0.hwaddr"] = net.HardwareAddr(append([]byte{0x02}, id[:5]...)).String()
		if err := s.change(ctx, "PUT", path, object{"profiles": []string{}, "config": x.Config, "devices": x.Devices}); err != nil {
			return err
		}
		return s.change(ctx, "POST", path, object{"name": q.Target})
	}, nil
}

// Ein fester Zeitpunkt pro Nacht mit Nachholen im selben Zeitfenster.
// Nur nach erfolgreichem Export alte automatische Sicherungen entfernen.
func (s *Service) Run(ctx context.Context, location func(context.Context) *time.Location) {
	if s.dev {
		return
	}
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	var warned string
	for {
		s.cleanImports()
		now := time.Now().In(location(ctx))
		if now.Hour() == 3 {
			if err := s.scheduled(ctx, now); err != nil && ctx.Err() == nil {
				if s.log != nil {
					s.log.Error("LXC-Sicherungsplan", "error", err)
				}
				if date := now.Format(time.DateOnly); s.Notify != nil && warned != date {
					s.Notify(ctx, notify.Warning, "LXC-Sicherung fehlgeschlagen", "Prüfe den freien Platz und die Sicherungen unter Virtualisierung. Details stehen im Systemprotokoll.", "backup")
					warned = date
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Für den Tageslauf zählt eine Metadatei allein nicht als Sicherung.
// Beschädigte Einträge bleiben über die Liste löschbar. Die vollständige
// Prüfsumme wird wie bisher vor einem Import geprüft.
func (s *Service) scheduledHistory() ([]manifest, error) {
	history, err := s.history()
	if err != nil {
		return nil, err
	}
	valid := make([]manifest, 0, len(history))
	for _, m := range history {
		if !m.Auto {
			continue
		}
		info, err := os.Lstat(filepath.Join(s.dir, m.ID, "backup.tar.gz"))
		if err != nil || !info.Mode().IsRegular() || info.Size() != m.Size {
			if s.log != nil {
				s.log.Warn("Unvollständige automatische LXC-Sicherung", "id", m.ID, "error", err)
			}
			continue
		}
		valid = append(valid, m)
	}
	return valid, nil
}

// history ist nach Erstellungszeit absteigend sortiert. Sicherungen
// früherer gleichnamiger Gäste und manuelle Exporte immer behalten.
func retention(history []manifest, x instance, now time.Time) ([]string, bool) {
	var old []string
	for _, m := range history {
		if !m.Auto || m.Name != x.Name || m.Instance != x.Config["volatile.uuid"] {
			continue
		}
		if m.Created.In(now.Location()).Format(time.DateOnly) == now.Format(time.DateOnly) {
			return nil, false
		}
		old = append(old, m.ID)
	}
	if len(old) <= 6 || x.Config["volatile.uuid"] == "" {
		return nil, true
	}
	return old[6:], true
}
func (s *Service) scheduled(ctx context.Context, now time.Time) error {
	if !s.busy.CompareAndSwap(false, true) {
		return nil
	}
	defer s.busy.Store(false)
	if err := s.project(ctx, false); err != nil {
		if errors.Is(err, missing) {
			return nil
		}
		return err
	}
	all, err := s.instances(ctx)
	if err != nil {
		return err
	}
	// Der Dienst hält die Aktionssperre. Jeder Gast wird genau einmal
	// verarbeitet, deshalb genügt eine gemeinsame Bestandsaufnahme.
	var history []manifest
	var problems []error
	saved := 0
	for _, x := range all {
		if !x.view().Daily {
			continue
		}
		if history == nil {
			history, err = s.scheduledHistory()
			if err != nil {
				return err
			}
		}
		old, due := retention(history, x, now)
		if !due {
			continue
		}
		q := Request{Name: x.Name, Action: "daily"}
		if err = s.audit(ctx, svc.System, q, "started"); err != nil {
			return err
		}
		job, cancel := context.WithTimeout(ctx, time.Hour)
		err = s.backup(job, x, true)
		cancel()
		if err != nil {
			_ = s.audit(ctx, svc.System, q, "failed")
			problems = append(problems, err)
			continue
		}
		saved++
		_ = s.audit(ctx, svc.System, q, "done")
		for _, id := range old {
			if err = s.removeBackup(id); err != nil {
				problems = append(problems, err)
			}
		}
	}
	if saved > 0 && len(problems) == 0 && ctx.Err() == nil && s.Notify != nil {
		s.Notify(ctx, notify.Info, "LXC-Sicherung fertig", fmt.Sprintf("Gesicherte Container: %d.", saved), "backup")
	}
	return errors.Join(problems...)
}
