package vms

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

// Clone legt eine unabhängige Kopie einer ausgeschalteten VM an: neue Kennung
// und MAC, eigene Dateien. Autostart, LAN-Anschluss und Geräte bleiben beim
// Original, damit nicht zwei gleiche Gäste im Netz stehen. Snapshots liegen in
// eigenen Archiven und gehören ebenfalls nur dem Original.
func (s *Service) Clone(ctx context.Context, a plans.Actor, id, name string) (VM, error) {
	return s.CloneTo(ctx, a, id, name, "")
}

func (s *Service) CloneTo(ctx context.Context, a plans.Actor, id, name, storage string) (VM, error) {
	if err := adminOnly(a); err != nil {
		return VM{}, err
	}
	if !s.create.TryLock() {
		return VM{}, busy()
	}
	defer s.create.Unlock()
	src, err := s.beginBackup(ctx, id)
	if err != nil {
		return VM{}, err
	}
	defer s.endSaving()
	h := s.probe()
	if !h.Available {
		return VM{}, svc.Unavailable("vm_unavailable", h.Reason, nil)
	}
	c := src.Config
	if storage != "" {
		c.Storage = normalizeStorage(storage)
	}
	c.Name = name
	c.Autostart, c.StartOrder, c.StartDelay, c.LAN, c.Devices = false, 0, 0, "", ""
	if err := fits(c, h); err != nil {
		return VM{}, err
	}
	s.mu.Lock()
	guests, err := s.inventory()
	s.mu.Unlock()
	if err != nil {
		return VM{}, err
	}
	if len(guests) >= maxGuests {
		return VM{}, svc.Conflict("vm_limit", "Es sind schon 64 Maschinen angelegt.")
	}
	for _, other := range guests {
		if strings.EqualFold(other.Name, name) {
			return VM{}, svc.Conflict("vm_exists", "Dieser Name wird bereits verwendet.")
		}
	}
	required := uint64(reserve)
	for _, file := range guestFiles(c) {
		fi, err := os.Lstat(filepath.Join(s.dir, src.ID, file))
		if err != nil || !fi.Mode().IsRegular() || !sizeAllowed(c, file, fi.Size()) {
			return VM{}, svc.Conflict("vm_disk", "Eine Datei dieser VM fehlt oder hat nicht die erwartete Größe.")
		}
		required += uint64(fi.Size())
	}
	root, free, err := s.storage(c.Storage, h.Free, true)
	if err != nil {
		return VM{}, err
	}
	if free < required {
		return VM{}, noRoom()
	}
	v := VM{ID: randomID(8), Config: c, State: "stopped"}
	v.MAC = macAddress(v.ID)
	err = s.audit(ctx, a, v, "clone", src.ID, func() error {
		err := s.copyGuest(ctx, src.ID, root, v)
		if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) {
			return noRoom()
		}
		return backupErr(err, "Die VM konnte nicht kopiert werden.")
	})
	if err != nil {
		return VM{}, err
	}
	return v, nil
}

// copyGuest baut die Kopie in einem Zwischenordner auf. Erst vollständig
// geschrieben erscheint sie in der Liste.
func (s *Service) copyGuest(ctx context.Context, from, root string, v VM) error {
	dir, err := os.MkdirTemp(root, ".create-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for _, name := range guestFiles(v.Config) {
		if err := copyFile(ctx, filepath.Join(s.dir, from, name), filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	if err := config(dir, v.Config); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.publish(dir, v, false)
}

func copyFile(ctx context.Context, from, to string) error {
	f, err := os.OpenFile(from, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	return unpack(to, fi.Size(), svc.ContextReader(ctx, f))
}
