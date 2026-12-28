package api

import (
	"context"
	"path"
	"slices"
	"strconv"
	"strings"

	"oraos/internal/backup"
	"oraos/internal/backupdest"
	"oraos/internal/files"
	"oraos/internal/storage"
)

type coverageItem struct {
	Verified int64  `json:"verified,omitempty"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	State    string `json:"state"`
	Last     int64  `json:"last"`
}

// A schedule alone is not evidence that an entry was actually included.
// The grace window covers one daily interval plus two hours for DST/job duration.
func (r *systemReport) record(h *reportHistory, kind, name, key string, enabled bool, last int64, failed bool) {
	item := coverageItem{Kind: kind, Name: name, State: "missing"}
	if enabled {
		k := kind + ":" + key
		since := h.Since[k]
		if since <= 0 || since > r.At {
			since = r.At
			h.Since[k] = since
		}
		item.Last = last
		switch {
		case failed:
			item.State = "failed"
		case last > r.At:
			item.State = "unknown"
		case last == 0 && r.At-since < 26*3600:
			item.State = "pending"
		case last <= 0 || r.At-last >= 26*3600:
			item.State = "late"
		default:
			item.State = "done"
		}
	}
	r.Coverage = append(r.Coverage, item)
}
func (r *systemReport) folders(h *reportHistory, paths []string, plan files.FolderPlan, st files.FolderStatus) {
	if st.BackupRevision != plan.Revision {
		st = files.FolderStatus{}
	}
	paths = append(paths, plan.Paths...)
	slices.Sort(paths)
	for _, p := range slices.Compact(paths) {
		full, partial := false, false
		if plan.Enabled {
			for _, src := range plan.Paths {
				src = path.Clean(src)
				if p == src {
					full = true
				}
				if strings.HasPrefix(src, p+"/") {
					partial = true
				}
			}
		}
		r.record(h, "folder", p, plan.Revision, full, st.BackupAt, st.BackupFailed)
		if full && st.Checked && !st.BackupFailed {
			r.Coverage[len(r.Coverage)-1].Verified = st.BackupAt
		}
		if !full && partial {
			r.Coverage[len(r.Coverage)-1].State = "partial"
		}
	}
}
func (s *Server) coverage(ctx context.Context, r *systemReport, h *reportHistory) {
	r.absent = map[string]bool{"vm": s.VMBackups == nil || s.VMs == nil, "lxc": s.LXC == nil, "sync": s.FileSync == nil}
	// Keep only current schedule timers. A previous revision cannot turn a new
	// selection green. Never walk file trees to build a report.
	for k, at := range h.Since {
		if at > r.At {
			delete(h.Since, k)
		}
	}
	active := map[string]bool{}
	if s.FileSync != nil {
		var err error
		r.Destinations, err = s.FileSync.Destinations(ctx)
		if err != nil {
			r.missing("sync")
		} else if v, e := s.FileSync.View(ctx); e != nil {
			r.missing("sync")
		} else {
			r.syncs, r.plans = len(r.Destinations), slices.Concat(v.Plans, []files.SyncPlan{v.Plan})
		}
	}
	type archive struct{ kind, folder, file string }
	checks := map[archive]int64{}
	type group struct{ kind, folder string }
	groups := map[group]int{}
	tracked := map[string]bool{}
	dest := func(kind, folder string) *files.Destination {
		key := group{kind, folder}
		i, ok := groups[key]
		if !ok {
			i = len(r.Destinations)
			groups[key] = i
			r.Destinations = append(r.Destinations, files.Destination{Name: folder, Target: folder, Source: kind})
		}
		return &r.Destinations[i]
	}
	if s.BackupChecks != nil {
		v, e := s.BackupChecks.Get(ctx)
		if e != nil {
			r.missing("checks")
		} else {
			for _, c := range v.Checks {
				d := dest(c.Kind, c.Folder)
				d.Restored = max(d.Restored, c.RestoredAt)
				if c.OK && c.CheckedAt <= r.At {
					d.Verified = max(d.Verified, c.CheckedAt)
					checks[archive{c.Kind, c.Folder, c.File}] = c.CheckedAt
				}
			}
		}
	}
	if s.AppBackups != nil {
		plan, err := s.AppBackups.Get(ctx)
		list, e := s.Store.ListApps(ctx)
		if err != nil || e != nil {
			r.missing("apps")
		} else {
			if plan.Enabled && backupdest.External(plan.Folder) {
				tracked[plan.Folder] = true
				dest("app", plan.Folder)
			}
			items := map[string]backup.Item{}
			var at int64
			var unavailable bool
			if plan.Last != nil && plan.Revision == plan.Last.PlanRevision {
				at = plan.Last.LastRun
				unavailable = plan.Last.Error != ""
				for _, i := range plan.Last.Items {
					items[i.App] = i
				}
			}
			for _, a := range list {
				enabled := plan.Enabled && (len(plan.Apps) == 0 || slices.Contains(plan.Apps, a.ID))
				item, seen := items[a.ID]
				var last int64
				failed := false
				if at >= a.CreatedAt && (seen || unavailable) {
					last = at
					failed = !seen || !item.OK
				}
				key := plan.Revision + ":" + a.ID + ":" + strconv.FormatInt(a.CreatedAt, 10)
				active["app:"+key] = enabled
				r.record(h, "app", a.Name, key, enabled, last, failed)
				if last > 0 && !failed && item.File != "" && plan.Folder != "" {
					d := dest("app", plan.Folder)
					d.Copied = max(d.Copied, last)
					if t := checks[archive{"app", plan.Folder, item.File}]; enabled && t >= last {
						r.Coverage[len(r.Coverage)-1].Verified = t
					}
				}
			}
		}
	} else {
		r.missing("apps")
	}
	if s.VMBackups != nil && s.VMs != nil {
		plan, err := s.VMBackups.Get(ctx)
		list, e := s.VMs.List(ctx)
		if err != nil || e != nil || !list.Available {
			r.missing("vms")
			r.absent["vm"] = err == nil && e == nil && !plan.Enabled
		} else {
			if plan.Enabled && backupdest.External(plan.Folder) {
				tracked[plan.Folder] = true
				dest("vm", plan.Folder)
			}
			for _, v := range list.Items {
				enabled := plan.Enabled && (len(plan.VMs) == 0 || slices.Contains(plan.VMs, v.ID))
				var last int64
				ok := slices.Contains(plan.Saved, v.ID)
				same := plan.PlanRevision == plan.Revision
				if same && (ok || plan.LastError != "") {
					last = plan.LastRun
				}
				key := plan.Revision + ":" + v.ID
				active["vm:"+key] = enabled
				r.record(h, "vm", v.Name, key, enabled, last, same && !ok && plan.LastError != "")
				if file := plan.Archived[v.ID]; last > 0 && ok && file != "" && plan.Folder != "" {
					d := dest("vm", plan.Folder)
					d.Copied = max(d.Copied, last)
					if t := checks[archive{"vm", plan.Folder, file}]; enabled && t >= last {
						r.Coverage[len(r.Coverage)-1].Verified = t
					}
				}
			}
		}
	}
	if s.LXC != nil {
		list, err := s.LXC.List(ctx)
		if err != nil || !list.Available {
			r.missing("lxc")
			r.absent["lxc"] = err == nil
		} else {
			last := map[string]int64{}
			for _, b := range list.Backups {
				last[b.Name] = max(last[b.Name], b.Created.Unix())
			}
			for _, v := range list.Containers {
				if v.Daily {
					active["lxc:"+v.Name] = true
				}
				r.record(h, "lxc", v.Name, v.Name, v.Daily, last[v.Name], false)
			}
		}
	}
	var paths []string
	var sets []storage.Dataset
	measured := map[string]bool{}
	if s.Files != nil {
		roots, ds, err := s.Files.RootInventory(ctx)
		if err != nil {
			r.missing("datasets")
		}
		sets = ds
		for _, v := range roots {
			paths = append(paths, v.Path)
			if v.TotalBytes > 0 && v.AvailableBytes <= v.TotalBytes {
				r.Space = append(r.Space, h.space(v.Path, v.TotalBytes, v.AvailableBytes, r.At))
				measured[v.Path] = true
			}
		}
		if len(roots) == 0 {
			r.missing("roots")
		}
	}
	for _, v := range sets {
		if v.Kind == "app" {
			continue
		}
		if path.IsAbs(v.Mountpoint) && v.Mountpoint != "/" {
			mp := path.Clean(v.Mountpoint)
			paths = append(paths, mp)
			// Pools mounted under /DATA don't appear as individual file roots.
			total := v.UsedBytes + v.AvailableBytes
			if !measured[mp] && v.Name == v.Pool && total > 0 && total >= v.AvailableBytes {
				r.Space = append(r.Space, h.space(mp, total, v.AvailableBytes, r.At))
				measured[mp] = true
			}
		} else if v.Offline != "" {
			r.missing("datasets")
		}
	}
	if s.Folders != nil {
		plan, st, err := s.Folders.View(ctx)
		if err != nil {
			r.missing("folders")
		} else {
			if plan.Enabled && backupdest.External(plan.Folder) {
				tracked[plan.Folder] = true
				dest("folder", plan.Folder)
			}
			active["folder:"+plan.Revision] = true
			r.folders(h, paths, plan, st)
			if plan.Folder != "" && st.BackupAt > 0 && st.BackupRevision == plan.Revision && !st.BackupFailed {
				d := dest("folder", plan.Folder)
				d.Copied = st.BackupAt
				if st.Checked {
					d.Verified, d.Restored = st.BackupAt, st.BackupAt
				}
			}
		}
	} else {
		r.missing("folders")
	}
	if s.Store != nil {
		if receipts, e := s.Store.BackupReceipts(ctx); e == nil {
			for _, entry := range receipts {
				d := dest(entry.Kind, entry.Folder)
				if entry.Restored <= r.At {
					d.Restored = max(d.Restored, entry.Restored)
				}
				if entry.Copied <= r.At {
					d.Copied = max(d.Copied, entry.Copied)
				}
			}
		} else {
			r.missing("receipts")
		}
	}
	online, e := s.reports.probe.targets()
	if e == nil {
		r.trackExternal(h, tracked, online)
	} else if len(tracked) > 0 {
		r.missing("targets")
	}
	s.backupSpace(ctx, r, h, tracked, online)
	for k := range h.Since {
		if !active[k] {
			delete(h.Since, k)
		}
	}
}

type diskSeen struct {
	Name          string
	Seen, Offline int64
	Warned        bool
}

// Use the pinned target identity, not just its mount path. Backup schedules
// may share a disk. Send at most one alert per absence across these schedules.
func (r *systemReport) trackExternal(h *reportHistory, tracked map[string]bool, targets []backupdest.Target) {
	online := map[string]string{}
	for _, d := range targets {
		online[d.ID] = d.Name
	}
	next := map[string]diskSeen{}
	for id := range tracked {
		d := h.External[id]
		if name, ok := online[id]; ok {
			d = diskSeen{Name: name, Seen: r.At}
		} else if d.Offline <= 0 || d.Offline > r.At {
			d.Offline = r.At
			d.Warned = false
		}
		next[id] = d
	}
	h.External = next
	for i := range r.Destinations {
		d := &r.Destinations[i]
		if !backupdest.External(d.Target) || d.Name != d.Target {
			continue
		}
		v := next[d.Target]
		if v.Name != "" {
			d.Name = v.Name
		} else if name := online[d.Target]; name != "" {
			d.Name = name
		}
		d.Seen = v.Seen
		d.Missing = v.Offline > 0
	}
}
