package files

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path"

	"golang.org/x/sys/unix"
)

// Prefer a single rename. A hard link is also exclusive on network
// filesystems without rename flags. Only use it from our staging names.
func installNew(network bool, from int, tmp string, to int, name string) error {
	err := unix.Renameat2(from, tmp, to, name, unix.RENAME_NOREPLACE)
	if !network || (!errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.EOPNOTSUPP)) {
		return err
	}
	var before, after unix.Stat_t
	if unix.Fstatat(from, tmp, &before, unix.AT_SYMLINK_NOFOLLOW) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG {
		return syncChanged()
	}
	if err = unix.Linkat(from, tmp, to, name, 0); err != nil {
		return err
	}
	if unix.Fstatat(from, tmp, &after, unix.AT_SYMLINK_NOFOLLOW) != nil || before.Dev != after.Dev || before.Ino != after.Ino {
		return syncChanged()
	}
	return unix.Unlinkat(from, tmp, 0)
}

// NFS lacks RENAME_NOREPLACE. Reserve the random name in our checked,
// private bin with an exclusive hard link to our staging file. A plain
// rename may replace that reservation only, never a public destination.
// The public name is published separately using installNew.
func reserveVersion(fd, bf int, tmp, name, hidden string, old, fresh syncEntry) error {
	if err := unix.Linkat(fd, tmp, bf, hidden, 0); err != nil {
		return err
	}
	moved := false
	defer func() {
		if !moved && matches(bf, hidden, fresh, false) {
			_ = unix.Unlinkat(bf, hidden, 0)
		}
	}()
	if !matches(bf, hidden, fresh, false) || !matches(fd, tmp, fresh, false) || !matches(fd, name, old, true) {
		return syncChanged()
	}
	if err := unix.Renameat(fd, name, bf, hidden); err != nil {
		return err
	}
	moved = true
	return nil
}

// Some SMB servers update mtime on rename. Verify the pinned inode and
// content before accepting a new timestamp, including after a crash.
func networkHash(ctx context.Context, d *os.File, name string, st unix.Stat_t, want string) bool {
	sum := sha256.New()
	return want != "" && ref(name, st).copyTo(ctx, d, sum) == nil && fmt.Sprintf("%x", sum.Sum(nil)) == want
}

// Never overwrite a concurrent writer. If power or the connection is lost
// between the two renames, the original remains recoverable from the bin.
func (x *syncRun) networkVersion(op syncOp, d, bin *os.File, tmp, hidden string, old, fresh syncEntry, item recycled) error {
	ctx := context.WithoutCancel(x.ctx)
	r := x.roots[op.to]
	fd, bf := int(d.Fd()), int(bin.Fd())
	name := path.Base(op.name)
	if !matches(fd, tmp, fresh, true) || !matches(fd, name, old, true) || realDir(d, "") != path.Join(r.host, path.Dir(op.name)) || realDir(bin, "") != path.Join(r.host, TrashDir) {
		_ = x.jobs.forget(ctx, item.ID)
		return syncChanged()
	}
	err := unix.Renameat2(fd, name, bf, hidden, unix.RENAME_NOREPLACE)
	reserved := errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP)
	if reserved {
		err = reserveVersion(fd, bf, tmp, name, hidden, old, fresh)
	}
	if err != nil {
		if matches(fd, name, old, true) {
			_ = x.jobs.forget(ctx, item.ID)
		}
		return err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(bf, hidden, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Dev != old.dev || st.Ino != old.ino || st.Size != old.size || (st.Mtim != old.mtime && !networkHash(x.ctx, bin, hidden, st, old.hash)) {
		if installNew(true, bf, hidden, fd, name) == nil {
			_ = x.jobs.forget(ctx, item.ID)
		}
		return syncChanged()
	}
	old.mtime = st.Mtim
	item.Mtime = st.Mtim
	item.Changed = st.Ctim
	published := false
	defer func() {
		// If validation, journaling or publication failed, try to put the
		// original back without replacing a concurrent file. Otherwise keep
		// the recoverable journal entry.
		if !published && matches(bf, hidden, old, false) && realDir(d, "") == path.Join(r.host, path.Dir(op.name)) && installNew(true, bf, hidden, fd, name) == nil {
			if d.Sync() == nil && bin.Sync() == nil {
				_ = x.jobs.forget(ctx, item.ID)
			}
		}
	}()
	if err := bin.Sync(); err != nil {
		return err
	}
	if err := x.jobs.saveTrash(ctx, item); err != nil {
		return err
	}
	// Creating and replacing the reservation changes the link count and
	// ctime. Recheck the entire staged file before allowing publication.
	if reserved {
		var staged unix.Stat_t
		if unix.Fstatat(fd, tmp, &staged, unix.AT_SYMLINK_NOFOLLOW) != nil || !matches(fd, tmp, fresh, false) || !networkHash(x.ctx, d, tmp, staged, x.trees[op.from][op.name].hash) {
			return syncChanged()
		}
		fresh.ctime = staged.Ctim
	}
	if !matches(fd, tmp, fresh, true) || realDir(d, "") != path.Join(r.host, path.Dir(op.name)) {
		return syncChanged()
	}
	if err := x.check(); err != nil {
		return err
	}
	if err := installNew(true, fd, tmp, fd, name); err != nil {
		return err
	}
	published = true
	if !matches(fd, name, fresh, false) {
		if unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Dev != fresh.dev || st.Ino != fresh.ino || st.Size != fresh.size || !networkHash(x.ctx, d, name, st, x.trees[op.from][op.name].hash) {
			return syncChanged()
		}
	}
	return d.Sync()
}
