package files

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"

	"golang.org/x/sys/unix"
	"oraos/internal/safeopen"
	"oraos/internal/svc"
)

// Nur die internen, zufällig benannten Zwischenstände überspringen.
var workName = regexp.MustCompile(`^\.oraos-(upload-[a-f0-9]{16}\.part|restore-[a-f0-9]{16}|files-[0-9]{8}-[0-9]{6}-[a-f0-9]{16}\.tar\.gz(\.age)?\.part)$`)

func temporaryEntry(name string) bool {
	return strings.HasPrefix(name, ".oraos-") && workName.MatchString(name)
}

// Alle rekursiven Zugriffe bleiben an geöffneten Verzeichnissen verankert.
// Der Startordner darf wie in Dateien ein Link innerhalb der Wurzel sein.
// Darunter folgen wir weder Links noch Geräten, Sockets oder dem Papierkorb.
func (s *Service) directory(ctx context.Context, p string) (Root, *os.File, error) {
	r, rel, err := s.resolve(ctx, p)
	if err != nil {
		return r, nil, err
	}
	root, err := os.OpenRoot(r.host)
	if err != nil {
		return r, nil, mapErr(err)
	}
	defer root.Close()
	d, err := openDir(r, root, rel)
	return r, d, err
}

type walkVisitor func(parent *os.File, name, rel string, st unix.Stat_t, directory bool) error

func visitTree(ctx context.Context, r Root, base string, d *os.File, rel string, visit walkVisitor) (int64, error) {
	var total int64
	if strings.Count(rel, "/") > 128 {
		return 0, svc.Bad("too_deep", "Der Ordner ist zu tief verschachtelt.")
	}
	fd := int(d.Fd())
	for {
		names, err := d.Readdirnames(256)
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return 0, err
		}
		for _, n := range names {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			if reserved(n) || n == ".zfs" || temporaryEntry(n) {
				continue
			}
			var st unix.Stat_t
			if err := unix.Fstatat(fd, n, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return 0, err
			}
			sub := path.Join(rel, n)
			switch st.Mode & unix.S_IFMT {
			case unix.S_IFDIR:
				child, _, err := openSub(fd, n)
				if err != nil {
					return 0, err
				}
				if r.offlineAt(child, path.Join(base, sub), "") {
					child.Close()
					return 0, offlineErr()
				}
				if err = visit(d, n, sub, st, true); err != nil {
					child.Close()
					return 0, err
				}
				size, err := visitTree(ctx, r, base, child, sub, visit)
				child.Close()
				if err != nil {
					return 0, err
				}
				total += size
			case unix.S_IFREG:
				if err := visit(d, n, sub, st, false); err != nil {
					return 0, err
				}
				total += st.Size
			}
		}
	}
}

type cancelReader struct {
	ctx context.Context
	r   io.Reader
}

func (c cancelReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}

type fileRef struct {
	rel      string
	dev, ino uint64
	size     int64
	mtime    unix.Timespec
}

func ref(rel string, st unix.Stat_t) fileRef { return fileRef{rel, st.Dev, st.Ino, st.Size, st.Mtim} }

// Beim erneuten Öffnen auch die Eltern ohne Links durchlaufen und vor
// sowie nach dem Lesen prüfen, ob sich die Datei verändert hat.
func (f fileRef) copyTo(ctx context.Context, d *os.File, w io.Writer) error {
	return f.copyBuffered(ctx, d, w, nil)
}

// Like io.CopyN, a short read is an error even if the source ended cleanly.
func copyExact(w io.Writer, r io.Reader, size int64, buf []byte) error {
	if buf == nil {
		_, err := io.CopyN(w, r, size)
		return err
	}
	n, err := io.CopyBuffer(w, io.LimitReader(r, size), buf)
	if err == nil && n != size {
		return io.ErrUnexpectedEOF
	}
	return err
}

