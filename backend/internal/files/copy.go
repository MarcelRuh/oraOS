package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"oraos/internal/plans"
	"oraos/internal/safeopen"
	"oraos/internal/svc"
)

// Copy kopiert genau einen markierten Eintrag. Der Browser übergibt nur
// Pfade, die Daten bleiben auch zwischen zwei Laufwerken auf dem Server.
func (s *Service) Copy(ctx context.Context, a plans.Actor, p, dest string) (string, error) {
	if path.Clean(p) != p || path.Clean(dest) != dest || within(dest, p) {
		return "", badCopyDestination()
	}
	for _, name := range strings.Split(p+"/"+dest, "/") {
		if temporaryEntry(name) || name == ".zfs" {
			return "", protectedErr("Interne Ordner und Zwischenstände lassen sich nicht kopieren.")
		}
	}
	t, err := s.open(ctx, p, "kopieren")
	if err != nil {
		return "", err
	}
	defer t.close()
	if err := s.guard(ctx, t, false); err != nil {
		return "", err
	}
	r, d, err := s.directory(ctx, dest)
	if err != nil {
		return "", err
	}
	defer d.Close()
	host := filepath.Join(r.host, strings.TrimPrefix(dest, r.Path))
	if realDir(d, "") != host || t.host != filepath.Join(t.r.host, t.rel) {
		return "", protectedErr("Wähle Quelle und Ziel direkt ohne symbolische Links.")
	}
	if within(host, t.host) {
		return "", badCopyDestination()
	}
	s.uploads.Add(1)
	defer s.uploads.Add(-1)
	release, err := s.Transfer(ctx, t.dir, d)
	if err != nil {
		return "", err
	}
	defer release()
	x := fileCopy{s: s, usb: r.Kind == RootUSB, buf: make([]byte, 128*1024)}
	to, err := x.run(ctx, t, r, d, dest, host)
	s.audit(ctx, a, "files.copy", err, map[string]any{"from": p, "to": to})
	return to, mapErr(err)
}

func badCopyDestination() error {
	return svc.Bad("bad_destination", "Wähle einen Zielordner außerhalb des zu kopierenden Eintrags.")
}

type fileCopy struct {
	s      *Service
	usb    bool
	parent unix.Stat_t
	buf    []byte
}

// Erst den vollständigen Eintrag im Ziel-Dateisystem aufbauen, dann mit
// einem einzigen atomaren Schritt sichtbar machen. Kein Ersetzen bei Rennen.
func (x *fileCopy) run(ctx context.Context, t *target, r Root, d *os.File, dest, host string) (string, error) {
	dfd := int(d.Fd())
	if err := unix.Fstat(dfd, &x.parent); err != nil {
		return "", err
	}
	tmp := fmt.Sprintf(".oraos-upload-%x.part", randBytes())
	if err := unix.Mkdirat(dfd, tmp, 0700); err != nil {
		return "", err
	}
	stage, fd, err := openSub(dfd, tmp)
	if err != nil {
		_ = unix.Unlinkat(dfd, tmp, unix.AT_REMOVEDIR)
		return "", err
	}
	defer stage.Close()
	published := false
	defer func() {
		if !published {
			_ = removeTree(fd, t.name, x.parent.Dev)
		}
		var opened, current unix.Stat_t
		if unix.Fstat(fd, &opened) == nil && unix.Fstatat(dfd, tmp, &current, unix.AT_SYMLINK_NOFOLLOW) == nil &&
			opened.Dev == current.Dev && opened.Ino == current.Ino {
			_ = unix.Unlinkat(dfd, tmp, unix.AT_REMOVEDIR)
		}
	}()
	if err := x.entry(ctx, int(t.dir.Fd()), fd, t.name, t.st, 0); err != nil {
		return "", err
	}
	prot := x.s.protected(ctx, r)
	// Ein offener Deskriptor kann auch nach dem Trennen noch lesbar sein.
	// Nur veröffentlichen, wenn Quelle und Ziel noch dieselben Mounts sind.
	for _, root := range []Root{t.r, r} {
		if root.Kind == RootUSB {
			live := x.s.USBRoots(ctx, root.Path)
			if len(live) != 1 || live[0].mountID != root.mountID {
				return "", offlineErr()
			}
		}
	}
	name, err := tryNames(t.name, t.isDir(), func(candidate string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !validPath(path.Join(dest, candidate)) {
			return svc.Bad("bad_path", "Der Zielpfad ist zu lang.")
		}
		if r.offlineAt(d, dest, candidate) || realDir(d, "") != host {
			return offlineErr()
		}
		if reason, ok := containsProtected(filepath.Join(host, candidate), prot); ok {
			return protectedErr(reason)
		}
		return unix.Renameat2(fd, t.name, dfd, candidate, unix.RENAME_NOREPLACE)
	})
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP) {
		return "", svc.Conflict("copy_unsupported", "Dieser Speicher unterstützt kein sicheres Einfügen.")
	}
	if err != nil {
		return "", err
	}
	published = true
	return path.Join(dest, name), d.Sync()
}

