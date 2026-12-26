package files

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"

	"golang.org/x/sys/unix"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

// Move verschiebt einen Eintrag in einen bestehenden Ordner. Ausschließlich
// atomar und ohne Ersetzen, keine Kopie mit nachträglichem Löschen.
func (s *Service) Move(ctx context.Context, a plans.Actor, p, dest string) (string, error) {
	if path.Clean(p) != p || path.Clean(dest) != dest || path.Dir(p) == dest || within(dest, p) {
		return "", svc.Bad("bad_destination", "Wähle einen anderen Zielordner außerhalb des Eintrags.")
	}
	t, err := s.open(ctx, p, "verschieben")
	if err != nil {
		return "", err
	}
	defer t.close()
	if !t.isDir() && t.st.Mode&unix.S_IFMT != unix.S_IFREG {
		return "", protectedErr("Nur Dateien und Ordner lassen sich verschieben.")
	}
	if err = s.guard(ctx, t, false); err != nil {
		return "", err
	}
	r, rel, err := s.resolve(ctx, dest)
	if err != nil {
		return "", err
	}
	cross := svc.Conflict("different_storage", "Verschieben ist nur innerhalb desselben Speicherbereichs möglich.")
	if r.Path != t.r.Path || r.host != t.r.host {
		return "", cross
	}
	root, err := os.OpenRoot(r.host)
	if err != nil {
		return "", mapErr(err)
	}
	defer root.Close()
	d, err := openDir(r, root, rel)
	if err != nil {
		return "", err
	}
	defer d.Close()
	if devOf(d) != uint64(t.st.Dev) {
		return "", cross
	}
	if r.offlineAt(d, dest, t.name) {
		return "", offlineErr()
	}
	// Das bestätigte Ziel darf nicht über einen Link umgeleitet werden.
	if realDir(d, "") != filepath.Join(r.host, rel) || t.host != filepath.Join(t.r.host, t.rel) {
		return "", protectedErr("Wähle Quelle und Ziel direkt ohne symbolische Links.")
	}
	to := path.Join(dest, t.name)
	if !validPath(to) {
		return "", svc.Bad("bad_path", "Der Zielpfad ist zu lang.")
	}
	if reason, ok := protectedReason(filepath.Join(r.host, rel, t.name), s.protected(ctx, r)); ok {
		return "", protectedErr(reason)
	}
	err = unix.Renameat2(int(t.dir.Fd()), t.name, int(d.Fd()), t.name, unix.RENAME_NOREPLACE)
	s.audit(ctx, a, "files.move", err, map[string]any{"from": p, "to": to})
	if errors.Is(err, unix.EXDEV) {
		return "", cross
	}
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP) {
		return "", svc.Conflict("move_unsupported", "Dieser Speicher unterstützt kein sicheres Verschieben.")
	}
	if err != nil {
		return "", mapErr(err)
	}
	return to, nil
}
