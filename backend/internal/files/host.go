package files

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"oraos/internal/safeopen"
	"oraos/internal/svc"
)

// OpenUSBImport hält den ausgewählten Ordner für den Import offen. Nur
// bekannte USB-Einhängungen zulassen, nie den lokalen Ordner darunter.
func (s *Service) OpenUSBImport(ctx context.Context, p string) (*os.File, uint64, error) {
	if !validPath(p) || p != path.Clean(p) {
		return nil, 0, svc.Bad("bad_path", "Ungültiger Importpfad.")
	}
	r, rel, err := pick(s.USBRoots(WithUSB(ctx), p), p)
	if err != nil {
		return nil, 0, offlineErr()
	}
	fd, err := safeopen.Open(unix.AT_FDCWD, r.host, &unix.OpenHow{
		Flags: unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, 0, offlineErr()
	}
	drive := os.NewFile(uintptr(fd), r.host)
	defer drive.Close()
	if !r.sameMount(drive) {
		return nil, 0, offlineErr()
	}
	dir, err := syncDir(drive, rel, false)
	if err != nil {
		return nil, 0, svc.Conflict("import_folder", "Der USB-Ordner ist nicht verfügbar oder enthält einen Verweis. Bitte erneut auswählen.")
	}
	// Normale Mount-IDs können direkt nach dem Aushängen neu vergeben werden.
	var st unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID_UNIQUE, &st); err == nil && st.Mask&unix.STATX_MNT_ID_UNIQUE != 0 && st.Mnt_id != 0 {
		return dir, st.Mnt_id, nil
	}
	return dir, r.mountID, nil
}

// HostDir liefert zu einem angezeigten Ordnerpfad (z. B. „/DATA/Media“) den
// tatsächlichen Pfad auf dem Rechner. Der Ordner muss existieren; symbolische
// Links werden nur innerhalb des Hauptordners aufgelöst.
func (s *Service) HostDir(ctx context.Context, p string) (string, error) {
	r, rel, err := s.resolve(ctx, p)
	if err != nil {
		return "", err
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
	return filepath.Clean(realDir(d, filepath.Join(r.host, filepath.FromSlash(rel)))), nil
}

// HostRoots liefert die Pfade aller freigegebenen Hauptordner auf dem Rechner.
func (s *Service) HostRoots(ctx context.Context) []string {
	roots, _ := s.Roots(ctx)
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		out = append(out, r.host)
	}
	return out
}

// EnsureDir liefert zu einem angezeigten Ordnerpfad (z. B. „/DATA/Media/Filme“)
// den Pfad auf dem Rechner. Fehlende Unterordner werden mit create angelegt
// (Eigentümer und Rechte wie der Elternordner); ohne create wird nur geprüft,
// ob sie sich anlegen ließen. Symbolische Links werden nur innerhalb des
// Hauptordners aufgelöst.
func (s *Service) EnsureDir(ctx context.Context, p string, create bool) (string, error) {
	r, rel, err := s.resolve(ctx, p)
	if err != nil {
		return "", err
	}
	var parts []string
	if rel != "." {
		parts = strings.Split(rel, "/")
	}
	if len(parts) > 32 {
		return "", svc.Bad("bad_path", "Der Pfad ist zu tief verschachtelt.")
	}
	for _, n := range parts {
		if !ValidName(n) {
			return "", badName()
		}
		if reserved(n) {
			return "", reservedErr()
		}
	}
	root, err := os.OpenRoot(r.host)
	if err != nil {
		return "", mapErr(err)
	}
	defer root.Close()
	// Längsten vorhandenen Anfang suchen.
	have := len(parts)
	for ; have > 0; have-- {
		fi, err := root.Stat(path.Join(parts[:have]...))
		if err == nil {
			if !fi.IsDir() {
				return "", svc.Bad("not_a_folder", "Das ist kein Ordner.")
			}
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", mapErr(err)
		}
	}
	start := "."
	if have > 0 {
		start = path.Join(parts[:have]...)
	}
	d, err := openDir(r, root, start)
	if err != nil {
		return "", err
	}
	defer func() { _ = d.Close() }()
	base := filepath.Clean(realDir(d, filepath.Join(r.host, filepath.FromSlash(start))))
	rest := parts[have:]
	// Der fehlende Rest kann über einen Link zu einem nicht eingehängten
	// Speicherbereich gehören, dessen Ordner es noch gar nicht gibt.
	if r.offlineAt(d, display(r, start), path.Join(rest...)) {
		return "", offlineErr()
	}
	if len(rest) == 0 {
		return base, nil
	}
	if !create {
		return filepath.Join(append([]string{base}, rest...)...), nil
	}
	for _, n := range rest {
		dfd := int(d.Fd())
		var pst unix.Stat_t
		if err := unix.Fstat(dfd, &pst); err != nil {
			return "", mapErr(err)
		}
		if err := unix.Mkdirat(dfd, n, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
			return "", mapErr(err)
		} else if err == nil {
			if err := s.adoptDir(dfd, n, &pst); err != nil {
				return "", mapErr(err)
			}
		}
		fd, err := unix.Openat(dfd, n, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return "", mapErr(err)
		}
		next := os.NewFile(uintptr(fd), n)
		_ = d.Close()
		d = next
	}
	return filepath.Clean(realDir(d, filepath.Join(base, filepath.Join(rest...)))), nil
}
