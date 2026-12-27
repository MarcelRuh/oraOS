package files

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"oraos/internal/svc"
)

type syncRun struct {
	ctx   context.Context
	jobs  *SyncJobs
	roots syncRoots
	trees []syncTree
	count int
}

func syncChanged() error {
	return svc.Conflict("sync_changed", "Quelle oder Ziel wurde geändert. Bitte neu prüfen.")
}
func (x *syncRun) check() error { return x.jobs.check(x.ctx) }
func (x *syncRun) current(name string) {
	j := x.jobs
	j.mu.Lock()
	j.status.Current = name
	j.mu.Unlock()
}

type syncWriter struct {
	run      *syncRun
	out      io.Writer
	progress bool
}

func (w syncWriter) Write(p []byte) (int, error) {
	if e := w.run.check(); e != nil {
		return 0, e
	}
	n, e := w.out.Write(p)
	if w.progress {
		w.run.jobs.advance(int64(n))
	}
	return n, e
}

func (x *syncRun) scan(i int) (syncTree, error) {
	t := syncTree{}
	r := x.roots[i]
	if r.missing {
		return t, nil
	}
	d, err := syncDir(r.dir, ".", false)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	err = x.walk(r, d, "", t)
	return t, err
}

func (x *syncRun) walk(root *syncRoot, d *os.File, rel string, t syncTree) error {
	if strings.Count(rel, "/") > 128 {
		return svc.Bad("too_deep", "Der Ordner ist zu tief verschachtelt.")
	}
	var before, after unix.Stat_t
	fd := int(d.Fd())
	if err := unix.Fstat(fd, &before); err != nil {
		return err
	}
	for {
		if err := x.check(); err != nil {
			return err
		}
		names, err := d.Readdirnames(256)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		for _, name := range names {
			if reserved(name) || name == ".zfs" || temporaryEntry(name) {
				continue
			}
			sub := path.Join(rel, name)
			x.count++
			if x.count > 500000 || len(sub) >= 4096 || !utf8.ValidString(sub) {
				return svc.Bad("sync_size", "Bitte kleinere Teilordner auswählen und Dateinamen prüfen (maximal 500.000 Einträge je Abgleich).")
			}
			if err = x.check(); err != nil {
				return err
			}
			var st unix.Stat_t
			if err = unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return err
			}
			e := syncEntry{fileRef: ref(sub, st), ctime: st.Ctim}
			switch st.Mode & unix.S_IFMT {
			case unix.S_IFDIR:
				e.kind = "dir"
				child, err := syncDir(d, name, root.nested[path.Join(root.host, sub)])
				if err != nil {
					return err
				}
				err = x.walk(root, child, sub, t)
				child.Close()
				if err != nil {
					return err
				}
			case unix.S_IFREG:
				if st.Dev != before.Dev {
					return syncChanged()
				}
				x.current(sub)
				e.kind = "file"
				h := sha256.New()
				if err = ref(name, st).copyTo(x.ctx, d, syncWriter{x, h, false}); err != nil {
					return err
				}
				e.hash = fmt.Sprintf("%x", h.Sum(nil))
			default:
				// Keep an explicit blocker, so a link replacing a source file can
				// never turn into a request to delete its counterpart.
				e.kind = "blocked"
			}
			t[sub] = e
		}
	}
	if err := unix.Fstat(fd, &after); err != nil {
		return err
	}
	if before.Mtim != after.Mtim || before.Ctim != after.Ctim {
		return syncChanged()
	}
	return nil
}
