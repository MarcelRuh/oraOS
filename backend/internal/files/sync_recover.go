package files

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"oraos/internal/backupdest"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

type Recovery struct {
	Reuse              bool     `json:"reuse,omitempty"`
	RestorePermissions bool     `json:"restorePermissions,omitempty"`
	Resume             string   `json:"resume,omitempty"`
	Priority           []string `json:"priority,omitempty"`
	At                 int64    `json:"at,omitempty"`
	Token              string   `json:"token,omitempty"`
	Strategy           string   `json:"strategy,omitempty"`
	PortableHash       string   `json:"portableHash,omitempty"`
	Disks              []string `json:"disks,omitempty"`
	Revision           string   `json:"revision"`
	Path               string   `json:"path"`
	Target             string   `json:"target"`
	Stamp              int64    `json:"stamp"`
	Digest             string   `json:"digest"`
	Mode               string   `json:"mode"`
	Prefix             string   `json:"prefix,omitempty"`
	Folder             string   `json:"folder,omitempty"`
	Confirm            bool     `json:"confirm"`
}

func (j *SyncJobs) Recover(ctx context.Context, a plans.Actor, q Recovery) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.load(ctx); err != nil {
		return err
	}
	if j.cancel != nil {
		return syncBusy()
	}
	if q.Mode == "inspect" || q.Mode == "salvage" {
		return j.guided(a, q)
	}
	if q.Reuse || q.RestorePermissions || q.Resume != "" || len(q.Priority) > 0 || q.At != 0 || q.Token != "" || q.Strategy != "" || q.PortableHash != "" {
		return svc.Bad("recovery", "Ungültige Parameter für diese Wiederherstellung.")
	}
	if q.Mode == "emergency" {
		return j.emergency(a, q)
	}
	if len(q.Disks) != 0 {
		return syncStale()
	}
	folder := q.Mode == "folder" || q.Mode == "merge"
	heal := q.Mode == "heal"
	entire := (folder || heal) && q.Prefix == "." && q.Path == "." && q.Digest == ""
	validTarget := validPath(q.Folder) && q.Folder == path.Clean(q.Folder) || folder && backupdest.External(q.Folder)
	if !q.Confirm || !fs.ValidPath(q.Path) || len(q.Path) >= 4096 || !entire && (q.Path == "." || len(q.Digest) != 64) || q.Stamp <= 0 ||
		(heal || q.Mode == "merge") && !entire || heal && q.Folder != "" || !folder && !heal && (q.Prefix != "" || q.Mode != "recover" && q.Mode != "repair") ||
		folder && (q.Folder == "" || !fs.ValidPath(q.Prefix) || q.Prefix != "." && !strings.HasPrefix(q.Path, q.Prefix+"/")) ||
		q.Folder != "" && (q.Mode == "repair" || !validTarget) {
		return svc.Bad("recovery", "Datei und Bestätigung prüfen.")
	}
	for _, part := range strings.Split(q.Path, "/") {
		if reserved(part) || temporaryEntry(part) || part == ".zfs" {
			return syncStale()
		}
	}
	configs := append([]syncSettings{j.cfg}, j.others...)
	n := slices.IndexFunc(configs, func(c syncSettings) bool { return q.Revision != "" && c.Plan.Revision == q.Revision })
	if n < 0 {
		return syncStale()
	}
	cfg := configs[n]
	if j.queued(q.Revision) || !cfg.Plan.Catalog || cfg.Interrupted || cfg.Plan.Held || cfg.Plan.Replaces != "" || !slices.Contains(cfg.Plan.Targets, q.Target) || len(cfg.Keys) != 1+len(cfg.Plan.Targets) {
		return syncStale()
	}
	db, err := j.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return err
	}
	var size int64
	if entire {
		if db.QueryRowContext(ctx, "SELECT bytes FROM inventories WHERE plan=? AND target=? AND stamp=?", inventoryKey(cfg), q.Target, q.Stamp).Scan(&size) != nil {
			return syncStale()
		}
	} else if db.QueryRowContext(ctx, "SELECT f.bytes FROM inventory_files f JOIN inventories i USING(plan,target) WHERE f.plan=? AND f.target=? AND f.path=? AND f.digest=? AND i.stamp=?", inventoryKey(cfg), q.Target, q.Path, q.Digest, q.Stamp).Scan(&size) != nil {
		return syncStale()
	}
	if n != 0 {
		if err = j.change(ctx, "select", q.Revision); err != nil {
			return err
		}
	}
	now := time.Now().Format(time.RFC3339)
	cfg.Last = SyncStatus{Phase: "error", Started: now, Message: "Wiederherstellung unterbrochen. Bitte neu prüfen.", Items: []SyncItem{}}
	if q.Mode == "repair" || heal {
		cfg.Unverified = true
	}
	if err = j.store(ctx, cfg); err != nil {
		return err
	}
	j.cfg = cfg
	j.status = SyncStatus{Phase: "scanning", Current: q.Path, Started: now, Bytes: size, Total: 1, Items: []SyncItem{}}
	j.phase = "scanning"
	j.digest = ""
	job, cancel := context.WithCancel(j.Folders.Context)
	j.cancel = cancel
	go func() {
		defer cancel()
		x := syncRun{ctx: job, jobs: j, plan: cfg.Plan, runID: newJournalID()}
		x.plan.Resume = false
		var output string
		var e error
		switch q.Mode {
		case "merge":
			output, e = x.combine(q, cfg)
		case "heal":
			e = x.heal(q, cfg, configs)
		default:
			output, e = x.recoverFile(q, cfg, configs, size)
		}
		if e == nil {
			j.mu.Lock()
			if !folder && !heal {
				j.status.Done = 1
				j.status.Copies = 1
			}
			j.status.Recovered = output
			if heal {
				j.status.Message = fmt.Sprintf("Ziel geprüft, %d Datei(en) repariert. Gesamten Katalog erneut prüfen.", j.status.Copies)
			} else if q.Mode == "repair" {
				j.status.Message = "Kopie repariert und geprüft. Bitte den gesamten Katalog erneut prüfen."
			} else if folder {
				j.status.Message = "Ordner wiederhergestellt und geprüft."
			} else {
				j.status.Message = "Datei wiederhergestellt und geprüft."
			}
			j.mu.Unlock()
		}
		j.finish(context.WithoutCancel(job), a, q.Mode, "", e, x.runID, nil)
	}()
	return nil
}

