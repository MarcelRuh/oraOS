package files

import (
	"context"
	"io/fs"
	"path"
	"strings"
	"time"

	"oraos/internal/backupdest"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

// Read in batches so no database cursor stays open while a repair records
// the previous version. The sync job lock excludes catalogue changes.
type inventoryFile struct {
	name, digest string
	size         int64
}

func (x *syncRun) catalogFiles(c syncSettings, target string, visit func(inventoryFile) error) error {
	db, err := x.jobs.Folders.Files.Store.SyncHistory(x.ctx)
	if err != nil {
		return err
	}
	var remaining int64
	key := inventoryKey(c)
	if db.QueryRowContext(x.ctx, "SELECT files FROM inventories WHERE plan=? AND target=?", key, target).Scan(&remaining) != nil {
		return syncStale()
	}
	last := ""
	for {
		rows, e := db.QueryContext(x.ctx, "SELECT path,digest,bytes FROM inventory_files WHERE plan=? AND target=? AND path>? ORDER BY path LIMIT 128", key, target, last)
		if e != nil {
			return e
		}
		batch := make([]inventoryFile, 0, 128)
		for rows.Next() {
			var f inventoryFile
			if err = rows.Scan(&f.name, &f.digest, &f.size); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, f)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
		for _, f := range batch {
			if err = x.check(); err != nil {
				return err
			}
			if remaining <= 0 || !fs.ValidPath(f.name) || f.name == "." || len(f.name) >= 4096 || len(f.digest) != 64 || f.size < 0 {
				return syncStale()
			}
			for _, p := range strings.Split(f.name, "/") {
				if reserved(p) || temporaryEntry(p) || p == ".zfs" {
					return syncStale()
				}
			}
			last = f.name
			if err = visit(f); err != nil {
				return err
			}
			remaining--
		}
		if len(batch) < 128 {
			break
		}
	}
	if remaining != 0 {
		return syncStale()
	}
	return nil
}

// Repair only the explicitly confirmed target. The donor and the written
// copy must both match the saved digest. Never trust a majority vote.
func (x *syncRun) heal(q Recovery, c syncSettings, all []syncSettings) error {
	i := 0
	for n, t := range c.Plan.Targets {
		if t == q.Target {
			i = n + 1
		}
	}
	if i == 0 {
		return syncStale()
	}
	disk, err := x.pinned(c, i, true)
	if err != nil {
		return err
	}
	defer disk.dir.Close()
	j := x.jobs
	db, err := j.Folders.Files.Store.SyncHistory(x.ctx)
	if err != nil {
		return err
	}
	var count int
	if db.QueryRowContext(x.ctx, "SELECT files FROM inventories WHERE plan=? AND target=? AND stamp=?", inventoryKey(c), q.Target, q.Stamp).Scan(&count) != nil {
		return syncStale()
	}
	j.mu.Lock()
	j.status.Total = count
	j.mu.Unlock()
	return x.catalogFiles(c, q.Target, func(f inventoryFile) error {
		x.current(f.name)
		e, err := x.readOne(disk, f.name, true)
		if err != nil {
			return err
		}
		repaired := e.hash != f.digest || e.size != f.size
		if repaired {
			q.Mode, q.Path, q.Digest = "repair", f.name, f.digest
			from, src, err := x.donor(q, c, all, f.size)
			if err != nil {
				return err
			}
			defer from.dir.Close()
			d, err := syncDir(disk.dir, path.Dir(f.name), false)
			if err != nil {
				return err
			}
			defer d.Close()
			x.roots = syncRoots{from, disk}
			x.plan.Targets = []string{q.Target}
			x.trees = []syncTree{{f.name: src}, {f.name: e}}
			if err = x.copy(syncOp{action: "copy", name: f.name, to: 1}, d); err != nil {
				return err
			}
		}
		j.mu.Lock()
		j.status.Done++
		if repaired {
			j.status.Copies++
		}
		j.mu.Unlock()
		return nil
	})
}

func (j *SyncJobs) emergency(a plans.Actor, q Recovery) error {
	if !q.Confirm || q.Revision == "" || q.Revision != j.cfg.Plan.Revision || q.Path != "." || q.Prefix != "." || q.Stamp != 0 || q.Digest != "" || q.Target != "" || len(q.Disks) < 1 || len(q.Disks) > 8 || (!backupdest.External(q.Folder) && (!validPath(q.Folder) || q.Folder != path.Clean(q.Folder))) {
		return syncStale()
	}
	seen := map[string]bool{}
	for _, id := range q.Disks {
		if !backupdest.External(id) || seen[id] || id == q.Folder {
			return syncStale()
		}
		seen[id] = true
	}
	job, cancel := context.WithCancel(j.Folders.Context)
	j.cancel = cancel
	j.digest = ""
	j.phase = "scanning"
	j.status = SyncStatus{Phase: j.phase, Started: time.Now().Format(time.RFC3339), Items: []SyncItem{}}
	go func() {
		defer cancel()
		x := syncRun{ctx: job, jobs: j, runID: newJournalID(), plan: SyncPlan{Mode: "copy", Targets: q.Disks}}
		output, err := x.combine(q, syncSettings{})
		if err == nil {
			j.mu.Lock()
			j.status.Recovered = output
			j.status.Message = "Rettung abgeschlossen. Übertragung geprüft. Ohne alten Katalog bleibt der ursprüngliche Zustand unbekannt."
			j.mu.Unlock()
		}
		j.finish(context.WithoutCancel(job), a, q.Mode, "", err, x.runID, nil)
	}()
	return nil
}

// Build a single read-only view before creating the destination directory.
// With no trusted database, conflicting paths require individual recovery.
func (x *syncRun) combine(q Recovery, c syncSettings) (string, error) {
	dest, err := x.replacement(c, q.Folder)
	if err != nil {
		return "", err
	}
	defer dest.dir.Close()
	x.plan.Quick = false
	emergency := q.Mode == "emergency"
	var trees []syncTree
	for i, t := range x.plan.Targets {
		var r *syncRoot
		if emergency {
			r, err = syncDisk(t)
		} else {
			r, err = x.pinned(c, i+1, false)
		}
		if err != nil {
			return "", err
		}
		defer r.dir.Close()
		if r.missing || emergency && r.network || sameDirectory(r.dir, dest.dir) || within(dest.host, r.host) || within(r.host, dest.host) {
			return "", syncChanged()
		}
		if i == 0 {
			x.roots = syncRoots{r, dest}
			trees = make([]syncTree, 2)
		} else {
			x.roots = append(x.roots, r)
			trees = append(trees, nil)
		}
		idx := len(x.roots) - 1
		if i == 0 {
			idx = 0
		}
		trees[idx], err = x.scan(idx)
		if err != nil {
			return "", err
		}
	}
	chosen := syncTree{}
	origins := map[string]int{}
	var total int64
	if emergency {
		for idx, t := range trees {
			for name, e := range t {
				if e.kind != "file" && e.kind != "dir" {
					return "", syncChanged()
				}
				if prior, ok := chosen[name]; ok {
					if prior.kind != e.kind || prior.hash != e.hash {
						return "", svc.Conflict("rescue_conflict", "Verschiedene Inhalte am selben Pfad. Platten einzeln in getrennte Ordner retten.")
					}
					continue
				}
				chosen[name], origins[name] = e, idx
				if e.kind == "file" {
					total += e.size
				}
			}
		}
	} else {
		err = x.catalogFiles(c, "", func(f inventoryFile) error {
			for idx, t := range trees {
				e := t[f.name]
				if e.kind != "file" || e.hash != f.digest || e.size != f.size {
					continue
				}
				chosen[f.name], origins[f.name] = e, idx
				for p := path.Dir(f.name); p != "."; p = path.Dir(p) {
					if t[p].kind != "dir" {
						return syncChanged()
					}
					chosen[p] = t[p]
				}
				total += e.size
				return nil
			}
			x.current(f.name)
			return svc.Conflict("sync_incomplete", "Keine passende Kopie für mindestens eine Datei aus dem Quellkatalog. Ziel unverändert. Platten prüfen oder einzeln retten.")
		})
		if err != nil {
			return "", err
		}
	}
	if len(chosen) == 0 {
		return "", svc.Conflict("rescue_empty", "Keine wiederherstellbaren Einträge gefunden.")
	}
	x.plan.Targets = []string{q.Folder}
	return x.restoreTree(q, chosen, total, origins)
}
