package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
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
	result, err := s.CopyWithOptions(ctx, a, p, dest, CopyOptions{})
	return result.Path, err
}

func (s *Service) CopyWithOptions(ctx context.Context, a plans.Actor, p, dest string, opts CopyOptions) (CopyResult, error) {
	return s.copyOne(ctx, a, p, dest, opts, nil)
}

func (s *Service) copyOne(ctx context.Context, a plans.Actor, p, dest string, opts CopyOptions, m *copyMeasure) (CopyResult, error) {
	switch opts.OnConflict {
	case "", "keep", "ask", "replace":
		if (opts.OnConflict == "replace") != (opts.ReplaceToken != "") {
			return CopyResult{}, svc.Bad("bad_copy_options", "Eine Bestätigung ist nur beim Ersetzen erforderlich.")
		}
	default:
		return CopyResult{}, svc.Bad("bad_copy_options", "Unbekannte Auswahl bei einem Namenskonflikt.")
	}
	if path.Clean(p) != p || path.Clean(dest) != dest || within(dest, p) {
		return CopyResult{}, badCopyDestination()
	}
	for _, name := range strings.Split(p+"/"+dest, "/") {
		if temporaryEntry(name) || name == ".zfs" {
			return CopyResult{}, protectedErr("Interne Ordner und Zwischenstände lassen sich nicht kopieren.")
		}
	}
	t, err := s.open(ctx, p, "kopieren")
	if err != nil {
		return CopyResult{}, err
	}
	defer t.close()
	if err := s.guard(ctx, t, false); err != nil {
		return CopyResult{}, err
	}
	r, d, err := s.directory(ctx, dest)
	if err != nil {
		return CopyResult{}, err
	}
	defer d.Close()
	host := filepath.Join(r.host, strings.TrimPrefix(dest, r.Path))
	if realDir(d, "") != host || t.host != filepath.Join(t.r.host, t.rel) {
		return CopyResult{}, protectedErr("Wähle Quelle und Ziel direkt ohne symbolische Links.")
	}
	if within(host, t.host) {
		return CopyResult{}, badCopyDestination()
	}
	s.uploads.Add(1)
	defer s.uploads.Add(-1)
	release, err := s.Transfer(ctx, t.dir, d)
	if err != nil {
		return CopyResult{}, err
	}
	defer release()
	x := fileCopy{s: s, opt: opts, usb: r.Kind == RootUSB, measure: m}
	result, err := x.run(ctx, t, r, d, dest, host)
	// Der Hintergrundauftrag protokolliert seinen Abbruch einmal für die
	// Auswahl. Eine bereits veröffentlichte Kopie bleibt ein Erfolg.
	if result.Conflict == nil && !x.scanning() && !(m != nil && errors.Is(err, context.Canceled)) {
		s.audit(context.WithoutCancel(ctx), a, JobCopy, err, map[string]any{"from": p, "to": result.Path, "replace": opts.OnConflict == "replace"})
	}
	return result, mapErr(err)
}

func badCopyDestination() error {
	return svc.Bad("bad_destination", "Wähle einen Zielordner außerhalb des zu kopierenden Eintrags.")
}

// Beim Zählen und Schreiben denselben sicheren Verzeichnislauf verwenden.
// Vor jedem Versuch die beim Zählen ermittelte Quelle und das Ziel prüfen.
type copyMeasure struct {
	source                                fileRef
	ctime                                 unix.Timespec
	destDev, destIno, srcMount, destMount uint64
	size                                  int64
	written                               func(int)
	buffer                                *copyBuffer
}

func (m *copyMeasure) matches(t *target, r Root, parent unix.Stat_t) bool {
	return m.source == ref("", t.st) && m.ctime == t.st.Ctim && m.destDev == parent.Dev && m.destIno == parent.Ino && m.srcMount == t.r.mountID && m.destMount == r.mountID
}

func (x *fileCopy) scanning() bool { return x.measure != nil && x.measure.written == nil }

type fileCopy struct {
	measure *copyMeasure
	opt     CopyOptions
	s       *Service
	usb     bool
	parent  unix.Stat_t
	buffer  *copyBuffer
	pending []*os.File
}

