package files

import (
	"crypto/rand"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/backupdest"
	"oraos/internal/svc"
)

// Open external replacement disks by the ID selected in the dialog. Write to
// a fresh sibling of the backup area so the next mirror cannot delete it.
func (x *syncRun) replacement(c syncSettings, folder string) (*syncRoot, error) {
	if folder == c.Plan.Source {
		return x.pinned(c, 0, true)
	}
	if !backupdest.External(folder) {
		return x.jobs.Folders.Files.localSyncRoot(x.ctx, folder, true, false)
	}
	list, err := backupdest.List()
	if err != nil {
		return nil, err
	}
	for _, t := range list {
		if t.ID != folder || t.Kind != "disk" {
			continue
		}
		d, err := t.OpenSyncDisk()
		if err != nil {
			return nil, err
		}
		return &syncRoot{dir: d, key: t.ID, mount: t.Name, host: t.Name, external: true}, nil
	}
	return nil, offlineErr()
}

// Walk just the selected subtree. Require the exact set of catalogued files
// with all digests matching before creating anything. Keep empty directories.
func (x *syncRun) checkedTree(q Recovery, c syncSettings, disk *syncRoot) (syncTree, int64, error) {
	release, err := x.reserve(disk)
	if err != nil {
		return nil, 0, err
	}
	defer release()
	d, err := syncDir(disk.dir, q.Prefix, false)
	if err != nil {
		return nil, 0, err
	}
	defer d.Close()
	if realDir(d, "") != path.Join(disk.host, q.Prefix) {
		return nil, 0, syncChanged()
	}
	rel := q.Prefix
	if rel == "." {
		rel = ""
	}
	info, _ := os.ReadFile("/proc/meminfo")
	x.budget = scanBudget(string(info), 2)
	tree := syncTree{}
	if err = x.walk(disk, d, rel, tree); err != nil {
		return nil, 0, err
	}
	files := 0
	for _, e := range tree {
		switch e.kind {
		case "file":
			files++
		case "blocked":
			return nil, 0, syncChanged()
		}
	}
	db, err := x.jobs.Folders.Files.Store.SyncHistory(x.ctx)
	if err != nil {
		return nil, 0, err
	}
	prefix := ""
	if rel != "" {
		prefix = rel + "/"
	}
	rows, err := db.QueryContext(x.ctx, `SELECT f.path,f.bytes,f.digest FROM inventory_files f JOIN inventories i USING(plan,target)
 WHERE f.plan=? AND f.target=? AND i.stamp=? AND substr(f.path,1,length(?))=?`, inventoryKey(c), q.Target, q.Stamp, prefix, prefix)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var total int64
	bad := svc.Conflict("sync_hash", "Ordnerinhalt und Katalog stimmen nicht überein. Das Ziel blieb unverändert.")
	for rows.Next() {
		var name, digest string
		var size int64
		if err = rows.Scan(&name, &size, &digest); err != nil {
			return nil, 0, err
		}
		e := tree[name]
		if e.kind != "file" || e.hash != digest || e.size != size {
			return nil, 0, bad
		}
		total += size
		files--
	}
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	if files != 0 {
		return nil, 0, bad
	}
	return tree, total, nil
}

func (x *syncRun) recoverFolder(q Recovery, c syncSettings, disk *syncRoot) (string, error) {
	dest, err := x.replacement(c, q.Folder)
	if err != nil {
		return "", err
	}
	defer dest.dir.Close()
	if sameDirectory(dest.dir, disk.dir) || within(dest.host, disk.host) || within(disk.host, dest.host) {
		return "", syncChanged()
	}
	x.roots = syncRoots{disk, dest}
	x.plan.Targets = []string{q.Folder}
	x.plan.Quick = false
	tree, total, err := x.checkedTree(q, c, disk)
	if err != nil {
		return "", err
	}
	return x.restoreTree(q, tree, total, nil)
}

