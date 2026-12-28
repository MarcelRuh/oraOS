package files

import (
	"context"
	"os"
	"path"
	"time"

	"golang.org/x/sys/unix"
)

func versionName(id, name string) string {
	prefix := "version-" + id
	if len(prefix)+1+len(path.Base(name)) <= 255 {
		return prefix + "-" + path.Base(name)
	}
	return prefix
}

// Stage the verified incoming file in the private bin. A single atomic
// exchange publishes the new file and puts the previous one in its slot.
// The pending record is written first, so even a crash just after exchange
// leaves enough information to restore the previous file.
func (x *syncRun) exchangeVersion(op syncOp, d *os.File, tmp string, old, fresh syncEntry) error {
	r := x.roots[op.to]
	bin, err := r.bin(true)
	if err != nil {
		return err
	}
	defer bin.Close()
	bf, fd := int(bin.Fd()), int(d.Fd())
	id := newJournalID()
	name, hidden := path.Base(op.name), "sync-"+id
	target := x.plan.Source
	if op.to != 0 {
		target = x.plan.Targets[op.to-1]
	}
	days := x.plan.TrashDays
	if days == 0 {
		days = 30
	}
	now := time.Now().UTC()
	item := recycled{SyncRecord: SyncRecord{ID: id, At: now.Format(time.RFC3339), Plan: x.plan.label(), Run: x.runID, Action: "version", Path: op.name, Message: versionName(id, op.name), To: target, Expires: now.AddDate(0, 0, days).Format(time.RFC3339)}, Root: r.key, Inode: old.ino, Size: old.size, Mtime: old.mtime}
	if r.network {
		item.Hash = old.hash
	}
	if err = x.jobs.saveTrash(x.ctx, item); err != nil {
		return err
	}
	ctx := context.WithoutCancel(x.ctx)
	if r.network {
		// SMB does not support RENAME_EXCHANGE. Journal the old version
		// before moving it, and publish only into an unoccupied name.
		return x.networkVersion(op, d, bin, tmp, hidden, old, fresh, item)
	}
	published, staged := false, false
	defer func() {
		if published {
			return
		}
		if staged && matches(bf, hidden, fresh, false) {
			_ = unix.Unlinkat(bf, hidden, 0)
		}
		_ = x.jobs.forget(ctx, id)
	}()
	if !matches(fd, tmp, fresh, true) {
		return syncChanged()
	}
	if err = unix.Renameat2(fd, tmp, bf, hidden, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	staged = true
	if err = x.check(); err != nil {
		return err
	}
	if !matches(bf, hidden, fresh, false) || !matches(fd, name, old, true) || realDir(d, "") != path.Join(r.host, path.Dir(op.name)) || realDir(bin, "") != path.Join(r.host, TrashDir) {
		return syncChanged()
	}
	if err = unix.Renameat2(bf, hidden, fd, name, unix.RENAME_EXCHANGE); err != nil {
		return err
	}
	published = true
	var st unix.Stat_t
	if !matches(bf, hidden, old, false) || !matches(fd, name, fresh, false) || unix.Fstatat(bf, hidden, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
		if matches(fd, name, fresh, false) && unix.Renameat2(bf, hidden, fd, name, unix.RENAME_EXCHANGE) == nil {
			published = false
		}
		return syncChanged()
	}
	for _, dir := range []*os.File{bin, d, r.dir} {
		if err = dir.Sync(); err != nil {
			return err
		}
	}
	item.Changed = st.Ctim
	return x.jobs.saveTrash(ctx, item)
}
