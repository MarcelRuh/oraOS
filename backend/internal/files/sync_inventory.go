package files

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"oraos/internal/backupdest"
	"oraos/internal/svc"
)

// The local inventory is bound to the identity of both ends, not their labels.
// It is never used as a shortcut when deciding which content to read or write.
func inventoryKey(c syncSettings) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q %q %q %t", c.ID, c.Keys, c.Plan.Exclude, c.Plan.Spread))))
}

func removeInventory(ctx context.Context, tx *sql.Tx, key string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM inventory_media WHERE plan=?", key); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM inventory_files WHERE plan=?", key); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM inventories WHERE plan=?", key)
	return err
}
func (j *SyncJobs) clearInventory(ctx context.Context, c syncSettings) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	err := func() error {
		db, err := j.Folders.Files.Store.SyncHistory(ctx)
		if err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = removeInventory(ctx, tx, inventoryKey(c)); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM sync_snapshots WHERE plan=?", inventoryKey(c)); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		j.Folders.Files.log().Warn("Alter Dateikatalog konnte nicht gelöscht werden", "err", err)
	}
}

func (x *syncRun) completeInventory(c syncSettings, b syncBatch) error {
	if err := x.check(); err != nil {
		return err
	}
	if err := x.revalidate(c.Plan); err != nil {
		return err
	}
	// apply has already verified the content of each new copy by reading it back.
	for _, op := range b.ops {
		switch op.action {
		case "copy":
			x.trees[op.to][op.name] = x.trees[op.from][op.name]
		case "delete":
			delete(x.trees[op.to], op.name)
		}
	}
	if c.Plan.Eject || c.Plan.Replaces != "" {
		// Verify a fresh independent scan of the final USB tree before unmounting.
		x.current("")
		actual, err := x.scan(1)
		if err != nil {
			return err
		}
		if !sameContents(x.trees[1], actual) {
			return syncChanged()
		}
		if err = x.revalidate(c.Plan); err != nil {
			return err
		}
	}
	if !c.Plan.Catalog {
		return nil
	}
	return x.indexTrees(c, false)
}

