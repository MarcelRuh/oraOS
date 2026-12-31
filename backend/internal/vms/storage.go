package vms

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"oraos/internal/single"
	"oraos/internal/svc"
)

func storageMissing() error {
	return svc.Conflict("vm_storage", "Der gewählte VM-Speicher ist nicht verfügbar. Prüfe die Einzelfestplatte unter „Speicher“.")
}

func normalizeStorage(id string) string {
	if id == "system" {
		return ""
	}
	return id
}

// All staging and atomic directory exchanges must be on the target filesystem.
func (s *Service) storage(id string, systemFree uint64, create bool) (string, uint64, error) {
	if id == "" {
		return s.dir, systemFree, nil
	}
	uuid := single.VirtualUUID(id)
	if uuid == "" {
		return "", 0, svc.Bad("vm_storage", "Wähle einen gültigen VM-Speicher.")
	}
	d := s.Single.Current()
	if d == nil || d.ID != id {
		return "", 0, storageMissing()
	}
	dir, err := single.GuestDir(d.Root, "vms-"+uuid, create)
	if err != nil {
		return "", 0, storageMissing()
	}
	s.recoverSingle.Do(func() { cleanupInterrupted(dir) })
	return dir, d.Free, nil
}

// Only the index is on the system disk. Its link must exactly match the
// currently mounted drive. No path from a request or archive is followed.
func (s *Service) guestPath(id string) (path, storage string, err error) {
	index := filepath.Join(s.dir, id)
	st, err := os.Lstat(index)
	if errors.Is(err, os.ErrNotExist) {
		return "", "", svc.NotFound("vm_missing", "Diese virtuelle Maschine gibt es nicht.")
	}
	if err != nil {
		return "", "", err
	}
	if st.IsDir() {
		return index, "", nil
	}
	dest, err := os.Readlink(index)
	if err != nil {
		return "", "", storageMissing()
	}
	suffix, ok := strings.CutPrefix(filepath.Base(filepath.Dir(dest)), "vms-")
	if !ok || single.VirtualUUID("single:"+suffix) == "" {
		return "", "", storageMissing()
	}
	storage = "single:" + suffix
	root, _, err := s.storage(storage, 0, false)
	if err != nil || dest != filepath.Join(root, id) {
		return "", storage, storageMissing()
	}
	path, err = single.GuestDir(root, id, false)
	if err != nil {
		return "", storage, storageMissing()
	}
	return path, storage, nil
}

func (s *Service) publish(stage string, v VM, replace bool) error {
	root, _, err := s.storage(v.Storage, 0, false)
	if err != nil {
		return err
	}
	if filepath.Dir(stage) != root {
		return storageMissing()
	}
	target := filepath.Join(root, v.ID)
	flags := uint(unix.RENAME_NOREPLACE)
	if replace {
		old, _, err := s.guestPath(v.ID)
		if err != nil || old != target {
			return storageMissing()
		}
		flags = unix.RENAME_EXCHANGE
	}
	if err := unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, target, flags); err != nil {
		return err
	}
	if !replace && root != s.dir {
		if err := os.Symlink(target, filepath.Join(s.dir, v.ID)); err != nil {
			return errors.Join(err, os.Rename(target, stage))
		}
		return errors.Join(syncDir(root), syncDir(s.dir))
	}
	return syncDir(root)
}