// Index 1 is always the new destination. origins maps each chosen file
// to the pinned source that passed the catalogue check.
func (x *syncRun) restoreTree(q Recovery, tree syncTree, total int64, origins map[string]int) (result string, resultErr error) {
	dest := x.roots[1]
	var err error
	var st unix.Statfs_t
	if err = unix.Fstatfs(int(dest.dir.Fd()), &st); err != nil {
		return "", err
	}
	need := total
	if x.checkpoint != nil {
		need -= x.checkpoint.work.allocated
	}
	if st.Bsize <= 0 || st.Bavail < uint64(need/int64(st.Bsize))+1 {
		return "", svc.Conflict("sync_space", "Nicht genug freier Platz für diesen Ordner.")
	}
	if err = x.check(); err != nil {
		return "", err
	}
	base := "Recovered-" + rand.Text()[:12]
	cp := x.checkpoint
	if cp != nil {
		base = cp.Base
	}
	prefix := ""
	if q.Prefix != "." {
		prefix = q.Prefix + "/"
	}
	ops := []syncOp{{action: "mkdir", name: base, to: 1}}
	x.trees = make([]syncTree, len(x.roots))
	for i := range x.trees {
		x.trees[i] = syncTree{}
	}
	// Use the destination path as the operation key. The fileRef still
	// points to the original path under the pinned backup.
	for name, e := range tree {
		if e.kind != "file" && e.kind != "dir" {
			continue
		}
		out := path.Join(base, strings.TrimPrefix(name, prefix))
		if len(out) >= 4096 {
			return "", syncChanged()
		}
		action := "mkdir"
		if e.kind == "file" {
			action = "copy"
		}
		ops = append(ops, syncOp{action: action, name: out, from: origins[name], to: 1})
	}
	// Parent directories always sort before files, including priority files.
	rank := func(op syncOp) int {
		if op.action == "mkdir" {
			return -1
		}
		rel := strings.TrimPrefix(op.name, base+"/")
		for i, d := range q.Priority {
			if rel == d || strings.HasPrefix(rel, d+"/") {
				return i
			}
		}
		return len(q.Priority)
	}
	slices.SortFunc(ops, func(a, b syncOp) int {
		if diff := rank(a) - rank(b); diff != 0 {
			return diff
		}
		return strings.Compare(a.name, b.name)
	})

	for _, o := range ops[1:] {
		x.trees[o.from][o.name] = tree[prefix+strings.TrimPrefix(o.name, base+"/")]
	}
	j := x.jobs
	j.mu.Lock()
	j.phase = "copying"
	j.copying = time.Now()
	if j.pause == nil {
		j.status.Phase = j.phase
	}
	j.status.Total = len(ops)
	j.status.Bytes = total
	j.mu.Unlock()
	output := path.Join(q.Folder, base)
	if q.Reuse {
		output = q.Folder
	} else if backupdest.External(q.Folder) {
		output = path.Join(dest.mount, base)
	}
	if cp != nil && q.RestorePermissions {
		defer func() {
			// Populate private directories first. Finalize only directories made
			// by this session, leaves before parents, even on a controlled stop.
			for _, name := range slices.Backward(cp.createdDirs) {
				err := x.finishDirectory(cp, name)
				if err != nil && resultErr == nil {
					result, resultErr = "", err
				}
			}
		}()
	}
	for _, op := range ops {
		if err = x.check(); err != nil {
			return "", err
		}
		x.current(op.name)
		d, err := x.parent(1, op.name)
		if err != nil {
			return "", err
		}
		if op.action == "mkdir" {
			if cp != nil && (q.Resume != "" || q.Reuse) {
				err = x.resumeDir(cp, op, d)
			} else {
				err = x.mkdir(op, d)
			}
			if err == nil && cp != nil && op.name == base {
				err = cp.begin(x.ctx, x.trees[1][base].ino)
			}
		} else {
			err = x.copy(op, d)
			if err == nil && cp != nil {
				err = cp.mark(x.ctx, op.name)
			}
		}
		d.Close()
		if err != nil {
			return "", err
		}
		j.mu.Lock()
		j.status.Done++
		j.status.Recovered = output
		if op.action == "copy" {
			j.status.Copies++
		}
		j.mu.Unlock()
	}
	return output, nil
}

func (x *syncRun) finishDirectory(cp *rescueCheckpoint, name string) error {
	d, err := x.parent(1, name+"/_")
	if err != nil {
		return err
	}
	defer d.Close()
	rights := cp.work.rights[strings.TrimPrefix(name, cp.Base+"/")]
	if rights == nil || !rights.Directory {
		return syncStale()
	}
	if cp.pending[name] && !cp.marked(d, name) {
		return syncChanged()
	}
	if err = rights.apply(int(d.Fd())); err != nil {
		return err
	}
	if cp.pending[name] {
		if err = unix.Fremovexattr(int(d.Fd()), dirMarker); err != nil {
			return err
		}
	}
	return d.Sync()
}
