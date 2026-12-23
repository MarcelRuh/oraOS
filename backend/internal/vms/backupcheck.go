package vms

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"oraos/internal/svc"
)

// CheckBackup liest eine Sicherung vollständig und vergleicht alle Prüfsummen.
// Es wird nichts geschrieben, laufende VMs sind nicht betroffen.
func (s *Service) CheckBackup(ctx context.Context, dir, file string) error {
	root, f, _, _, err := pick(dir, file)
	if err != nil {
		return err
	}
	defer root.Close()
	defer f.Close()
	return backupErr(verify(ctx, s.Crypt, f), "Die Sicherung ist nicht lesbar.")
}

// TestRestore stellt eine Sicherung in einen verborgenen Ordner auf dem
// VM-Speicher wieder her und entfernt ihn danach. Es entsteht keine VM, und
// keine vorhandene wird verändert oder gestartet.
func (s *Service) TestRestore(ctx context.Context, dir, file string) error {
	if !s.create.TryLock() {
		return busy()
	}
	defer s.create.Unlock()
	h := s.probe()
	if !h.Available {
		return svc.Unavailable("vm_unavailable", h.Reason, nil)
	}
	root, f, _, _, err := pick(dir, file)
	if err != nil {
		return err
	}
	defer root.Close()
	defer f.Close()
	ar, err := openStored(s.Crypt, f)
	if err != nil {
		return backupErr(err, "Die Sicherung ist nicht lesbar.")
	}
	c := ar.Config
	c.Autostart, c.StartOrder, c.StartDelay, c.LAN = false, 0, 0, ""
	if err := fits(c, h); err != nil {
		return err
	}
	if h.Free < ar.space() {
		return svc.Conflict("restore_test_no_space", "Für die Testwiederherstellung ist auf dem VM-Speicher nicht genug Platz frei.")
	}
	err = s.tryRestore(ctx, ar, c)
	if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) {
		return svc.Conflict("restore_test_no_space", "Für die Testwiederherstellung ist auf dem VM-Speicher nicht genug Platz frei.")
	}
	return backupErr(err, "Die Testwiederherstellung ist fehlgeschlagen.")
}

// tryRestore geht denselben Weg wie restore, nur ohne die VM sichtbar zu
// machen. Reste nach einem Absturz räumt der Start wie jede .create-Kopie auf.
func (s *Service) tryRestore(ctx context.Context, ar *archive, c Config) (err error) {
	dir, err := os.MkdirTemp(s.dir, ".create-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	err = ar.extract(ctx, func(f archiveFile, r io.Reader) error {
		return unpack(filepath.Join(dir, f.Name), f.Size, r)
	})
	if err != nil {
		return err
	}
	return config(dir, c)
}