// Erst den vollständigen Eintrag im Ziel-Dateisystem aufbauen, dann mit
// einem einzigen atomaren Schritt sichtbar machen. Kein Ersetzen bei Rennen.
func (x *fileCopy) run(ctx context.Context, t *target, r Root, d *os.File, dest, host string) (CopyResult, error) {
	dfd := int(d.Fd())
	if err := unix.Fstat(dfd, &x.parent); err != nil {
		return CopyResult{}, err
	}
	if m := x.measure; m != nil {
		if x.scanning() {
			m.source, m.ctime = ref("", t.st), t.st.Ctim
			m.destDev, m.destIno, m.srcMount, m.destMount = x.parent.Dev, x.parent.Ino, t.r.mountID, r.mountID
			return CopyResult{}, x.entry(ctx, int(t.dir.Fd()), -1, t.name, t.st, 0)
		}
		if !m.matches(t, r, x.parent) {
			return CopyResult{}, fileChanged()
		}
	}
	dst := &target{r: r, dir: d, parent: x.parent, name: t.name, host: filepath.Join(host, t.name)}
	if x.opt.OnConflict == "ask" || x.opt.OnConflict == "replace" {
		if !validPath(path.Join(dest, t.name)) {
			return CopyResult{}, svc.Bad("bad_path", "Der Zielpfad ist zu lang.")
		}
		conflict, err := x.conflict(ctx, t, dst)
		if err != nil {
			return CopyResult{}, err
		}
		if conflict != nil && (x.opt.OnConflict == "ask" || conflict.ReplaceToken != x.opt.ReplaceToken) {
			return CopyResult{Conflict: conflict}, nil
		}
		if conflict == nil && x.opt.OnConflict == "replace" {
			return CopyResult{}, fileChanged()
		}
	}
	if x.measure != nil {
		x.buffer = x.measure.buffer
	}
	if x.buffer == nil {
		x.buffer = new(copyBuffer)
	}
	tmp := fmt.Sprintf(".oraos-upload-%x.part", randBytes())
	if err := unix.Mkdirat(dfd, tmp, 0700); err != nil {
		return CopyResult{}, err
	}
	stage, fd, err := openSub(dfd, tmp)
	if err != nil {
		_ = unix.Unlinkat(dfd, tmp, unix.AT_REMOVEDIR)
		return CopyResult{}, err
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
		return CopyResult{}, x.flush(err)
	}
	if err := ctx.Err(); err != nil {
		return CopyResult{}, err
	}
	prot := x.s.protected(ctx, r)
	// Ein offener Deskriptor kann auch nach dem Trennen noch lesbar sein.
	// Nur veröffentlichen, wenn Quelle und Ziel noch dieselben Mounts sind.
	for _, root := range []Root{t.r, r} {
		if root.Kind == RootRAID {
			current, err := os.Open(root.host)
			if err != nil {
				return CopyResult{}, offlineErr()
			}
			ok := root.sameMount(current)
			current.Close()
			if !ok {
				return CopyResult{}, offlineErr()
			}
		}
		if root.Kind == RootUSB {
			live := x.s.USBRoots(ctx, root.Path)
			if len(live) != 1 || live[0].mountID != root.mountID {
				return CopyResult{}, offlineErr()
			}
		}
	}
	place := func(candidate string) error {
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
			var st unix.Stat_t
			if unix.Fstatat(dfd, candidate, &st, unix.AT_SYMLINK_NOFOLLOW) == nil {
				return unix.EEXIST
			}
			return protectedErr(reason)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return unix.Renameat2(fd, t.name, dfd, candidate, unix.RENAME_NOREPLACE)
	}
	name := t.name
	switch x.opt.OnConflict {
	case "ask":
		err = place(name)
		if errors.Is(err, unix.EEXIST) {
			c, checkErr := x.conflict(ctx, t, dst)
			if checkErr != nil {
				return CopyResult{}, checkErr
			}
			if c != nil {
				return CopyResult{Conflict: c}, nil
			}
		}
	case "replace":
		c, replaceErr := x.replace(ctx, t, dst, fd, dest)
		if c != nil {
			return CopyResult{Conflict: c}, nil
		}
		err = replaceErr
	default:
		name, err = tryNames(t.name, t.isDir(), place)
	}
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP) {
		return CopyResult{}, svc.Conflict("copy_unsupported", "Dieser Speicher unterstützt kein sicheres Einfügen.")
	}
	if err != nil {
		return CopyResult{}, err
	}
	published = true
	return CopyResult{Path: path.Join(dest, name)}, d.Sync()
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
	if !dir && x.scanning() {
		if st.Size < 0 || st.Size > math.MaxInt64-x.measure.size {
			return svc.Bad("copy_size", "Die Datenmenge ist zu groß.")
		}
		x.measure.size += st.Size
		return nil
	}
	if dir {
		err = x.folder(ctx, in, dst, name, depth)
	} else {
		err = x.file(ctx, in, dst, name, st.Size, depth > 0)
	}
	if err != nil {
		return err
	}
	return check()
}

func (x *fileCopy) folder(ctx context.Context, in *os.File, dst int, name string, depth int) error {
	var out *os.File
	var err error
	fd := -1
	if !x.scanning() {
		if err := unix.Mkdirat(dst, name, 0700); err != nil {
			return err
		}
		out, fd, err = openSub(dst, name)
		if err != nil {
			return err
		}
		defer out.Close()
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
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
	if x.scanning() {
		return nil
	}
	if err := x.flush(ctx.Err()); err != nil {
		return err
	}
	if !x.usb {
		if err := x.s.adoptDir(dst, name, &x.parent); err != nil {
			return err
		}
	}
	return out.Sync()
}

func (x *fileCopy) file(ctx context.Context, in *os.File, dst int, name string, size int64, nested bool) error {
	fd, err := unix.Openat(dst, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	out := os.NewFile(uintptr(fd), name)
	writer := copyWriter{out: out}
	if x.measure != nil {
		writer.written = x.measure.written
	}
	err = x.buffer.transfer(ctx, &writer, in, size)
	if err == nil {
		err = ctx.Err()
	}
	// Wie beim Datei-Abgleich bestimmt bei USB das externe Dateisystem die Rechte.
	if err == nil && !x.usb && x.s.Chown {
		err = out.Chown(int(x.parent.Uid), int(x.parent.Gid))
	}
	if err == nil && !x.usb {
		err = out.Chmod(os.FileMode(x.parent.Mode&0666 | 0600))
	}
	if err == nil && nested && size <= smallFileLimit {
		x.pending = append(x.pending, out)
		if len(x.pending) < syncGroup {
			return nil
		}
		return x.flush(ctx.Err())
	}
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}