func (x *syncRun) pinned(c syncSettings, i int, writable bool) (*syncRoot, error) {
	if i >= len(c.Keys) {
		return nil, syncStale()
	}
	sel := c.Plan.Source
	if i > 0 {
		sel = c.Plan.Targets[i-1]
	}
	var r *syncRoot
	var err error
	if i > 0 && backupdest.External(sel) {
		r, err = syncDisk(sel)
	} else {
		r, err = x.jobs.Folders.Files.localSyncRoot(x.ctx, sel, writable, i == 0 || c.Plan.Mode == "both")
	}
	if err != nil {
		return nil, err
	}
	if r.missing || r.key != c.Keys[i] || i > 0 && c.Plan.RequireEncrypted && !backupdest.Encrypted(r.dir) {
		r.dir.Close()
		return nil, syncChanged()
	}
	return r, nil
}

// Hash a single regular file through its pinned directory. Never follow a
// symlink or cross a mount to find a replacement.
func (x *syncRun) readOne(r *syncRoot, name string, missingOK bool) (syncEntry, error) {
	var e syncEntry
	release, err := x.reserve(r)
	if err != nil {
		return e, err
	}
	defer release()
	d, err := syncDir(r.dir, path.Dir(name), false)
	if err != nil {
		return e, err
	}
	defer d.Close()
	if realDir(d, "") != path.Join(r.host, path.Dir(name)) {
		return e, syncChanged()
	}
	var st unix.Stat_t
	if err = unix.Fstatat(int(d.Fd()), path.Base(name), &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if missingOK && err == unix.ENOENT {
			return e, nil
		}
		return e, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Dev != devOf(d) {
		return e, syncChanged()
	}
	h := sha256.New()
	if err = ref(path.Base(name), st).copyBuffered(x.ctx, d, syncWriter{x, h, false}, x.buffer()); err != nil {
		return e, err
	}
	e = syncEntry{fileRef: ref(name, st), kind: "file", hash: fmt.Sprintf("%x", h.Sum(nil)), ctime: st.Ctim}
	if !matches(int(d.Fd()), path.Base(name), e, true) {
		return e, syncChanged()
	}
	return e, nil
}

func (x *syncRun) donor(q Recovery, c syncSettings, all []syncSettings, size int64) (*syncRoot, syncEntry, error) {
	for _, other := range all {
		if !other.Plan.Catalog || other.Plan.Held || other.Plan.Replaces != "" || other.Interrupted || len(other.Keys) < 2 || other.Keys[0] != c.Keys[0] || other.Plan.Source != c.Plan.Source {
			continue
		}
		for i, t := range append(slices.Clone(other.Plan.Targets), "") {
			if t == q.Target || t == "" && other.Plan.Revision != q.Revision {
				continue
			}
			if err := x.check(); err != nil {
				return nil, syncEntry{}, err
			}
			idx := i + 1
			if t == "" {
				idx = 0
			}
			r, e := x.pinned(other, idx, false)
			if e != nil {
				continue
			}
			entry, e := x.readOne(r, q.Path, false)
			if e == nil && entry.hash == q.Digest && entry.size == size {
				return r, entry, nil
			}
			r.dir.Close()
		}
	}
	return nil, syncEntry{}, svc.Conflict("no_donor", "Keine erreichbare Kopie stimmt mit der gespeicherten Prüfsumme überein. Das Ziel blieb unverändert.")
}

func (x *syncRun) recoverFile(q Recovery, c syncSettings, all []syncSettings, size int64) (string, error) {
	disk, err := x.pinned(c, 1+slices.Index(c.Plan.Targets, q.Target), q.Mode == "repair")
	if err != nil {
		return "", err
	}
	defer disk.dir.Close()
	if q.Mode == "folder" {
		return x.recoverFolder(q, c, disk)
	}
	current, err := x.readOne(disk, q.Path, q.Mode == "repair")
	if err != nil {
		return "", err
	}
	verified := current.hash == q.Digest && current.size == size
	var from, to *syncRoot
	var src, dst syncEntry
	var name, base string
	if q.Mode == "repair" {
		if verified {
			return "", svc.Conflict("copy_intact", "Die Datei stimmt bereits mit dem Katalog überein. Keine Änderung.")
		}
		from, src, err = x.donor(q, c, all, size)
		if err != nil {
			return "", err
		}
		defer from.dir.Close()
		to, dst, name, base = disk, current, q.Path, q.Target
	} else {
		if !verified {
			return "", svc.Conflict("sync_hash", "Die Sicherung stimmt nicht mit dem Katalog überein. Keine Datei wiederhergestellt.")
		}
		from, src = disk, current
		base = q.Folder
		if base == "" || base == c.Plan.Source {
			base = c.Plan.Source
			to, err = x.pinned(c, 0, true)
		} else {
			to, err = x.jobs.Folders.Files.localSyncRoot(x.ctx, base, true, false)
		}
		if err != nil {
			return "", err
		}
		defer to.dir.Close()
		if sameDirectory(to.dir, disk.dir) || within(to.host, disk.host) || within(disk.host, to.host) {
			return "", syncChanged()
		}
		name = "Recovered-" + rand.Text()[:10] + "-" + path.Base(q.Path)
		for len(name) > 255 {
			_, n := utf8.DecodeLastRuneInString(name)
			name = name[:len(name)-n]
		}
	}
	d, err := syncDir(to.dir, path.Dir(name), false)
	if err != nil {
		return "", err
	}
	defer d.Close()
	if realDir(d, "") != path.Join(to.host, path.Dir(name)) {
		return "", syncChanged()
	}
	x.roots = syncRoots{from, to}
	x.trees = []syncTree{{name: src}, {name: dst}}
	x.plan.Targets = []string{base}
	j := x.jobs
	j.mu.Lock()
	j.phase = "copying"
	j.copying = time.Now()
	if j.pause == nil {
		j.status.Phase = j.phase
	}
	j.mu.Unlock()
	if err = x.copy(syncOp{action: "copy", name: name, from: 0, to: 1}, d); err != nil {
		return "", err
	}
	return path.Join(base, name), nil
}