func (f fileRef) copyBuffered(ctx context.Context, d *os.File, w io.Writer, buf []byte) error {
	fd, err := safeopen.Open(int(d.Fd()), f.rel, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return err
	}
	src := os.NewFile(uintptr(fd), f.rel)
	defer src.Close()
	check := func() error {
		var st unix.Stat_t
		if e := unix.Fstat(fd, &st); e != nil {
			return e
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || f != ref(f.rel, st) {
			return svc.Conflict("file_changed", "Eine Datei wurde während des Lesens geändert. Bitte erneut versuchen.")
		}
		return nil
	}
	if err = check(); err != nil {
		return err
	}
	if err = copyExact(w, cancelReader{ctx, src}, f.size, buf); err != nil {
		return err
	}
	return check()
}

type SizeEntry struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}
type Duplicate struct {
	Paths []string `json:"paths"`
	Bytes int64    `json:"bytes"`
}
type Analysis struct {
	Bytes      int64       `json:"bytes"`
	Count      int         `json:"count"`
	Files      []SizeEntry `json:"files"`
	Folders    []SizeEntry `json:"folders"`
	Duplicates []Duplicate `json:"duplicates"`
	Limited    bool        `json:"limited"`
}

var analyzing atomic.Bool

func (s *Service) Analyze(ctx context.Context, p string, duplicates bool) (Analysis, error) {
	a := Analysis{Files: []SizeEntry{}, Folders: []SizeEntry{}, Duplicates: []Duplicate{}}
	if !analyzing.CompareAndSwap(false, true) {
		return a, svc.Conflict("busy", "Es läuft schon eine Analyse.")
	}
	defer analyzing.Store(false)
	r, d, err := s.directory(ctx, p)
	if err != nil {
		return a, err
	}
	defer d.Close()
	sizes := map[int64][]fileRef{}
	seen := map[[2]uint64]bool{}
	folders := map[string]int64{}
	a.Bytes, err = visitTree(ctx, r, p, d, "", func(_ *os.File, _, rel string, st unix.Stat_t, dir bool) error {
		if a.Count+len(folders) >= 250000 {
			return svc.Bad("large_analysis", "Zu viele Einträge. Bitte einen Unterordner wählen.")
		}
		if dir {
			folders[rel] = 0
			return nil
		}
		a.Count++
		a.Files = append(a.Files, SizeEntry{path.Join(p, rel), st.Size})
		folders[path.Dir(rel)] += st.Size
		key := [2]uint64{st.Dev, st.Ino}
		if duplicates && st.Size > 0 && !seen[key] {
			seen[key] = true
			sizes[st.Size] = append(sizes[st.Size], ref(rel, st))
		}
		return nil
	})
	if err != nil {
		return a, scanError(err)
	}
	// Einmal von den tiefsten Ordnern nach oben summieren.
	paths := make([]string, 0, len(folders))
	for k := range folders {
		if k != "." {
			paths = append(paths, k)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(paths)))
	for _, k := range paths {
		v := folders[k]
		folders[path.Dir(k)] += v
		a.Folders = append(a.Folders, SizeEntry{path.Join(p, k), v})
	}
	top := func(items []SizeEntry) []SizeEntry {
		sort.Slice(items, func(i, j int) bool {
			if items[i].Bytes == items[j].Bytes {
				return items[i].Path < items[j].Path
			}
			return items[i].Bytes > items[j].Bytes
		})
		return items[:min(len(items), 20)]
	}
	a.Files, a.Folders = top(a.Files), top(a.Folders)
	var keys []int64
	for n, group := range sizes {
		if len(group) > 1 {
			keys = append(keys, n)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] > keys[j] })
	budget := int64(32 << 30)
	for _, n := range keys {
		groups := map[string][]string{}
		for _, f := range sizes[n] {
			if n > budget {
				a.Limited = true
				break
			}
			budget -= n
			h := sha256.New()
			if err = f.copyTo(ctx, d, h); err != nil {
				return a, scanError(err)
			}
			key := string(h.Sum(nil))
			groups[key] = append(groups[key], path.Join(p, f.rel))
		}
		for _, g := range groups {
			if len(g) < 2 {
				continue
			}
			sort.Strings(g)
			if len(g) > 50 {
				a.Limited = true
				g = g[:50]
			}
			a.Duplicates = append(a.Duplicates, Duplicate{g, n})
			if len(a.Duplicates) == 20 {
				a.Limited = true
				return a, nil
			}
		}
	}
	return a, nil
}
func scanError(err error) error {
	var se *svc.Error
	if errors.As(err, &se) || errors.Is(err, context.Canceled) {
		return err
	}
	return mapErr(err)
}
