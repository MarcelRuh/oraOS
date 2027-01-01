package files

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/safeopen"
	"oraos/internal/svc"
)

// A source can span known datasets. Callers must also verify the
// opened object against the identity recorded by the scan.
func (r *syncRoot) allowsNested(rel string) bool {
	for mp := range r.nested {
		if within(path.Join(r.host, rel), mp) {
			return true
		}
	}
	return false
}

// Keep writes relative to the selected root, reject links and mount
// crossings, and check the parent against the scanned directory.
func (x *syncRun) parent(index int, rel string) (*os.File, error) {
	r := x.roots[index]
	dir := path.Dir(rel)
	// Only previously scanned child datasets can be crossed. Check the
	// open parent against its recorded device and inode before writing.
	d, err := syncDir(r.dir, dir, r.allowsNested(dir))
	if err != nil {
		return nil, err
	}
	if realDir(d, "") != path.Join(r.host, dir) {
		d.Close()
		return nil, syncChanged()
	}
	if dir != "." {
		var st unix.Stat_t
		e := x.trees[index][dir]
		if unix.Fstat(int(d.Fd()), &st) != nil || st.Dev != e.dev || st.Ino != e.ino {
			d.Close()
			return nil, syncChanged()
		}
	}
	return d, nil
}

func (x *syncRun) mkdir(op syncOp, d *os.File) error {
	fd := int(d.Fd())
	name := path.Base(op.name)
	var pst, st unix.Stat_t
	if err := unix.Fstat(fd, &pst); err != nil {
		return err
	}
	if err := unix.Mkdirat(fd, name, 0700); err != nil {
		return err
	}
	cp := x.checkpoint
	restore := cp != nil && cp.Request.RestorePermissions && op.name != cp.Base && cp.work.rights[strings.TrimPrefix(op.name, cp.Base+"/")] != nil
	if !restore && !x.roots[op.to].external {
		if err := x.jobs.Folders.Files.adoptDir(fd, name, &pst); err != nil {
			return err
		}
	}
	if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || (restore && (st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0)) {
		return syncChanged()
	}
	x.trees[op.to][op.name] = syncEntry{fileRef: ref(op.name, st), kind: "dir"}
	if restore {
		if err := cp.markDirectory(d, op.name, st); err != nil {
			return err
		}
		cp.createdDirs = append(cp.createdDirs, op.name)
	}
	return d.Sync()
}

// Renaming updates ctime. Before the operation, also check it for regular
// files so that a writer preserving mtime cannot silently lose an edit.
// Directories can legitimately change as we remove their children.
func matches(d int, name string, want syncEntry, beforeRename bool) bool {
	var st unix.Stat_t
	if unix.Fstatat(d, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return false
	}
	if want.kind == "dir" {
		return st.Mode&unix.S_IFMT == unix.S_IFDIR && st.Dev == want.dev && st.Ino == want.ino
	}
	return (!beforeRename || st.Ctim == want.ctime) && want.kind == "file" && st.Mode&unix.S_IFMT == unix.S_IFREG && ref(want.rel, st) == want.fileRef
}