// A preview may refresh the source snapshot, never the trusted backup hashes.
func (x *syncRun) indexTrees(c syncSettings, sourceOnly bool) error {
	var snapshot *manifest
	if !sourceOnly {
		var err error
		snapshot, err = x.prove(c)
		if err != nil {
			return err
		}
	}
	media := x.media()
	if err := x.flush(x.ctx); err != nil {
		return err
	}
	db, err := x.jobs.Folders.Files.Store.SyncHistory(x.ctx)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(x.ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	key := inventoryKey(c)
	if x.fullKey != "" {
		key = x.fullKey
		for _, to := range append([]string{""}, c.Plan.Targets...) {
			for _, table := range []string{"inventory_media", "inventory_files", "inventories"} {
				if _, err = tx.ExecContext(x.ctx, "DELETE FROM "+table+" WHERE plan=? AND target=?", key, to); err != nil {
					return err
				}
			}
		}
	} else if sourceOnly {
		for _, q := range []string{"DELETE FROM inventory_media WHERE plan=? AND target=''", "DELETE FROM inventory_files WHERE plan=? AND target=''", "DELETE FROM inventories WHERE plan=? AND target=''"} {
			if _, err = tx.ExecContext(x.ctx, q, key); err != nil {
				return err
			}
		}
	} else if err = removeInventory(x.ctx, tx, key); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(x.ctx, "INSERT INTO inventory_files(plan,target,path,folded,bytes,digest) VALUES(?,?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	stamp := time.Now().Unix()
	if snapshot != nil {
		stamp = snapshot.stamp
		if err = snapshot.save(x.ctx, tx, key); err != nil {
			return err
		}
	}
	for i, to := range append([]string{""}, c.Plan.Targets...) {
		if i > 0 && sourceOnly {
			break
		}
		if _, err = tx.ExecContext(x.ctx, "INSERT INTO inventory_media(plan,target,devices) VALUES(?,?,?)", key, to, media[i]); err != nil {
			return err
		}
		var count, total int64
		for path, e := range x.trees[i] {
			if e.kind != "file" {
				continue
			}
			if _, err = stmt.ExecContext(x.ctx, key, to, path, strings.ToLower(path), e.size, e.hash); err != nil {
				return err
			}
			count++
			total += e.size
		}
		if _, err = tx.ExecContext(x.ctx, "INSERT INTO inventories(plan,target,stamp,files,bytes) VALUES(?,?,?,?,?)", key, to, stamp, count, total); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func sameContents(want, actual syncTree) bool {
	for path, e := range want {
		a := actual[path]
		if e.kind != a.kind || e.kind == "file" && (a.hash != e.hash || a.size != e.size) {
			return false
		}
	}
	return len(want) == len(actual)
}

func (x *syncRun) verifyInventory(c syncSettings) error {
	x.preview = true
	x.plan.Quick = false
	for i, to := range c.Plan.Targets {
		if err := x.check(); err != nil {
			return err
		}
		var r *syncRoot
		var err error
		if backupdest.External(to) {
			r, err = syncDisk(to)
		} else {
			r, err = x.jobs.Folders.Files.localSyncRoot(x.ctx, to, false, c.Plan.Mode == "both")
		}
		if err != nil {
			return err
		}
		x.roots = syncRoots{r}
		if i+1 >= len(c.Keys) || r.key != c.Keys[i+1] || r.missing {
			r.dir.Close()
			return syncChanged()
		}
		t, err := x.scan(0)
		if err == nil {
			err = x.compareInventory(inventoryKey(c), to, t)
		}
		r.dir.Close()
		if err != nil {
			return err
		}
	}
	return x.check()
}

func (x *syncRun) compareInventory(key, to string, t syncTree) error {
	db, err := x.jobs.Folders.Files.Store.SyncHistory(x.ctx)
	if err != nil {
		return err
	}
	var count int
	var stamp int64
	err = db.QueryRowContext(x.ctx, "SELECT files,stamp FROM inventories WHERE plan=? AND target=?", key, to).Scan(&count, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return svc.Conflict("sync_inventory", "Zuerst einen vollständigen Abgleich mit Dateikatalog ausführen.")
	}
	if err != nil {
		return err
	}
	rows, err := db.QueryContext(x.ctx, "SELECT path,bytes,digest FROM inventory_files WHERE plan=? AND target=?", key, to)
	if err != nil {
		return err
	}
	defer rows.Close()
	sample := drillSample{all: x.plan.FullDrill}
	for rows.Next() {
		if err = x.check(); err != nil {
			return err
		}
		var name, digest string
		var size int64
		if err = rows.Scan(&name, &size, &digest); err != nil {
			return err
		}
		e := t[name]
		if e.kind != "file" || e.hash != digest || e.size != size {
			x.current(name)
			return svc.Conflict("sync_mismatch", "Eine erfasste Datei fehlt oder hat einen anderen Inhalt. Das Ziel blieb unverändert.")
		}
		if x.plan.Drill {
			sample.consider(name)
		}
		count--
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if count != 0 {
		return syncChanged()
	}
	if x.plan.FullDrill && x.plan.Permissions {
		m := &manifest{stamp: stamp}
		err = db.QueryRowContext(x.ctx, "SELECT digest,manifest FROM sync_snapshots WHERE plan=? AND stamp=?", key, stamp).Scan(&m.digest, &m.data)
		if errors.Is(err, sql.ErrNoRows) {
			return permissionsMissing()
		}
		if err != nil {
			return err
		}
		if err = x.trialPermissions(m); err != nil {
			return err
		}
	}
	if x.plan.Drill {
		proof, err := x.runSample(x.roots[0], t, sample)
		if err != nil {
			return err
		}
		x.jobs.mu.Lock()
		if x.jobs.status.proofs == nil {
			x.jobs.status.proofs = map[string]syncProof{}
		}
		x.jobs.status.proofs[to] = proof
		x.jobs.mu.Unlock()
	}
	return nil
}

type InventoryRoute struct {
	Remind   bool   `json:"remind,omitempty"`
	Revision string `json:"revision"`
	Destination
	Mode    string `json:"mode"`
	Failed  bool   `json:"failed,omitempty"`
	Held    bool   `json:"held,omitempty"`
	Plan    string `json:"plan"`
	Kind    string `json:"kind"`
	Online  bool   `json:"online"`
	Catalog bool   `json:"catalog"`
	Stamp   int64  `json:"stamp"`
	Files   int64  `json:"files"`
	Bytes   int64  `json:"bytes"`
}
type InventoryMatch struct {
	Revision string `json:"revision"`
	Stamp    int64  `json:"stamp"`
	Digest   string `json:"digest"`
	Target   string `json:"target"`
	Path     string `json:"path"`
	Bytes    int64  `json:"bytes"`
}
type RescueDisk struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Inventory struct {
	Sessions       []RescueSession  `json:"sessions,omitempty"`
	ActiveRevision string           `json:"activeRevision"`
	Rescue         []RescueDisk     `json:"rescue,omitempty"`
	Routes         []InventoryRoute `json:"routes"`
	Matches        []InventoryMatch `json:"matches"`
	Limited        bool             `json:"limited"`
}

func (j *SyncJobs) Inventory(ctx context.Context, q string) (Inventory, error) {
	out := Inventory{Routes: []InventoryRoute{}, Matches: []InventoryMatch{}}
	if len(q) > 512 {
		return out, svc.Bad("search", "Suchbegriff ist zu lang.")
	}
	q = strings.ToLower(strings.TrimSpace(q))
	j.mu.Lock()
	if err := j.load(ctx); err != nil {
		j.mu.Unlock()
		return out, err
	}
	out.ActiveRevision = j.cfg.Plan.Revision
	configs := append([]syncSettings{j.cfg}, j.others...)
	for i := range configs {
		configs[i].Evidence = slices.Clone(configs[i].Evidence)
	}
	j.mu.Unlock()
	targets, err := backupdest.List()
	if err != nil {
		return out, err
	}
	if q == "" {
		if out.Sessions, err = j.sessions(ctx); err != nil {
			return out, err
		}
	}
	// A reinstalled system has no plan or local catalogue. Probe only
	// already mounted disks, never import configuration from the drive.
	if q == "" {
		for _, t := range targets {
			if t.Kind != "disk" {
				continue
			}
			d, e := t.OpenSyncDisk()
			if e != nil {
				continue
			}
			sub, e := syncDir(d, diskFolder, false)
			d.Close()
			if e == nil {
				sub.Close()
				out.Rescue = append(out.Rescue, RescueDisk{t.ID, t.Name})
			}
		}
	}
	db, err := j.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return out, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	for _, c := range configs {
		for i, d := range c.Evidence {
			r := InventoryRoute{Remind: c.Plan.Remind, Revision: c.Plan.Revision, Destination: d, Mode: c.Plan.Mode, Failed: c.Last.Phase == "error", Held: c.Plan.Held, Plan: c.Plan.label(), Kind: "folder", Catalog: c.Plan.Catalog}
			if backupdest.External(d.Target) {
				r.Kind = d.Media
				if r.Kind == "" {
					r.Kind = "external"
				}
				for _, t := range targets {
					if t.ID == d.Target {
						r.Online = true
						r.Kind = t.Kind
						r.Name = t.Name
						break
					}
				}
			} else if root, e := j.Folders.Files.localSyncRoot(ctx, d.Target, false, c.Plan.Mode == "both"); e == nil {
				r.Online = len(c.Keys) > i+1 && root.key == c.Keys[i+1]
				root.dir.Close()
			}
			if r.Catalog && !c.Plan.Held {
				key := inventoryKey(c)
				err = tx.QueryRowContext(ctx, "SELECT stamp,files,bytes FROM inventories WHERE plan=? AND target=?", key, d.Target).Scan(&r.Stamp, &r.Files, &r.Bytes)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return out, err
				}
				if q != "" && r.Stamp > 0 && !out.Limited {
					rows, e := tx.QueryContext(ctx, "SELECT path,bytes,digest FROM inventory_files WHERE plan=? AND target=? AND instr(folded,?)>0 ORDER BY path LIMIT ?", key, d.Target, q, 101-len(out.Matches))
					if e != nil {
						return out, e
					}
					for rows.Next() {
						if len(out.Matches) == 100 {
							out.Limited = true
							break
						}
						m := InventoryMatch{Target: d.Target, Revision: c.Plan.Revision, Stamp: r.Stamp}
						if e = rows.Scan(&m.Path, &m.Bytes, &m.Digest); e != nil {
							rows.Close()
							return out, e
						}
						out.Matches = append(out.Matches, m)
					}
					rows.Close()
					if e = rows.Err(); e != nil {
						return out, e
					}
				}
			}
			out.Routes = append(out.Routes, r)
		}
	}
	return out, nil
}
