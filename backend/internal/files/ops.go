package files

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"

	"oraos/internal/dirperm"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

// ReadError: Die hochgeladenen Daten konnten nicht gelesen werden
// (Verbindung abgebrochen oder Größengrenze überschritten).
type ReadError struct{ Err error }

func (e *ReadError) Error() string { return "Upload unterbrochen: " + e.Err.Error() }
func (e *ReadError) Unwrap() error { return e.Err }

var errMount = errors.New("eigener Speicherbereich")

func protectedErr(reason string) error {
	return svc.Conflict("protected", reason)
}

func devOf(f *os.File) uint64 {
	fi, err := f.Stat()
	if err != nil {
		return 0
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}
	return 0
}

// realDir liefert den tatsächlichen Pfad eines geöffneten Ordners
// (über /proc, damit Links im Pfad keine Schutzprüfung umgehen).
func realDir(f *os.File, fallback string) string {
	if p, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd()))); err == nil && filepath.IsAbs(p) {
		return p
	}
	return fallback
}

// target öffnet den Elternordner eines Eintrags (für Umbenennen/Löschen).
type target struct {
	r      Root
	rel    string
	dir    *os.File
	name   string
	parent unix.Stat_t
	st     unix.Stat_t
	host   string // tatsächlicher Pfad auf dem Rechner
}

func (t *target) close() { _ = t.dir.Close() }

func (s *Service) open(ctx context.Context, p, verb string) (*target, error) {
	r, rel, err := s.resolve(ctx, p)
	if err != nil {
		return nil, err
	}
	if rel == "." {
		return nil, protectedErr(fmt.Sprintf("Hauptordner lassen sich hier nicht %s.", verb))
	}
	root, err := os.OpenRoot(r.host)
	if err != nil {
		return nil, mapErr(err)
	}
	defer root.Close()
	d, err := openDir(r, root, path.Dir(rel))
	if err != nil {
		return nil, err
	}
	t := &target{r: r, rel: rel, dir: d, name: path.Base(rel)}
	fd := int(d.Fd())
	if err := unix.Fstat(fd, &t.parent); err != nil {
		t.close()
		return nil, mapErr(err)
	}
	if err := unix.Fstatat(fd, t.name, &t.st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		t.close()
		return nil, mapErr(err)
	}
	t.host = filepath.Join(realDir(d, filepath.Join(r.host, filepath.FromSlash(path.Dir(rel)))), t.name)
	return t, nil
}

func (t *target) isDir() bool { return t.st.Mode&unix.S_IFMT == unix.S_IFDIR }

// guard verhindert Änderungen an Einhängepunkten und geschützten Ordnern.
func (s *Service) guard(ctx context.Context, t *target, tree bool) error {
	if !t.isDir() {
		return nil
	}
	if t.st.Dev != t.parent.Dev {
		return protectedErr("Das ist ein eigener Speicherbereich (Dataset). Verwalte ihn unter „Speicher“.")
	}
	prot := s.protected(ctx, t.r)
	if reason, ok := protectedReason(t.host, prot); ok {
		return protectedErr(reason)
	}
	// Auch beim Umbenennen: Geschützte Ordner darin wären sonst nicht mehr da,
	// wo Apps und Speicher sie erwarten.
	if reason, ok := containsProtected(t.host, prot); ok {
		return protectedErr("Darin liegt ein geschützter Ordner: " + reason)
	}
	for p, on := range t.r.hostMounts {
		if on && !tree && within(p, t.host) {
			return protectedErr("Darin liegt ein eigener Speicherbereich (Dataset). Verwalte ihn unter „Speicher“.")
		}
	}
	if tree {
		if err := scanTree(ctx, int(t.dir.Fd()), t.name, t.parent.Dev); err != nil {
			if errors.Is(err, errMount) {
				return protectedErr("Darin liegt ein eigener Speicherbereich (Dataset). Lösche ihn zuerst unter „Speicher“.")
			}
			return mapErr(err)
		}
	}
	return nil
}