// Read back the synced temporary file before publishing its name. If the
// destination changed since scanning, do not overwrite the newer copy.
func (x *syncRun) copy(op syncOp, d *os.File) error {
	release, err := x.reserve(x.roots[op.from], x.roots[op.to])
	if err != nil {
		return err
	}
	defer release()
	src, dst := x.trees[op.from][op.name], x.trees[op.to][op.name]
	fd := int(d.Fd())
	var pst unix.Stat_t
	if err := unix.Fstat(fd, &pst); err != nil {
		return err
	}
	tmp := fmt.Sprintf(".oraos-upload-%x.part", randBytes())
	// Unnamed staging files disappear on a crash, even in the middle of
	// a large download. Older or removable filesystems may need a name.
	partial, err := x.openPartial(op, true)
	if err != nil {
		return err
	}
	var f *os.File
	var out int
	named := false
	if partial != nil {
		defer partial.bin.Close()
		f = partial.file
		out = int(f.Fd())
	} else {
		out, err = unix.Openat(fd, ".", unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC, 0600)
		named = err != nil
		if named {
			out, err = unix.Openat(fd, tmp, unix.O_CREAT|unix.O_EXCL|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
			if err != nil {
				return err
			}
		}
		f = os.NewFile(uintptr(out), tmp)
	}
	cleanup := true
	defer func() {
		if cleanup && named {
			var file, entry unix.Stat_t
			if unix.Fstat(out, &file) == nil && unix.Fstatat(fd, tmp, &entry, unix.AT_SYMLINK_NOFOLLOW) == nil && file.Dev == entry.Dev && file.Ino == entry.Ino {
				_ = unix.Unlinkat(fd, tmp, 0)
			}
		}
		f.Close()
	}()
	var writer io.Writer = syncWriter{x, f, true}
	if partial != nil {
		writer = &continuingWriter{x: x, f: f}
	}
	if err = src.copyBuffered(x.ctx, x.roots[op.from].dir, writer, x.buffer()); err != nil {
		return err
	}
	if partial != nil {
		if err = f.Truncate(src.size); err != nil {
			return err
		}
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if _, err = f.Seek(0, 0); err != nil {
		return err
	}
	hash := sha256.New()
	if _, err = io.CopyBuffer(syncWriter{x, hash, false}, svc.ContextReader(x.ctx, f), x.buffer()); err != nil {
		return err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != src.hash {
		return svc.Conflict("sync_hash", "Die Prüfsumme der geschriebenen Datei stimmt nicht überein. Das Original bleibt erhalten.")
	}
	if err = x.check(); err != nil {
		return err
	}
	if partial != nil {
		named = true
		if err = partial.publish(x, d, tmp); err != nil {
			return err
		}
	} else if !named {
		// Linking via our open descriptor also works for an unprivileged
		// daemon. Publish only after the checksum was verified.
		if err := unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", out), fd, tmp, unix.AT_SYMLINK_FOLLOW); err != nil {
			return err
		}
		named = true
	}
	if cp := x.checkpoint; cp != nil && cp.Request.RestorePermissions {
		rights := cp.work.rights[strings.TrimPrefix(op.name, cp.Base+"/")]
		if rights == nil || dst.kind != "" {
			return permissionsMissing()
		}
		if err = rights.apply(out); err != nil {
			return err
		}
	} else if !x.roots[op.to].external {
		owner := pst
		if dst.kind != "" {
			if err = unix.Fstatat(fd, path.Base(op.name), &owner, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return err
			}
		}
		if x.jobs.Folders.Files.Chown {
			if err = f.Chown(int(owner.Uid), int(owner.Gid)); err != nil {
				return err
			}
		}
		mode := os.FileMode(owner.Mode & 0666)
		if dst.kind == "" {
			mode |= 0600
		}
		if err = f.Chmod(mode); err != nil {
			return err
		}
	}
	tv := unix.NsecToTimeval(time.Unix(src.mtime.Sec, src.mtime.Nsec).UnixNano())
	if err = unix.Futimes(out, []unix.Timeval{tv, tv}); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	var st unix.Stat_t
	if err = unix.Fstat(out, &st); err != nil {
		return err
	}
	fresh := syncEntry{kind: "file", fileRef: ref(tmp, st), ctime: st.Ctim}
	name := path.Base(op.name)
	if !matches(fd, tmp, fresh, true) || realDir(d, "") != path.Join(x.roots[op.to].host, path.Dir(op.name)) {
		return syncChanged()
	}
	if dst.kind == "" {
		if err = installNew(x.roots[op.to].network, fd, tmp, fd, name); err != nil {
			return err
		}
		cleanup = false
	} else {
		if !matches(fd, name, dst, true) {
			return syncChanged()
		}
		return x.exchangeVersion(op, d, tmp, dst, fresh)
	}
	return d.Sync()
}

func (x *syncRun) remove(op syncOp, d *os.File) error {
	// Never recursively remove a tree. Every child was individually listed
	// and approved. A new child makes rmdir fail closed.
	root := x.roots[0]
	if realDir(root.dir, "") != root.host {
		return offlineErr()
	}
	fd, err := safeopen.Open(int(root.dir.Fd()), op.name, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS})
	if err == nil {
		unix.Close(fd)
		return syncChanged()
	}
	if !errors.Is(err, unix.ENOENT) {
		return err
	}
	fd = int(d.Fd())
	old := x.trees[op.to][op.name]
	name := path.Base(op.name)
	if !matches(fd, name, old, true) {
		return syncChanged()
	}
	if old.kind == "file" {
		return x.recycle(op, d, old)
	}
	tmp := fmt.Sprintf(".oraos-sync-%x", randBytes())
	if err = unix.Renameat2(fd, name, fd, tmp, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	flags := 0
	if old.kind == "dir" {
		flags = unix.AT_REMOVEDIR
	}
	if !matches(fd, tmp, old, false) {
		err = syncChanged()
	} else {
		err = unix.Unlinkat(fd, tmp, flags)
	}
	if err != nil {
		_ = unix.Renameat2(fd, tmp, fd, name, unix.RENAME_NOREPLACE)
		return err
	}
	return d.Sync()
}

func (x *syncRun) apply(p SyncPlan, b syncBatch) error {
	x.plan = p
	for _, r := range x.roots {
		if err := r.materialize(); err != nil {
			return err
		}
	}
	var verified time.Time
	for _, o := range b.ops {
		if o.action == "conflict" {
			if err := x.record(p, o); err != nil {
				return err
			}
			continue
		}
		if err := x.check(); err != nil {
			return err
		}
		if o.action == "delete" {
			if err := x.beforeRemoval(p, &verified); err != nil {
				return err
			}
		}
		x.current(o.name)
		d, err := x.parent(o.to, o.name)
		if err != nil {
			return err
		}
		switch o.action {
		case "copy":
			err = x.copy(o, d)
			if x.written == nil {
				x.written = map[int]bool{}
			}
			x.written[o.to] = true
		case "mkdir":
			err = x.mkdir(o, d)
		case "delete":
			err = x.remove(o, d)
		}
		d.Close()
		if err != nil {
			return err
		}
		x.jobs.mu.Lock()
		x.jobs.status.Done++
		x.jobs.mu.Unlock()
		if err := x.record(p, o); err != nil {
			return err
		}
	}
	return nil
}

func (x *syncRun) revalidate(p SyncPlan) error {
	rs, err := x.jobs.Folders.Files.syncRoots(x.ctx, p)
	if err != nil {
		return err
	}
	defer rs.close()
	if !x.roots.unchanged(rs) {
		return syncChanged()
	}
	return nil
}

func (x *syncRun) verifySource() error {
	r := x.roots[0]
	for name, e := range x.trees[0] {
		if err := x.check(); err != nil {
			return err
		}
		if e.kind == "blocked" || e.kind == "excluded" {
			continue
		}
		var st unix.Stat_t
		if unix.Fstatat(int(r.dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || e.fileRef != ref(name, st) || e.ctime != st.Ctim {
			return syncChanged()
		}
	}
	return nil
}

// Copying and pauses may take hours. Recheck every source entry before
// the first removal and after any pause, including a pause during checks.
func (x *syncRun) beforeRemoval(p SyncPlan, verified *time.Time) error {
	for {
		if err := x.check(); err != nil {
			return err
		}
		x.jobs.mu.Lock()
		ready := x.jobs.pause == nil && verified.After(x.jobs.pausedAt)
		x.jobs.mu.Unlock()
		if ready {
			return nil
		}
		started := time.Now()
		if err := x.revalidate(p); err != nil {
			return err
		}
		if err := x.verifySource(); err != nil {
			return err
		}
		*verified = started
	}
}
