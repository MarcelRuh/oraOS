package files

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"maps"
	"math"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/backupdest"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

type RescuePreview struct {
	PermissionDifferences int      `json:"permissionDifferences,omitempty"`
	IdentityIssue         string   `json:"identityIssue,omitempty"`
	PartialBytes          int64    `json:"partialBytes,omitempty"`
	PermissionDirs        int      `json:"permissionDirs,omitempty"`
	PermissionFiles       int      `json:"permissionFiles,omitempty"`
	Already               int      `json:"already,omitempty"`
	Damaged               int      `json:"damaged,omitempty"`
	Token                 string   `json:"token"`
	Files                 int      `json:"files"`
	Bytes                 int64    `json:"bytes"`
	Free                  int64    `json:"free"`
	Seconds               int64    `json:"seconds"`
	Missing               int      `json:"missing"`
	Conflicts             int      `json:"conflicts"`
	Offline               []string `json:"offline"`
	Stamp                 int64    `json:"stamp"`
	Verified              bool     `json:"verified"`
	SpaceOK               bool     `json:"spaceOK"`
	PortableHash          string   `json:"portableHash,omitempty"`
	rows                  []RescueRow
	binding               string
	request               string
}
type RescueVariant struct {
	Source string `json:"source"`
	Bytes  int64  `json:"bytes"`
	Digest string `json:"digest"`
	Mtime  int64  `json:"mtime"`
}
type RescueRow struct {
	DamagedCopy bool            `json:"damagedCopy,omitempty"`
	Path        string          `json:"path"`
	Kind        string          `json:"kind"`
	Variants    []RescueVariant `json:"variants,omitempty"`
}
type RescuePage struct {
	Rows []RescueRow `json:"rows"`
	More bool        `json:"more"`
}

func (j *SyncJobs) RescuePage(token string, offset int) (RescuePage, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	p := j.status.Rescue
	if p == nil || token == "" || p.Token != token || offset < 0 || offset > len(p.rows) {
		return RescuePage{}, syncStale()
	}
	end := min(len(p.rows), offset+100)
	return RescuePage{p.rows[offset:end], end < len(p.rows)}, nil
}

func (q Recovery) requestKey() string {
	q.Token, q.Mode, q.Confirm = "", "", false
	b, _ := json.Marshal(q)
	return string(b)
}

// Called under the same lock as normal syncs. Never change which plan is
// active or store a preview as evidence of a successful backup.
func (j *SyncJobs) guided(a plans.Actor, q Recovery) error {
	if q.Reuse && (len(q.Disks) == 0 || q.PortableHash == "" || backupdest.External(q.Folder) || !validRescueBase(path.Base(q.Folder))) || q.RestorePermissions && len(q.Disks) > 0 && q.PortableHash == "" {
		return syncStale()
	}
	if len(q.Priority) > 16 || len(q.Resume) > 64 {
		return syncStale()
	}
	for i, d := range q.Priority {
		if !fs.ValidPath(d) || d == "." || len(d) > 512 || strings.ContainsRune(d, 0) || slices.Contains(q.Priority[:i], d) {
			return syncStale()
		}
	}
	write := q.Mode == "salvage"
	if q.Confirm != write || q.Revision == "" || q.Path != "." || q.Prefix != "." || q.Stamp != 0 || q.Target != "" || q.Digest != "" || q.At < 0 || q.At > time.Now().Unix() || q.Strategy != "both" && q.Strategy != "first" || !backupdest.External(q.Folder) && (!validPath(q.Folder) || path.Clean(q.Folder) != q.Folder) {
		return syncStale()
	}
	var prev *RescuePreview
	if write {
		prev = j.status.Rescue
		if j.status.Phase != "done" || prev == nil || prev.Token == "" || prev.IdentityIssue != "" || prev.Token != q.Token || prev.request != q.requestKey() || prev.Files == 0 && prev.Already == 0 && prev.PermissionDirs == 0 || !prev.SpaceOK {
			return syncStale()
		}
	} else if q.Token != "" {
		return syncStale()
	}
	var c syncSettings
	if len(q.Disks) > 0 {
		if len(q.Disks) > 8 || q.At != 0 || q.Revision != j.cfg.Plan.Revision {
			return syncStale()
		}
		if b, e := hex.DecodeString(q.PortableHash); q.PortableHash != "" && (e != nil || len(b) != sha256.Size) {
			return syncStale()
		}
		for i, t := range q.Disks {
			if !backupdest.External(t) || slices.Contains(q.Disks[:i], t) || q.Folder == t {
				return syncStale()
			}
		}
	} else {
		for _, cfg := range append([]syncSettings{j.cfg}, j.others...) {
			if cfg.Plan.Revision == q.Revision {
				c = cfg
				break
			}
		}
		if !c.Plan.Catalog || c.Plan.Held || c.Interrupted || c.Plan.Replaces != "" || j.queued(q.Revision) || q.PortableHash != "" || len(c.Keys) != 1+len(c.Plan.Targets) {
			return syncStale()
		}
		for _, t := range append([]string{c.Plan.Source}, c.Plan.Targets...) {
			if within(q.Folder, t) || within(t, q.Folder) {
				return svc.Bad("recovery", "Bitte einen getrennten Zielordner außerhalb des Plans wählen.")
			}
		}
	}
	job, cancel := context.WithCancel(j.Folders.Context)
	j.cancel = cancel
	j.digest = ""
	j.phase = "scanning"
	j.status = SyncStatus{Phase: j.phase, Started: time.Now().Format(time.RFC3339), Items: []SyncItem{}}
	go func() {
		defer cancel()
		x := syncRun{ctx: job, jobs: j, runID: newJournalID(), plan: SyncPlan{Mode: "copy", Resume: true, Targets: c.Plan.Targets}}
		if len(q.Disks) > 0 {
			x.plan.Targets = q.Disks
		}
		err := x.assist(q, c, prev)
		j.finish(context.WithoutCancel(job), a, q.Mode, "", err, x.runID, nil)
	}()
	return nil
}

