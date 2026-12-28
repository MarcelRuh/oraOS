package files

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"golang.org/x/sys/unix"
)

// Only resume a file that this server created in a private directory on
// the pinned volume. Never trust a filename, length or offset from a disk.
type partialCopy struct {
	network bool
	bin     *os.File
	file    *os.File
	name    string
	key     string
	db      *sql.DB
}

const partialMin = 8 << 20

func (x *syncRun) openPartial(o syncOp, create bool) (*partialCopy, error) {
	r := x.roots[o.to]
	if !x.plan.Resume || x.plan.Mode != "copy" || x.trees[o.from][o.name].size < partialMin {
		return nil, nil
	}
	bin, e := r.bin(create)
	if e != nil {
		return nil, nil
	} // No private directory, use normal staging.
	ok := false
	defer func() {
		if !ok {
			bin.Close()
		}
	}()
	db, e := x.jobs.Folders.Files.Store.SyncHistory(x.ctx)
	if e != nil {
		return nil, e
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(x.roots[o.from].key+"\x00"+r.key+"\x00"+o.name)))
	p := &partialCopy{network: r.network, bin: bin, key: key, db: db}
	var inode string
	e = db.QueryRowContext(x.ctx, "SELECT name,inode FROM partials WHERE id=?", key).Scan(&p.name, &inode)
	fd := int(bin.Fd())
	flags := unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_RDWR
	out := -1
	if e == nil {
		if len(p.name) < 25 || len(p.name) > 128 || !strings.HasPrefix(p.name, "part-") || strings.Contains(p.name, "/") {
			return nil, syncChanged()
		}
		var st unix.Stat_t
		e = unix.Fstatat(fd, p.name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if e == nil {
			if !ownedPartial(st, inode) {
				return nil, syncChanged()
			}
			out, e = unix.Openat(fd, p.name, flags, 0)
		}
	}
	if errors.Is(e, sql.ErrNoRows) || errors.Is(e, unix.ENOENT) {
		if !create {
			return nil, nil
		}
		p.name = "part-" + rand.Text()
		out, e = unix.Openat(fd, p.name, flags|unix.O_CREAT|unix.O_EXCL, 0600)
		inode = ""
	}
	if e != nil {
		return nil, e
	}
	p.file = os.NewFile(uintptr(out), p.name)
	defer func() {
		if !ok {
			p.file.Close()
		}
	}()
	var st unix.Stat_t
	if e = unix.Fstat(out, &st); e != nil {
		return nil, e
	}
	if inode == "" {
		inode = fmt.Sprint(st.Ino)
		if !ownedPartial(st, inode) {
			_ = unix.Unlinkat(fd, p.name, 0)
			return nil, nil
		}
		if e = bin.Sync(); e == nil {
			_, e = db.ExecContext(x.ctx, "INSERT OR REPLACE INTO partials(id,name,inode) VALUES(?,?,?)", key, p.name, inode)
		}
		if e != nil {
			_ = unix.Unlinkat(fd, p.name, 0)
			return nil, e
		}
	}
	if !ownedPartial(st, inode) || realDir(bin, "") != path.Join(r.host, TrashDir) {
		return nil, syncChanged()
	}
	ok = true
	return p, nil
}
func ownedPartial(st unix.Stat_t, inode string) bool {
	return st.Mode&unix.S_IFMT == unix.S_IFREG && st.Nlink == 1 && st.Mode&07777 == 0600 && st.Uid == uint32(os.Geteuid()) && fmt.Sprint(st.Ino) == inode
}
func (p *partialCopy) publish(x *syncRun, d *os.File, tmp string) error {
	fd := int(p.bin.Fd())
	var a, b unix.Stat_t
	if unix.Fstat(int(p.file.Fd()), &a) != nil || unix.Fstatat(fd, p.name, &b, unix.AT_SYMLINK_NOFOLLOW) != nil || !ownedPartial(b, fmt.Sprint(a.Ino)) {
		return syncChanged()
	}
	if e := installNew(p.network, fd, p.name, int(d.Fd()), tmp); e != nil {
		return e
	}
	_, e := p.db.ExecContext(x.ctx, "DELETE FROM partials WHERE id=? AND name=?", p.key, p.name)
	return e
}

// Re-read and compare each block. This repairs torn writes, also when a
// source was replaced between runs. Full SHA-256 readback follows as usual.
type continuingWriter struct {
	x       *syncRun
	f       *os.File
	scratch []byte
	off     int64
}

func (w *continuingWriter) Write(b []byte) (int, error) {
	if e := w.x.check(); e != nil {
		return 0, e
	}
	if cap(w.scratch) < len(b) {
		w.scratch = make([]byte, len(b))
	}
	tmp := w.scratch[:len(b)]
	n, e := w.f.ReadAt(tmp, w.off)
	if e != nil && !errors.Is(e, io.EOF) {
		return 0, e
	}
	if n == len(b) && bytes.Equal(tmp, b) {
		w.x.jobs.mu.Lock()
		w.x.jobs.status.Continued += int64(n)
		w.x.jobs.mu.Unlock()
	} else {
		if e = w.x.throttle(len(b)); e != nil {
			return 0, e
		}
		n, e = w.f.WriteAt(b, w.off)
		if e != nil {
			return n, e
		}
	}
	w.off += int64(n)
	w.x.jobs.advance(int64(n))
	return n, nil
}
