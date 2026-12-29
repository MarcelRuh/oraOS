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
	"oraos/internal/safeopen"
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
	return x.partialFor(o, x.trees[o.from][o.name], create)
}

// Count only allocated blocks that belong to this exact operation. The
// transfer still verifies all content, including partially written blocks.
func (x *syncRun) allocatedPartial(o syncOp, src syncEntry) (int64, error) {
	p, err := x.partialFor(o, src, false)
	if err != nil || p == nil {
		return 0, err
	}
	defer p.file.Close()
	defer p.bin.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(p.file.Fd()), &st); err != nil {
		return 0, err
	}
	return max(0, min(st.Blocks*512, st.Size, src.size)), nil
}

// Bind the private staging file to its destination and inode on disk.
// A rescue may have a new session and source mount after reinstallation,
// but must still match the selected recovery directory and verified digest.
const partialAttr = "user.oraos.partial"

func (x *syncRun) diskPartial(o syncOp, src syncEntry) string {
	scope := "copy"
	if c := x.checkpoint; c != nil {
		scope = fmt.Sprintf("rescue:%d:%s", c.Inode, src.hash)
	}
	return fmt.Sprintf("part-v2-%x", sha256.Sum256([]byte(scope+"\x00"+o.name)))
}

func marker(name, inode string) []byte { return []byte(name + ":" + inode) }

func checkPartial(fd int, name, inode string) bool {
	want := marker(name, inode)
	b := make([]byte, len(want))
	n, err := unix.Fgetxattr(fd, partialAttr, b)
	return err == nil && n == len(want) && bytes.Equal(b, want)
}

func (x *syncRun) partialFor(o syncOp, src syncEntry, create bool) (*partialCopy, error) {
	r := x.roots[o.to]
	if !x.plan.Resume || x.plan.Mode != "copy" || src.size < partialMin {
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
	source := x.roots[o.from].key
	if x.checkpoint != nil {
		// A different backup disk may supply the same verified file on resume.
		source = "rescue\x00" + x.checkpoint.ID + "\x00" + src.hash
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(source+"\x00"+r.key+"\x00"+o.name)))
	p := &partialCopy{network: r.network, bin: bin, key: key, db: db}
	var inode string
	e = db.QueryRowContext(x.ctx, "SELECT name,inode FROM partials WHERE id=?", key).Scan(&p.name, &inode)
	fd := int(bin.Fd())
	stable := x.diskPartial(o, src)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return nil, e
	}
	registered := e == nil
	if registered && (len(p.name) < 25 || len(p.name) > 128 || !strings.HasPrefix(p.name, "part-") || strings.ContainsAny(p.name, "/\x00") || inode == "") {
		return nil, syncChanged()
	}
	if !registered {
		p.name = stable
	}
	var st unix.Stat_t
	e = unix.Fstatat(fd, p.name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if registered && errors.Is(e, unix.ENOENT) && p.name != stable {
		registered = false
		p.name = stable
		e = unix.Fstatat(fd, p.name, &st, unix.AT_SYMLINK_NOFOLLOW)
	}
	fresh := errors.Is(e, unix.ENOENT)
	if fresh {
		if !create {
			return nil, nil
		}
		// Only rename after the marker is durable. A filesystem without user
		// xattrs retains the original database-only, random-name mechanism.
		p.name = "part-" + rand.Text()
	} else {
		if e != nil {
			return nil, e
		}
		if !registered {
			inode = fmt.Sprint(st.Ino)
		}
		if !ownedPartial(st, inode) || st.Dev != devOf(bin) {
			return nil, syncChanged()
		}
	}
	p.file, e = openPartialFile(fd, p.name, fresh, create)
	if e != nil {
		return nil, e
	}
	out := int(p.file.Fd())
	defer func() {
		if !ok {
			p.file.Close()
		}
	}()
	if e = unix.Fstat(out, &st); e != nil {
		return nil, e
	}
	if fresh {
		inode = fmt.Sprint(st.Ino)
	}
	if !ownedPartial(st, inode) || st.Dev != devOf(bin) || realDir(bin, "") != path.Join(r.host, TrashDir) {
		if fresh {
			_ = unix.Unlinkat(fd, p.name, 0)
			return nil, nil
		}
		return nil, syncChanged()
	}
	if !r.network {
		if e = unix.Flock(out, unix.LOCK_EX|unix.LOCK_NB); e != nil {
			return nil, e
		}
	}
	if fresh {
		e = unix.Fsetxattr(out, partialAttr, marker(stable, inode), unix.XATTR_CREATE)
		switch {
		case e == nil:
			if e = p.file.Sync(); e == nil {
				e = installNew(r.network, fd, p.name, fd, stable)
			}
			if e != nil {
				_ = unix.Unlinkat(fd, p.name, 0)
				return nil, e
			}
			p.name = stable
		case errors.Is(e, unix.EOPNOTSUPP), errors.Is(e, unix.EPERM), errors.Is(e, unix.EACCES):
		default:
			_ = unix.Unlinkat(fd, p.name, 0)
			return nil, e
		}
		if e = bin.Sync(); e != nil {
			return nil, e
		}
	} else if strings.HasPrefix(p.name, "part-v2-") && (p.name != stable || !checkPartial(out, p.name, inode)) {
		return nil, syncChanged()
	}
	if create && (fresh || !registered) {
		_, e = db.ExecContext(x.ctx, "INSERT OR REPLACE INTO partials(id,name,inode) VALUES(?,?,?)", key, p.name, inode)
		if e != nil {
			return nil, e
		}
	}
	ok = true
	return p, nil
}

// RestrictSUIDSGID can disable openat2. Keep safeopen's fallback read-only:
// create a single new name exclusively in the pinned private directory, or
// reopen an existing regular file through its checked descriptor.
func openPartialFile(dir int, name string, fresh, writable bool) (*os.File, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") || (fresh && !writable) {
		return nil, unix.EINVAL
	}
	const flags = unix.O_CLOEXEC | unix.O_NONBLOCK
	if fresh {
		fd, err := unix.Openat(dir, name, flags|unix.O_NOFOLLOW|unix.O_RDWR|unix.O_CREAT|unix.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), name), nil
	}
	const resolve = unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV
	fd, err := safeopen.Open(dir, name, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: resolve})
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, syncChanged()
	}
	mode := unix.O_RDONLY
	if writable {
		mode = unix.O_RDWR
	}
	out, err := unix.Open(fmt.Sprintf("/proc/self/fd/%d", fd), flags|mode, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(out), name), nil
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
	if strings.HasPrefix(p.name, "part-v2-") {
		if err := unix.Fremovexattr(int(p.file.Fd()), partialAttr); err != nil {
			return err
		}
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
	// Bound the amount of dirty rescue data lost in a sudden reboot.
	if w.x.checkpoint != nil && w.off>>22 != (w.off+int64(n))>>22 {
		if err := w.f.Sync(); err != nil {
			return 0, err
		}
	}
	w.off += int64(n)
	w.x.jobs.advance(int64(n))
	return n, nil
}
