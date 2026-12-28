package files

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/backupdest"
	"oraos/internal/svc"
)

// The target holds only opaque filenames. Neither the destination path nor
// the deletion deadline comes from a removable disk.
type recycled struct {
	SyncRecord
	Hash    string `json:",omitempty"`
	Root    string
	Inode   uint64
	Size    int64
	Mtime   unix.Timespec
	Changed unix.Timespec
}

func (r *syncRoot) bin(create bool) (*os.File, error) {
	if create {
		if err := unix.Mkdirat(int(r.dir.Fd()), TrashDir, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, err
		}
	}
	d, err := syncDir(r.dir, TrashDir, false)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if unix.Fstat(int(d.Fd()), &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 || realDir(d, "") != path.Join(r.host, TrashDir) {
		d.Close()
		return nil, svc.Conflict("sync_trash", "Der Papierkorb am Ziel ist nicht privat. Die Dateien bleiben erhalten.")
	}
	return d, nil
}

func (x *syncRun) recycle(op syncOp, d *os.File, old syncEntry) error {
	r := x.roots[op.to]
	bin, err := r.bin(true)
	if err != nil {
		return err
	}
	defer bin.Close()
	bf, fd := int(bin.Fd()), int(d.Fd())
	days := x.plan.TrashDays
	if days == 0 {
		days = 30
	}
	now := time.Now().UTC()
	item := recycled{SyncRecord: SyncRecord{ID: newJournalID(), At: now.Format(time.RFC3339), Plan: x.plan.label(), Run: x.runID, Action: "trash", Path: op.name, To: x.plan.Targets[op.to-1], Expires: now.AddDate(0, 0, days).Format(time.RFC3339)}, Root: r.key, Inode: old.ino, Size: old.size, Mtime: old.mtime}
	name, hidden := path.Base(op.name), "sync-"+item.ID
	j := x.jobs
	if err = j.saveTrash(x.ctx, item); err != nil {
		return err
	}
	if !matches(fd, name, old, true) || realDir(d, "") != path.Join(r.host, path.Dir(op.name)) {
		_ = j.forget(x.ctx, item.ID)
		return syncChanged()
	}
	if err = unix.Renameat2(fd, name, bf, hidden, unix.RENAME_NOREPLACE); err != nil {
		_ = j.forget(x.ctx, item.ID)
		return err
	}
	var st unix.Stat_t
	if !matches(bf, hidden, old, false) || unix.Fstatat(bf, hidden, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
		if unix.Renameat2(bf, hidden, fd, name, unix.RENAME_NOREPLACE) == nil {
			_ = j.forget(x.ctx, item.ID)
		}
		return syncChanged()
	}
	if err = bin.Sync(); err != nil {
		return err
	}
	if err = d.Sync(); err != nil {
		return err
	}
	if err = r.dir.Sync(); err != nil {
		return err
	}
	item.Changed = st.Ctim
	return j.saveTrash(context.WithoutCancel(x.ctx), item)
}
func (j *SyncJobs) saveTrash(ctx context.Context, item recycled) error {
	db, err := j.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(item)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "INSERT OR REPLACE INTO trash(id,record,expires) VALUES(?,?,?)", item.ID, string(raw), item.Expires)
	return err
}
func (j *SyncJobs) loadTrash(ctx context.Context, id string, item *recycled) error {
	db, err := j.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return err
	}
	var raw string
	err = db.QueryRowContext(ctx, "SELECT record FROM trash WHERE id=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return syncStale()
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), item)
}
func (j *SyncJobs) forget(ctx context.Context, id string) error {
	db, err := j.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "DELETE FROM trash WHERE id=?", id)
	return err
}
func (j *SyncJobs) restore(ctx context.Context, id string) error {
	var item recycled
	if id == "" || len(id) > 100 {
		return syncStale()
	}
	if err := j.loadTrash(ctx, id, &item); err != nil {
		return err
	}
	if item.ID != id {
		return syncStale()
	}
	if item.Action == "version" {
		if item.Message != versionName(item.ID, item.Path) {
			return syncStale()
		}
		item.Path = path.Join(path.Dir(item.Path), item.Message)
		item.Message = ""
	}
	if err := j.take(ctx, item, false); err != nil {
		var se *svc.Error
		if errors.As(err, &se) {
			return err
		}
		return svc.Conflict("sync_restore", syncError(err))
	}
	j.digest = ""
	j.status = j.cfg.Last
	all := append([]syncSettings{j.cfg}, j.others...)
	changed := false
	for _, c := range all {
		for i, d := range c.Evidence {
			if d.Target == item.To && i+1 < len(c.Keys) && c.Keys[i+1] == item.Root {
				c.Evidence[i].Restored = time.Now().Unix()
				changed = true
			}
		}
	}
	if changed {
		if err := j.store(ctx, j.cfg); err != nil {
			j.Folders.Files.log().Warn("Wiederherstellungszeit", "err", err)
		}
	}
	item.Action = "restore"
	item.At = time.Now().UTC().Format(time.RFC3339)
	item.ID = newJournalID()
	return j.record(ctx, item.SyncRecord)
}
func (j *SyncJobs) take(ctx context.Context, item recycled, purge bool) error {
	if !validPath("/"+item.Path) || path.Clean(item.Path) != item.Path || strings.HasPrefix(item.Path, "/") || strings.Contains(item.ID, "/") || item.Path == "." || item.Path == ".." || strings.HasPrefix(item.Path, "../") {
		return syncStale()
	}
	var r *syncRoot
	var err error
	if backupdest.External(item.To) {
		r, err = syncDisk(item.To)
	} else {
		r, err = j.Folders.Files.localSyncRoot(ctx, item.To, true, item.Action == "version")
	}
	if err != nil {
		return err
	}
	defer r.dir.Close()
	if r.key != item.Root || r.missing {
		return syncChanged()
	}
	bin, err := r.bin(false)
	if err != nil {
		return err
	}
	defer bin.Close()
	hidden := "sync-" + item.ID
	bf := int(bin.Fd())
	var st unix.Stat_t
	if unix.Fstatat(bf, hidden, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Ino != item.Inode || st.Size != item.Size {
		return syncChanged()
	}
	if r.network && !purge && item.Hash != "" {
		if !networkHash(ctx, bin, hidden, st, item.Hash) {
			return syncChanged()
		}
	} else if st.Mtim != item.Mtime || (item.Action == "version" && item.Changed != (unix.Timespec{}) && item.Changed != st.Ctim) {
		return syncChanged()
	}
	if purge {
		expires, e := time.Parse(time.RFC3339, item.Expires)
		if e != nil || time.Now().Before(expires) || item.Changed != st.Ctim {
			return syncChanged()
		}
		if err = unix.Unlinkat(bf, hidden, 0); err != nil {
			return err
		}
	} else {
		d, err := syncDir(r.dir, ".", false)
		if err != nil {
			return err
		}
		defer func() { d.Close() }()
		for _, part := range strings.Split(path.Dir(item.Path), "/") {
			if part == "." {
				continue
			}
			if reserved(part) || part == ".." || part == ".zfs" {
				return syncChanged()
			}
			next, e := syncDir(d, part, false)
			if errors.Is(e, unix.ENOENT) {
				if e = unix.Mkdirat(int(d.Fd()), part, 0700); e != nil {
					return e
				}
				if e = d.Sync(); e != nil {
					return e
				}
				next, e = syncDir(d, part, false)
			}
			if e != nil {
				return e
			}
			d.Close()
			d = next
		}
		if realDir(d, "") != path.Join(r.host, path.Dir(item.Path)) {
			return syncChanged()
		}
		err = installNew(r.network, bf, hidden, int(d.Fd()), path.Base(item.Path))
		if errors.Is(err, unix.EEXIST) {
			return svc.Conflict("sync_exists", "Am ursprünglichen Ort liegt schon eine Datei. Sie wurde nicht überschrieben.")
		}
		if err != nil {
			return err
		}
		if err = d.Sync(); err != nil {
			return err
		}
	}
	if err = bin.Sync(); err != nil {
		return err
	}
	return j.forget(ctx, item.ID)
}

// Called by the scheduler, never by a preview. Defer missing media and
// modified files; a manually created file in the bin is never eligible.
func (j *SyncJobs) cleanup(ctx context.Context, now time.Time) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.cancel != nil || now.Before(j.cleanupAfter) {
		return nil
	}
	history, err := j.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return err
	}
	if j.cursor == "" {
		if _, err := history.ExecContext(ctx, "DELETE FROM events WHERE created < unixepoch()-90*86400"); err != nil {
			return err
		}
	}
	rows, err := history.QueryContext(ctx, "SELECT id,record FROM trash WHERE id>? AND expires<=? ORDER BY id LIMIT 64", j.cursor, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	defer rows.Close()
	var items []recycled
	for rows.Next() {
		var raw string
		if err = rows.Scan(&j.cursor, &raw); err != nil {
			return err
		}
		var it recycled
		if err = json.Unmarshal([]byte(raw), &it); err != nil {
			return err
		}
		items = append(items, it)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if len(items) < 64 {
		j.cleanupAfter = now.Add(6 * time.Hour)
		j.cursor = ""
	}
	for _, it := range items {
		if err := j.take(ctx, it, true); err != nil {
			j.Folders.Files.log().Debug("Papierkorb bleibt erhalten", "err", err)
		}
	}
	return nil
}
