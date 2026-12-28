package files

import (
	"context"
	"crypto/rand"
	"slices"
	"time"

	"oraos/internal/backupdest"
	"oraos/internal/svc"
)

// Stage a new, manual copy. The old plan remains usable, including after a
// reboot or a failed transfer. A change to either plan invalidates adoption.
func (j *SyncJobs) replaceDisk(ctx context.Context, id string) error {
	old := j.cfg
	p := old.Plan
	if len(j.others) >= 15 || old.Interrupted || p.Held || len(old.Evidence) != 1 || old.Evidence[0].Media == "nas" || p.Replaces != "" || len(p.Targets) != 1 || !backupdest.External(p.Targets[0]) || p.Mode == "both" || !backupdest.External(id) || id == p.Targets[0] || len(old.Keys) != 2 {
		return syncStale()
	}
	for _, o := range j.others {
		if o.Plan.Source == "" || o.Plan.Replaces == p.Revision {
			return svc.Conflict("sync_pending", "Bitte zuerst den offenen Plan abschließen oder entfernen.")
		}
	}
	p.Targets = []string{id}
	p.Mode = "copy"
	p.Replaces = p.Revision
	p.Revision = rand.Text()
	p.Daily, p.OnConnect, p.Quick, p.Resume, p.Eject = false, false, false, false, false
	p.WarnDays, p.CheckDays, p.Remind, p.PowerSave, p.FillOnly = 0, 0, false, false, false
	p.Name = "USB · " + p.Name
	if len(p.Name) > 120 {
		p.Name = "USB"
	}
	if err := p.validate(); err != nil {
		return err
	}
	for _, o := range j.others {
		if overlapsPlan(p, o.Plan) {
			return svc.Conflict("sync_overlap", "Dieses Ziel ist bereits vergeben.")
		}
	}
	rs, err := j.Folders.Files.syncRoots(ctx, p)
	if err != nil {
		return err
	}
	defer rs.close()
	if rs[0].key != old.Keys[0] || rs[1].network || !rs[1].missing {
		return svc.Conflict("sync_replace", "Die Quelle muss unverändert sein. Bitte eine andere Platte ohne Ordner oraos-sync wählen.")
	}
	next := syncSettings{ReportKey: old.ReportKey, ID: rand.Text(), Plan: p, Keys: rs.keys(), Disks: []string{rs[1].mount}, Last: SyncStatus{Phase: "idle", Items: []SyncItem{}}}
	next.Evidence = evidenceFor(next, syncSettings{}, time.Now().Unix())
	next.Evidence[0].Media = "disk"
	others := append(slices.Clone(j.others), old)
	if err = j.Folders.put(ctx, syncKey, syncLibrary{next, others}); err != nil {
		return err
	}
	j.cfg, j.others, j.status, j.digest = next, others, next.Last, ""
	return nil
}

func (j *SyncJobs) adoptDisk(ctx context.Context, token string) error {
	c := j.cfg
	i := slices.IndexFunc(j.others, func(o syncSettings) bool { return o.Plan.Revision == token })
	if token == "" || c.Plan.Replaces != token || i < 0 || c.Plan.Held || len(c.Evidence) != 1 || c.Evidence[0].Success == 0 || c.Evidence[0].Verified < c.Evidence[0].Success || j.status.Phase != "done" || j.status.Rescue != nil || j.status.Checking || j.status.Conflicts != 0 {
		return syncStale()
	}
	old := j.others[i]
	if old.Plan.Held || old.Interrupted || len(old.Keys) != 2 || len(c.Keys) != 2 || c.Keys[0] != old.Keys[0] || len(old.Plan.Targets) != 1 || old.Plan.Mode == "both" || !slices.Equal(old.Plan.Exclude, c.Plan.Exclude) {
		return syncStale()
	}
	c.Plan = old.Plan
	c.Plan.Revision = rand.Text()
	c.Plan.Targets = j.cfg.Plan.Targets
	if err := c.Plan.validate(); err != nil {
		return err
	}
	roots, err := j.Folders.Files.syncRoots(ctx, c.Plan)
	if err != nil {
		return err
	}
	defer roots.close()
	if !slices.Equal(roots.keys(), c.Keys) || roots[1].missing || roots[1].network {
		return syncChanged()
	}
	c.Connection, err = syncConnection(c.Plan)
	if err != nil {
		return err
	}
	if c.Connection == "" {
		return offlineErr()
	}
	c.Day = old.Day
	if c.Plan.Daily {
		now := time.Now()
		if j.Folders.Location != nil {
			now = now.In(j.Folders.Location(ctx))
		}
		if start, allowed := startWindow(now, c.Plan.Time, c.Plan.Until); allowed {
			c.Day = start.Format("2006-01-02")
		}
	}
	others := slices.Delete(slices.Clone(j.others), i, i+1)
	if err = j.Folders.put(ctx, syncKey, syncLibrary{c, others}); err != nil {
		return err
	}
	if old.Plan.Catalog {
		j.clearInventory(ctx, old)
	}
	j.cfg, j.others, j.digest = c, others, ""
	return nil
}
