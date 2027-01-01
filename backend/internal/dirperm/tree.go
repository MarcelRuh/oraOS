package dirperm

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"

	"golang.org/x/sys/unix"
	"oraos/internal/safeopen"
)

// Begrenzt die offenen Verzeichnisse und den Speicher für eine Rücknahme
// über alle gewählten Einbindungen eines Auftrags hinweg.
const (
	maxDepth   = 128
	maxJournal = 64 << 20
)

var ErrLimit = errors.New("zu viele oder zu tief verschachtelte ACL-Änderungen")

type change struct {
	root      *os.File
	rel       string
	dev, ino  uint64
	uid, gid  uint32
	old, want []entry
}

// Batch hält nur die gewählten Wurzeln offen, keine Deskriptoren pro Datei.
// Der Aufrufer hält die Wurzeln bis zum Abschluss oder Undo offen.
type Batch struct {
	changes                 []change
	bytes, visited, skipped int
}

// Counts zählt veränderte ACLs und übersprungene Einträge, jeweils ohne Pfade.
func (b *Batch) Counts() (changed, skipped int) {
	return len(b.changes), b.skipped
}

// GrantAutomatic überspringt einen ganzen Bind-Mount bei bekannten
// ACL- oder Größenbeschränkungen. Bereits erfolgreiche Einbindungen
// bleiben bis zum App-Start im gemeinsamen Rücknahmejournal.
func (b *Batch) GrantAutomatic(ctx context.Context, root *os.File, uid uint32, progress func(int)) (unavailable bool, err error) {
	before := *b
	err = b.Grant(ctx, root, uid, true, progress)
	switch {
	case errors.Is(err, ErrMasked), errors.Is(err, ErrLimit),
		errors.Is(err, unix.EOPNOTSUPP), errors.Is(err, unix.EROFS),
		errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM),
		errors.Is(err, unix.ESTALE), errors.Is(err, unix.ENOENT):
		// Gesperrte oder während des Durchlaufs ausgetauschte Ordner
		// nur auslassen, wenn sich alle Teiländerungen zurücknehmen lassen.
	default:
		return false, err
	}
	part := Batch{changes: b.changes[len(before.changes):]}
	if err := part.Undo(); err != nil {
		return false, err
	}
	clear(part.changes)
	before.visited = b.visited
	*b = before
	return true, nil
}

// Grant bezieht bei recursive auch die vorhandenen Inhalte mit ein.
// Bei Fehlern muss der Aufrufer Undo für den gesamten Auftrag aufrufen.
func (b *Batch) Grant(ctx context.Context, root *os.File, uid uint32, recursive bool, progress func(int)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if recursive {
		// Eigene Leseposition auch bei mehrfacher Verwendung desselben Ordners.
		fd, err := unix.Openat(int(root.Fd()), ".", unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_RDONLY, 0)
		if err != nil {
			return err
		}
		dir := os.NewFile(uintptr(fd), ".")
		defer dir.Close()
		if err := b.walk(ctx, root, dir, "", uid, 0, progress); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return b.apply(root, "", root, uid)
}

func (b *Batch) walk(ctx context.Context, root, dir *os.File, prefix string, uid uint32, depth int, progress func(int)) error {
	if depth > maxDepth {
		return ErrLimit
	}
	for {
		names, err := dir.Readdirnames(128)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		for _, name := range names {
			b.visited++
			if progress != nil {
				progress(b.visited)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			switch name {
			case ".zfs", "lost+found", ".oraos-trash":
				b.skipped++
				continue
			}
			rel := prefix + name
			if len(rel) >= unix.PathMax {
				return ErrLimit
			}
			f, isDir, err := openChild(root, rel)
			// Zwischen Readdirnames und dem Öffnen kann z.B. ein Download
			// verschwinden. Für diesen Eintrag wurde noch keine ACL geändert.
			if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.EXDEV) || errors.Is(err, unix.ELOOP) {
				b.skipped++
				continue
			}
			if err != nil {
				return err
			}
			if f == nil {
				b.skipped++
				continue
			}
			// Kinder vor dem Ordner bearbeiten. Bei einem Fehler in einem
			// Teilbaum bleiben dessen übergeordnete Ordner unverändert.
			if isDir {
				err = b.walk(ctx, root, f, rel+"/", uid, depth+1, progress)
			}
			if err == nil {
				err = ctx.Err()
			}
			if err == nil {
				err = b.apply(root, rel, f, uid)
			}
			f.Close()
			if err != nil {
				return err
			}
		}
	}
}

// Immer von der festgehaltenen Wurzel auflösen. O_PATH berührt weder
// Geräte noch FIFOs. Erst den geprüften Inode über den eigenen FD öffnen,
// damit ein Austausch des Namens kein anderes Ziel einschleusen kann.
func pinChild(root *os.File, rel string) (int, error) {
	return safeopen.Open(int(root.Fd()), rel, &unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV | unix.RESOLVE_BENEATH,
	})
}