// Mkdir legt im Ordner p den Ordner name an und liefert seinen Pfad.
func (s *Service) Mkdir(ctx context.Context, a plans.Actor, p, name string) (string, error) {
	if !ValidName(name) {
		return "", badName()
	}
	r, rel, err := s.resolve(ctx, p)
	if err != nil {
		return "", err
	}
	if reserved(name) {
		return "", reservedErr()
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
	if r.offlineAt(d, display(r, rel), name) {
		return "", offlineErr()
	}
	dfd := int(d.Fd())
	var pst unix.Stat_t
	err = unix.Fstat(dfd, &pst)
	if err == nil {
		err = unix.Mkdirat(dfd, name, 0o700)
	}
	if err == nil {
		err = s.adoptDir(dfd, name, &pst)
	}
	newPath := path.Join(display(r, rel), name)
	s.audit(ctx, a, "files.mkdir", err, map[string]any{"path": newPath})
	if err != nil {
		return "", mapErr(err)
	}
	return newPath, nil
}

// adoptDir übernimmt Eigentümer und Rechte des Elternordners für einen
// neuen Ordner (ohne Links zu folgen).
func (s *Service) adoptDir(dfd int, name string, pst *unix.Stat_t) error {
	uid, gid := -1, -1
	if s.Chown {
		uid, gid = int(pst.Uid), int(pst.Gid)
	}
	mode := os.FileMode(pst.Mode&0o777) | 0o700
	if pst.Mode&unix.S_ISGID != 0 {
		mode |= os.ModeSetgid
	}
	return dirperm.SetAt(dfd, name, uid, gid, mode)
}

type srcReader struct {
	r   io.Reader
	err error
}

func (s *srcReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil && err != io.EOF {
		s.err = err
	}
	return n, err
}

// Uploading schützt laufende Schreibvorgänge vor automatischen Neustarts und Abschaltungen.
func (s *Service) Uploading() bool { return s.uploads.Load() > 0 }

// Upload speichert src als Datei name im Ordner p. Gibt es den Namen schon,
// wird „name (2).ext“ usw. gewählt. Liefert den Pfad und die Größe.
func (s *Service) Upload(ctx context.Context, a plans.Actor, p, name string, src io.Reader) (string, int64, error) {
	s.uploads.Add(1)
	defer s.uploads.Add(-1)
	if !ValidName(name) {
		return "", 0, badName()
	}
	r, rel, err := s.resolve(ctx, p)
	if err != nil {
		return "", 0, err
	}
	if reserved(name) {
		name = "_" + name
	}
	root, err := os.OpenRoot(r.host)
	if err != nil {
		return "", 0, mapErr(err)
	}
	defer root.Close()
	d, err := openDir(r, root, rel)
	if err != nil {
		return "", 0, err
	}
	defer d.Close()
	dir := display(r, rel)
	if r.offlineAt(d, dir, name) {
		return "", 0, offlineErr()
	}
	release, err := s.Transfer(ctx, d)
	if err != nil {
		return "", 0, err
	}
	defer release()
	final, n, err := s.upload(d, name, src)
	var re *ReadError
	if errors.As(err, &re) {
		s.log().Info("Upload abgebrochen", "path", path.Join(dir, name), "err", re.Err)
		return "", n, err
	}
	s.audit(ctx, a, "files.upload", err, map[string]any{"path": path.Join(dir, name), "saved": final, "bytes": n})
	if err != nil {
		return "", n, mapErr(err)
	}
	return path.Join(dir, final), n, nil
}

func (s *Service) upload(d *os.File, name string, src io.Reader) (string, int64, error) {
	dfd := int(d.Fd())
	var pst unix.Stat_t
	if err := unix.Fstat(dfd, &pst); err != nil {
		return "", 0, err
	}
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	tmp := ".oraos-upload-" + hex.EncodeToString(rnd[:]) + ".part"
	fd, err := unix.Openat(dfd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return "", 0, err
	}
	f := os.NewFile(uintptr(fd), tmp)
	sr := &srcReader{r: src}
	n, err := io.Copy(f, sr)
	if sr.err != nil {
		err = &ReadError{Err: sr.err}
	}
	if err == nil && s.Chown {
		err = f.Chown(int(pst.Uid), int(pst.Gid))
	}
	if err == nil {
		err = f.Chmod(os.FileMode(pst.Mode&0o666 | 0o600))
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	var final string
	if err == nil {
		final, err = placeNoReplace(dfd, tmp, name)
		if err == nil {
			err = d.Sync()
		}
	}
	if err != nil {
		_ = unix.Unlinkat(dfd, tmp, 0)
		return "", n, err
	}
	return final, n, nil
}

// placeNoReplace benennt tmp in name um, ohne etwas zu überschreiben; ist
// name belegt, wird „name (2).ext“, „name (3).ext“ … versucht.
func placeNoReplace(dfd int, tmp, name string) (string, error) {
	return moveNoReplace(dfd, tmp, dfd, name)
}

// moveNoReplace verschiebt from (in Ordner sfd) als name in Ordner dfd, ohne
// etwas zu überschreiben; ist name belegt, wird „name (2).ext“ … versucht.
func moveNoReplace(sfd int, from string, dfd int, name string) (string, error) {
	return tryNames(name, false, func(cand string) error {
		return renameNoReplaceAt(sfd, from, dfd, cand)
	})
}

// tryNames nummeriert Kollisionen vor der Dateiendung. Bei Ordnern
// bleibt der vollständige Name zusammen, auch wenn er Punkte enthält.
func tryNames(name string, dir bool, place func(string) error) (string, error) {
	ext := ""
	if !dir {
		ext = path.Ext(name)
	}
	base := name[:len(name)-len(ext)]
	if base == "" {
		base, ext = name, ""
	}
	for i := 1; i <= 999; i++ {
		cand := name
		if i > 1 {
			cand = fmt.Sprintf("%s (%d)%s", base, i, ext)
			if len(cand) > 255 {
				break
			}
		}
		err := place(cand)
		if err == nil {
			return cand, nil
		}
		if !errors.Is(err, unix.EEXIST) {
			return "", err
		}
	}
	return "", unix.EEXIST
}

// renameNoReplace benennt im selben Ordner um, ohne ein vorhandenes Ziel zu
// überschreiben. Kennt das Dateisystem RENAME_NOREPLACE nicht, wird vorher
// geprüft.
func renameNoReplace(dfd int, from, to string) error {
	return renameNoReplaceAt(dfd, from, dfd, to)
}

func renameNoReplaceAt(sfd int, from string, dfd int, to string) error {
	err := unix.Renameat2(sfd, from, dfd, to, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) {
		var st unix.Stat_t
		if e := unix.Fstatat(dfd, to, &st, unix.AT_SYMLINK_NOFOLLOW); e == nil {
			return unix.EEXIST
		} else if !errors.Is(e, unix.ENOENT) {
			return e
		}
		return unix.Renameat(sfd, from, dfd, to)
	}
	return err
}

// Rename benennt den Eintrag p in name um (im selben Ordner) und liefert
// den neuen Pfad.
func (s *Service) Rename(ctx context.Context, a plans.Actor, p, name string) (string, error) {
	if !ValidName(name) {
		return "", badName()
	}
	t, err := s.open(ctx, p, "umbenennen")
	if err != nil {
		return "", err
	}
	defer t.close()
	from := display(t.r, t.rel)
	to := path.Join(path.Dir(from), name)
	if name == t.name {
		return to, nil
	}
	if reserved(name) {
		return "", reservedErr()
	}
	if t.r.offlineAt(t.dir, path.Dir(from), name) {
		return "", offlineErr()
	}
	if err := s.guard(ctx, t, false); err != nil {
		return "", err
	}
	err = renameNoReplace(int(t.dir.Fd()), t.name, name)
	s.audit(ctx, a, "files.rename", err, map[string]any{"from": from, "to": to})
	if err != nil {
		return "", mapErr(err)
	}
	return to, nil
}

// Delete löscht den Eintrag p; Ordner samt Inhalt. Symbolische Links werden
// nicht verfolgt, sondern selbst gelöscht. Einhängepunkte (Datasets) und
// geschützte Ordner bleiben unangetastet.
func (s *Service) Delete(ctx context.Context, a plans.Actor, p string) error {
	t, err := s.open(ctx, p, "löschen")
	if err != nil {
		return err
	}
	defer t.close()
	if err := s.guard(ctx, t, true); err != nil {
		return err
	}
	// Einmal begonnen, wird zu Ende gelöscht – auch wenn die Seite
	// geschlossen wird.
	err = removeTree(int(t.dir.Fd()), t.name, t.parent.Dev)
	p = display(t.r, t.rel)
	s.audit(ctx, a, "files.delete", err, map[string]any{"path": p})
	if errors.Is(err, errMount) {
		return protectedErr("Darin liegt ein eigener Speicherbereich (Dataset). Lösche ihn zuerst unter „Speicher“.")
	}
	return mapErr(err)
}

func openSub(dfd int, name string) (*os.File, int, error) {
	fd, err := unix.Openat(dfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, -1, err
	}
	return os.NewFile(uintptr(fd), name), fd, nil
}

// scanTree prüft, ob unter name ein Einhängepunkt liegt (anderes Gerät).
func scanTree(ctx context.Context, dfd int, name string, dev uint64) error {
	var st unix.Stat_t
	if err := unix.Fstatat(dfd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return nil
	}
	if st.Dev != dev {
		return errMount
	}
	f, fd, err := openSub(dfd, name)
	if err != nil {
		return err
	}
	defer f.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		names, err := f.Readdirnames(512)
		for _, n := range names {
			if err := scanTree(ctx, fd, n, dev); err != nil {
				return err
			}
		}
		if err == io.EOF || len(names) == 0 {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// removeTree löscht name im Ordner dfd samt Inhalt, ohne Links zu folgen
// und ohne in andere Dateisysteme zu wechseln.
func removeTree(dfd int, name string, dev uint64) error {
	var st unix.Stat_t
	if err := unix.Fstatat(dfd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return unix.Unlinkat(dfd, name, 0)
	}
	if st.Dev != dev {
		return errMount
	}
	f, fd, err := openSub(dfd, name)
	if err != nil {
		return err
	}
	for {
		// Stapelweise lesen und löschen, dann von vorn lesen: Löschen
		// während des Lesens kann sonst Einträge überspringen.
		names, err := f.Readdirnames(512)
		if err != nil && err != io.EOF {
			f.Close()
			return err
		}
		if len(names) == 0 {
			break
		}
		for _, n := range names {
			if err := removeTree(fd, n, dev); err != nil {
				f.Close()
				return err
			}
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			f.Close()
			return err
		}
	}
	f.Close()
	return unix.Unlinkat(dfd, name, unix.AT_REMOVEDIR)
}