type selection struct {
	run       *syncRun
	allocated int64
	rights    map[string]*filePermissions
	missing   map[string]inventoryFile
	damaged   map[string]bool
	already   map[string]inventoryFile
	*RescuePreview
	files   syncTree
	origins map[string]int
	sum     hash.Hash
}

func (s *selection) add(name string, idx int, e syncEntry) error {
	if _, ok := s.files[name]; ok || len(name) > 4060 || e.size < 0 || e.size > math.MaxInt64-s.Bytes {
		return syncChanged()
	}
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		if s.files[dir].kind == "file" {
			return syncChanged()
		}
		s.files[dir] = syncEntry{kind: "dir"}
	}
	s.files[name], s.origins[name] = e, idx
	s.Files++
	s.Bytes += e.size
	fmt.Fprintf(s.sum, "file %q %d %q %s %d %d %d\n", name, idx, e.rel, e.hash, e.size, e.ino, e.mtime.Nano())
	return nil
}

func (x *syncRun) assist(q Recovery, c syncSettings, prev *RescuePreview) error {
	folder := q.Folder
	if q.Reuse {
		folder = path.Dir(folder)
	}
	dest, err := x.replacement(c, folder)
	if err != nil {
		return err
	}
	defer dest.dir.Close()
	// Index 1 is reserved by restoreTree. Real data sources start at index 2.
	x.roots = syncRoots{dest, dest}
	defer func() { x.roots[2:].close() }()
	p := &RescuePreview{Offline: []string{}, rows: []RescueRow{}, request: q.requestKey()}
	s := selection{RescuePreview: p, files: syncTree{}, origins: map[string]int{}, sum: sha256.New(), damaged: map[string]bool{}, already: map[string]inventoryFile{}, missing: map[string]inventoryFile{}}
	if err = x.loadRescue(q, &s); err != nil {
		return err
	}
	fmt.Fprintf(s.sum, "%q %q\n", p.request, dest.key)
	info, _ := os.ReadFile("/proc/meminfo")
	x.budget = scanBudget(string(info), len(x.plan.Targets))
	for i, t := range x.plan.Targets {
		var r *syncRoot
		label := t
		if len(q.Disks) > 0 {
			r, err = syncDisk(t)
		} else {
			r, err = x.pinned(c, i+1, false)
			if i < len(c.Evidence) {
				label = c.Evidence[i].Name
			}
		}
		if err != nil || r.missing {
			if err == nil {
				r.dir.Close()
			}
			p.Offline = append(p.Offline, label)
			fmt.Fprintf(s.sum, "offline %q\n", t)
			continue
		}
		x.roots = append(x.roots, r)
		if len(q.Disks) > 0 && r.network || sameDirectory(dest.dir, r.dir) || within(dest.host, r.host) || within(r.host, dest.host) {
			return syncChanged()
		}
		fmt.Fprintf(s.sum, "disk %q %q\n", t, r.key)
	}
	started := time.Now()
	switch {
	case q.Resume != "" && (len(q.Disks) == 0 || q.PortableHash != ""):
		p.PortableHash = q.PortableHash
		err = x.selectCopies(&s, x.checkpoint.Stamp, len(q.Disks) == 0, x.checkpoint.each(x.ctx))
	case len(q.Disks) == 0:
		err = x.fromCatalog(c, q.At, &s)
	case q.PortableHash != "":
		err = x.fromPortable(strings.ToLower(q.PortableHash), &s)
	default:
		err = x.fromDisks(q.Strategy, &s)
		if err == nil && q.Resume != "" {
			err = x.reconcileDisks(&s)
		}
	}
	if err != nil {
		return err
	}
	if err = x.check(); err != nil {
		return err
	}
	accounts := accountCache{}
	if q.RestorePermissions {
		for _, name := range slices.Sorted(maps.Keys(s.rights)) {
			if err = x.check(); err != nil {
				return err
			}
			rights := s.rights[name]
			if !rights.Directory {
				continue
			}
			if len(name) > 4060 || s.files[name].kind == "file" {
				return syncStale()
			}
			if x.checkpoint.Inode != 0 {
				f, e := syncDir(dest.dir, path.Join(x.checkpoint.Base, name), false)
				if e == nil {
					var st unix.Stat_t
					err := unix.Fstat(int(f.Fd()), &st)
					full := path.Join(x.checkpoint.Base, name)
					pending := x.checkpoint.marked(f, full)
					if !pending && !rights.matchesFD(int(f.Fd())) {
						s.permissionDifference(name)
					}
					f.Close()
					if err != nil {
						return err
					}
					s.files[name] = syncEntry{kind: "dir", fileRef: ref(name, st)}
					fmt.Fprintf(s.sum, "existing dir %q %d %d %t\n", name, st.Dev, st.Ino, pending)
					if pending {
						x.checkpoint.track(full)
						p.PermissionDirs++
						if p.IdentityIssue == "" {
							p.IdentityIssue = accounts.check(rights, len(q.Disks) > 0)
						}
					}
					continue
				}
				if !errors.Is(e, os.ErrNotExist) {
					return e
				}
			}
			s.files[name] = syncEntry{kind: "dir"}
			p.PermissionDirs++
			if p.IdentityIssue == "" {
				p.IdentityIssue = accounts.check(rights, len(q.Disks) > 0)
			}
		}
	}
	for name, entry := range s.files {
		if entry.kind != "file" {
			continue
		}
		if (q.Resume != "" || q.Reuse) && entry.size >= partialMin {
			op := syncOp{"copy", path.Join(x.checkpoint.Base, name), s.origins[name], 1}
			allocated, err := x.allocatedPartial(op, entry)
			if err != nil {
				return err
			}
			s.allocated += allocated
			p.PartialBytes = s.allocated
		}
		if s.rights[name] != nil {
			p.PermissionFiles++
			if q.RestorePermissions && p.IdentityIssue == "" {
				p.IdentityIssue = accounts.check(s.rights[name], len(q.Disks) > 0)
			}
		} else if q.RestorePermissions {
			return permissionsMissing()
		}
	}
	var st unix.Statfs_t
	if err = unix.Fstatfs(int(dest.dir.Fd()), &st); err != nil {
		return err
	}
	if st.Bsize <= 0 || st.Bavail > math.MaxInt64/uint64(st.Bsize) {
		return offlineErr()
	}
	p.Free = int64(st.Bavail) * int64(st.Bsize)
	need := p.Bytes - s.allocated
	p.SpaceOK = p.Free > need && (p.Free-need)/int64(st.Bsize) >= int64(len(s.files)+1)
	// Estimate from actual scan work until the live transfer rate is available.
	if p.Files > 0 {
		seconds := time.Since(started).Seconds()
		// Only the remaining bytes need copying and reading back. A resumed
		// scan may have spent most of its time verifying completed files.
		if x.inspectedBytes > 0 && p.Bytes > 0 {
			bytesPerSecond := float64(x.inspectedBytes) / max(seconds, 0.001)
			seconds = 2 * float64(p.Bytes) / bytesPerSecond
		}
		p.Seconds = max(1, int64(math.Ceil(seconds)))
	}
	p.Damaged = len(s.damaged)
	p.Already = len(s.already)
	fmt.Fprintf(s.sum, "%d %t %s\n", p.Stamp, p.Verified, p.PortableHash)
	p.binding = fmt.Sprintf("%x", s.sum.Sum(nil))
	if prev != nil {
		if p.IdentityIssue != "" || prev.binding != p.binding || !p.SpaceOK || p.Files == 0 && p.Already == 0 && p.PermissionDirs == 0 {
			return syncStale()
		}
		p.Token = prev.Token
		// Only inspection results can authorize a write. Results remain pageable.
		p.request = ""
	} else {
		p.Token = rand.Text()
	}
	j := x.jobs
	j.mu.Lock()
	j.status.Rescue = p
	j.status.Current = ""
	j.mu.Unlock()
	if prev == nil {
		return nil
	}
	x.plan.Targets = []string{folder}
	_, err = x.restoreTree(q, s.files, p.Bytes, s.origins)
	if err == nil && p.Missing == 0 && (p.Verified || len(p.Offline) == 0) {
		_, err = x.checkpoint.db.ExecContext(x.ctx, "UPDATE rescue_sessions SET complete=1 WHERE id=?", x.checkpoint.ID)
	}
	if err == nil {
		j.mu.Lock()
		j.status.Message = fmt.Sprintf("Rettung abgeschlossen. %d Dateien kopiert.", p.Files)
		if p.Verified {
			j.status.Message += fmt.Sprintf(" Fehlende Dateien laut Katalog: %d.", p.Missing)
		} else {
			j.status.Message += " Ohne geprüften Katalog bleibt die Vollständigkeit unbekannt."
		}
		j.mu.Unlock()
	}
	return err
}