func openChild(root *os.File, rel string) (*os.File, bool, error) {
	fd, err := pinChild(root, rel)
	if err != nil {
		return nil, false, err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, false, err
	}
	dir := st.Mode&unix.S_IFMT == unix.S_IFDIR
	if !dir && !regular(&st) {
		return nil, false, nil
	}
	child, err := unix.Open("/proc/self/fd/"+strconv.Itoa(fd), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, false, err
	}
	if !dir {
		// Keine schreibbaren privilegierten Programme hinterlassen.
		_, err := unix.Fgetxattr(child, "security.capability", nil)
		if err == nil {
			unix.Close(child)
			return nil, false, nil
		}
		if err != unix.ENODATA && err != unix.EOPNOTSUPP {
			unix.Close(child)
			return nil, false, err
		}
	}
	return os.NewFile(uintptr(child), rel), dir, nil
}

func regular(st *unix.Stat_t) bool {
	return st.Mode&unix.S_IFMT == unix.S_IFREG && st.Nlink == 1 && st.Mode&(unix.S_ISUID|unix.S_ISGID) == 0
}

func (b *Batch) apply(root *os.File, rel string, f *os.File, uid uint32) error {
	var st unix.Stat_t
	old, err := readAccess(int(f.Fd()), &st)
	if err != nil {
		return err
	}
	bits := uint16(7)
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		if rel == "" {
			return unix.ENOTDIR
		}
		if !regular(&st) {
			return unix.ESTALE
		}
		bits = 6
	} else if rel != "" {
		// Nach einem langen Durchlauf darf ein inzwischen aus dem Baum
		// verschobener Ordner keine Rechte über seinen alten FD erhalten.
		fd, err := pinChild(root, rel)
		if err != nil {
			return err
		}
		var current unix.Stat_t
		err = unix.Fstat(fd, &current)
		unix.Close(fd)
		if err != nil {
			return err
		}
		if current.Dev != st.Dev || current.Ino != st.Ino {
			return unix.ESTALE
		}
	}
	want, err := grantUser(old, uid, st.Uid, bits)
	if err != nil {
		return err
	}
	if slices.Equal(old, want) {
		return nil
	}
	// Reserven für Slice-Kapazitäten, Pfad und Metadaten einrechnen.
	size := 256 + len(rel) + 8*(cap(old)+cap(want))
	if b.bytes+size > maxJournal {
		return ErrLimit
	}
	if err = writeAccess(int(f.Fd()), want); err != nil {
		return err
	}
	b.bytes += size
	b.changes = append(b.changes, change{root, rel, uint64(st.Dev), st.Ino, st.Uid, st.Gid, old, want})
	return nil
}

// Undo überschreibt weder fremde ACL-Änderungen noch Ersatzdateien.
// Bei Konflikten alle übrigen Änderungen trotzdem zurücknehmen.
func (b *Batch) Undo() error {
	var first error
	for i := len(b.changes) - 1; i >= 0; i-- {
		if err := b.changes[i].undo(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (c *change) undo() error {
	f := c.root
	if c.rel != "" {
		child, _, err := openChild(c.root, c.rel)
		if err != nil {
			return err
		}
		if child == nil {
			return unix.ESTALE
		}
		defer child.Close()
		f = child
	}
	var st unix.Stat_t
	got, err := readAccess(int(f.Fd()), &st)
	if err != nil {
		return err
	}
	if uint64(st.Dev) != c.dev || st.Ino != c.ino || st.Uid != c.uid || st.Gid != c.gid || !slices.Equal(got, c.want) {
		return unix.ESTALE
	}
	return writeAccess(int(f.Fd()), c.old)
}