func (x *fileCopy) entry(ctx context.Context, src, dst int, name string, st unix.Stat_t, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ValidName(name) {
		return badName()
	}
	dir := st.Mode&unix.S_IFMT == unix.S_IFDIR
	if !dir && st.Mode&unix.S_IFMT != unix.S_IFREG {
		return protectedErr("Symbolische Links und Spezialdateien lassen sich nicht kopieren.")
	}
	// Auch ein zweiter Pfad zum selben Ziel (z. B. ein Bind-Mount) darf
	// keine Kopie eines Ordners in sich selbst ermöglichen.
	if depth > 128 {
		return svc.Bad("too_deep", "Der Ordner ist zu tief verschachtelt.")
	}
	if st.Dev == x.parent.Dev && st.Ino == x.parent.Ino {
		return badCopyDestination()
	}
	fd, err := safeopen.Open(src, name, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_BENEATH | unix.RESOLVE_NO_XDEV,
	})
	if errors.Is(err, unix.EXDEV) || errors.Is(err, unix.ELOOP) {
		return protectedErr("Links und eingehängte Speicherbereiche lassen sich nicht mitkopieren.")
	}
	if err != nil {
		return err
	}
	in := os.NewFile(uintptr(fd), name)
	defer in.Close()
	check := func() error {
		var now unix.Stat_t
		if err := unix.Fstat(fd, &now); err != nil {
			return err
		}
		if ref("", st) != ref("", now) || st.Ctim != now.Ctim || st.Mode != now.Mode {
			return fileChanged()
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	if dir {
		err = x.folder(ctx, in, dst, name, depth)
	} else {
		err = x.file(ctx, in, dst, name, st.Size)
	}
	if err != nil {
		return err
	}
	return check()
}

func (x *fileCopy) folder(ctx context.Context, in *os.File, dst int, name string, depth int) error {
	if err := unix.Mkdirat(dst, name, 0700); err != nil {
		return err
	}
	out, fd, err := openSub(dst, name)
	if err != nil {
		return err
	}
	defer out.Close()
	for {
		names, err := in.Readdirnames(128)
		if err != nil && err != io.EOF {
			return err
		}
		for _, n := range names {
			if reserved(n) || temporaryEntry(n) || n == ".zfs" {
				continue
			}
			var st unix.Stat_t
			if err := unix.Fstatat(int(in.Fd()), n, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return err
			}
			if err := x.entry(ctx, int(in.Fd()), fd, n, st, depth+1); err != nil {
				return err
			}
		}
		if err == io.EOF {
			break
		}
	}
	if !x.usb {
		if err := x.s.adoptDir(dst, name, &x.parent); err != nil {
			return err
		}
	}
	return out.Sync()
}

func (x *fileCopy) file(ctx context.Context, in *os.File, dst int, name string, size int64) error {
	fd, err := unix.Openat(dst, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	out := os.NewFile(uintptr(fd), name)
	err = copyExact(out, cancelReader{ctx, in}, size, x.buf)
	// Wie beim Datei-Abgleich bestimmt bei USB das externe Dateisystem die Rechte.
	if err == nil && !x.usb && x.s.Chown {
		err = out.Chown(int(x.parent.Uid), int(x.parent.Gid))
	}
	if err == nil && !x.usb {
		err = out.Chmod(os.FileMode(x.parent.Mode&0666 | 0600))
	}
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}
