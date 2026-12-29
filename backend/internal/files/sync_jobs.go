package files

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/backupdest"
	"oraos/internal/notify"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

const syncKey = "files.sync"
const agreedKey = "files.sync.agreed"

type SyncView struct {
	ProtectionGeneration uint64            `json:"-"`
	DriveNames           map[string]string `json:"driveNames,omitempty"`
	Queue                []QueueEntry      `json:"queue,omitempty"`
	Dispatching          bool              `json:"dispatching,omitempty"`
	QueueError           string            `json:"queueError,omitempty"`
	Review               bool              `json:"review,omitempty"`
	Plans                []SyncPlan        `json:"plans"`
	Plan                 SyncPlan          `json:"plan"`
	Status               SyncStatus        `json:"status"`
}

type syncSettings struct {
	ReportKey  string
	Review     bool
	Unverified bool
	Evidence   []Destination
	LastCheck  int64

	ID          string
	Interrupted bool
	Plan        SyncPlan
	Keys        []string
	Disks       []string
	Day         string
	Connection  string
	Last        SyncStatus
}
type agreement struct {
	Generation string `json:",omitempty"`
	Keys       []string
	Files      map[string]string
}

type SyncJobs struct {
	Events               svc.Publisher
	protectionGeneration uint64
	queue                []QueueEntry
	fromQueue            bool
	dispatching          bool
	queueError           string
	Busy                 func() bool
	Eject                func(context.Context, string, uint64) error
	others               []syncSettings
	cache                map[string]cachedSync
	full                 time.Time
	cleanupAfter         time.Time
	cursor               string
	nextWatch            time.Time
	Folders              *FolderJobs
	Reconnect            func(context.Context, []string)
	mu                   sync.Mutex
	initialized          bool
	cfg                  syncSettings
	status               SyncStatus
	cancel               context.CancelFunc
	pause                chan struct{}
	phase                string
	digest               string
	copying              time.Time
	pausedAt             time.Time
}

// Nur unter j.mu aufrufen. Auch zwei Läufe innerhalb einer Sekunde mit
// derselben Planrevision müssen den Zwischenspeicher getrennt entwerten.
func (j *SyncJobs) protectionChanged() {
	j.protectionGeneration++
	svc.Publish(j.Events, "file-sync.changed", nil)
}

func (j *SyncJobs) Running() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.cancel != nil
}

func (j *SyncJobs) load(ctx context.Context) error {
	if j.initialized {
		return nil
	}
	cfg := syncSettings{Plan: SyncPlan{Revision: svc.InitialPlanRevision, Mode: "copy", Targets: []string{}, Time: "03:00"}, Last: SyncStatus{Phase: "idle", Items: []SyncItem{}}}
	lib := syncLibrary{syncSettings: cfg}
	if err := j.Folders.get(ctx, syncKey, &lib); err != nil {
		return err
	}
	// Include pre-upgrade plans without inventing timestamps.
	if len(lib.Evidence) == 0 {
		lib.Evidence = evidenceFor(lib.syncSettings, syncSettings{}, 0)
	}
	for i := range lib.Others {
		if len(lib.Others[i].Evidence) == 0 {
			lib.Others[i].Evidence = evidenceFor(lib.Others[i], syncSettings{}, 0)
		}
	}
	cfg = lib.syncSettings
	j.others = lib.Others
	j.cfg = cfg
	j.status = cfg.Last
	j.initialized = true
	return nil
}

func (j *SyncJobs) View(ctx context.Context) (SyncView, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.load(ctx); err != nil {
		return SyncView{}, err
	}
	list := []SyncPlan{j.cfg.Plan}
	for _, o := range j.others {
		list = append(list, o.Plan)
	}
	// Keep offline and just-ejected targets identifiable in the UI. Names
	// are for display only. Opening a disk still requires its pinned key.
	names := make(map[string]string)
	for _, d := range j.cfg.Evidence {
		if backupdest.External(d.Target) && d.Name != "" && d.Name != d.Target {
			names[d.Target] = d.Name
		}
	}
	return SyncView{ProtectionGeneration: j.protectionGeneration, DriveNames: names, Queue: slices.Clone(j.queue), Dispatching: j.dispatching, QueueError: j.queueError, Review: j.cfg.Review, Plan: j.cfg.Plan, Status: j.status, Plans: list}, nil
}

func syncBusy() error { return svc.Conflict("sync_busy", "Es läuft bereits eine Synchronisation.") }
func syncStale() error {
	return svc.Conflict("sync_stale", "Plan oder Vorschau ist nicht mehr aktuell. Bitte neu laden und prüfen.")
}

func (j *SyncJobs) Save(ctx context.Context, actor plans.Actor, p SyncPlan) error {
	p.Held = false
	p.Replaces = ""
	if err := p.validate(); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.load(ctx); err != nil {
		return err
	}
	if j.cancel != nil {
		return syncBusy()
	}
	if j.queued(j.cfg.Plan.Revision) {
		return syncBusy()
	}
	if j.cfg.Plan.Replaces != "" && !j.cfg.Plan.Held || p.Revision == "" || p.Revision != j.cfg.Plan.Revision {
		return syncStale()
	}
	for _, o := range j.others {
		if overlapsPlan(p, o.Plan) {
			return svc.Conflict("sync_overlap", "Ein anderer Plan verwendet diesen Schreibbereich. Bitte getrennte Ziele wählen.")
		}
	}
	cfg := syncSettings{ID: j.cfg.ID, Review: j.cfg.Review, Unverified: j.cfg.Unverified, Plan: p, Last: SyncStatus{Phase: "idle", Items: []SyncItem{}}}
	cfg.Plan.Revision = rand.Text()
	rs, err := j.Folders.Files.syncRoots(ctx, p)
	if err != nil {
		// Disabling automation must be possible with a disconnected disk.
		old := j.cfg.Plan
		if p.RequireEncrypted != old.RequireEncrypted || p.ReportFolder != old.ReportFolder || (p.Portable && !old.Portable) || (p.Remind && !old.Remind) || j.cfg.Plan.Held || p.Daily || p.OnConnect || p.Source != old.Source || !slices.Equal(p.Targets, old.Targets) {
			return err
		}
		cfg.Keys = j.cfg.Keys
		cfg.Disks = j.cfg.Disks
		cfg.ReportKey = j.cfg.ReportKey
	} else {
		defer rs.close()
		cfg.Keys = rs.keys()
		if p.ReportFolder != "" {
			d, e := j.Folders.Files.reportRoot(ctx, p, rs)
			if e != nil {
				return e
			}
			cfg.ReportKey = d.key
			d.dir.Close()
		}
		for _, r := range rs {
			if r.external {
				cfg.Disks = append(cfg.Disks, r.mount)
			}
		}
	}
	if p.OnConnect {
		cfg.Connection, err = syncConnection(p)
		if err != nil {
			return err
		}
		if cfg.Connection == "" || p.Independent && strings.Contains(cfg.Connection, "/-") {
			return offlineErr()
		}
	}
	if p.Daily {
		now := time.Now()
		if j.Folders.Location != nil {
			now = now.In(j.Folders.Location(ctx))
		}
		if start, ok := startWindow(now, p.Time, p.Until); ok {
			cfg.Day = start.Format("2006-01-02")
		}
	}
	cfg.Evidence = evidenceFor(cfg, j.cfg, time.Now().Unix())
	if rs != nil {
		for i, r := range rs[1:] {
			if r.network {
				cfg.Evidence[i].Media = "nas"
			} else if r.external {
				cfg.Evidence[i].Media = "disk"
			}
		}
	}
	if p.Catalog && j.cfg.Plan.Catalog && p.Mode == j.cfg.Plan.Mode && inventoryKey(j.cfg) == inventoryKey(cfg) {
		cfg.LastCheck = j.cfg.LastCheck
	}
	if rs == nil && slices.Equal(cfg.Plan.Targets, j.cfg.Plan.Targets) {
		for i := range cfg.Evidence {
			if i < len(j.cfg.Evidence) {
				cfg.Evidence[i].Seen = j.cfg.Evidence[i].Seen
				cfg.Evidence[i].Missing = j.cfg.Evidence[i].Missing && p.WarnDays > 0
			}
		}
	}
	others := j.others
	if p.Rotate {
		if len(others)+len(p.Targets) > 16 {
			return svc.Bad("sync_count", "Höchstens 16 Pläne sind möglich.")
		}
		parts := rotation(cfg)
		for i := range parts {
			parts[i].Connection, err = syncConnection(parts[i].Plan)
			if err != nil {
				return err
			}
			if parts[i].Connection == "" {
				return offlineErr()
			}
		}
		cfg = parts[0]
		others = append(slices.Clone(others), parts[1:]...)
	}
	if err = j.Folders.put(ctx, syncKey, syncLibrary{cfg, others}); err != nil {
		return err
	}
	if j.cfg.Plan.Catalog && (!p.Catalog || p.Mode != j.cfg.Plan.Mode || inventoryKey(j.cfg) != inventoryKey(cfg)) {
		j.clearInventory(ctx, j.cfg)
	}
	j.others = others
	j.cfg = cfg
	j.status = cfg.Last
	j.digest = ""
	j.protectionChanged()
	j.Folders.Files.audit(ctx, actor, "files.sync_plan", nil, map[string]any{"mode": p.Mode, "daily": p.Daily, "onConnect": p.OnConnect})
	return nil
}

func (j *SyncJobs) Action(ctx context.Context, a plans.Actor, action, revision, token string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.load(ctx); err != nil {
		return err
	}
	if revision == "" || revision != j.cfg.Plan.Revision {
		return syncStale()
	}
	switch action {
	case "enqueue", "dequeue", "promote", "demote", "dispatch", "hold":
		err := j.order(ctx, a, action, token)
		if err == nil {
			j.queueError = ""
			if action == "hold" {
				j.protectionChanged()
			}
		}
		j.Folders.Files.audit(ctx, a, "files.sync_"+action, err, map[string]any{})
		return err
	}
	if j.queued(revision) && action != "new" && action != "select" {
		return syncBusy()
	}
	switch action {
	case "new", "select", "remove", "restore", "replace", "adopt":
		if j.cancel != nil {
			return syncBusy()
		}
		var err error
		if action == "replace" {
			err = j.replaceDisk(ctx, token)
		} else if action == "adopt" {
			err = j.adoptDisk(ctx, token)
		} else if action == "restore" {
			err = j.restore(ctx, token)
		} else {
			err = j.change(ctx, action, token)
		}
		if err == nil {
			j.protectionChanged()
		}
		j.Folders.Files.audit(ctx, a, "files.sync_"+action, err, map[string]any{})
		return err
	}
	if action == "verify" && (j.cfg.Plan.Replaces != "" || !j.cfg.Plan.Catalog || j.cfg.Interrupted || j.cfg.Plan.Held) {
		return syncStale()
	}
	if action == "preview" || action == "run" || action == "verify" {
		if j.cancel != nil {
			return syncBusy()
		}
		if action == "run" && (j.status.Phase != "ready" || token == "" || token != j.status.Token || j.digest == "") {
			return syncStale()
		}
		return j.start(ctx, a, action, "")
	}
	if j.cancel == nil {
		return syncStale()
	}
	switch action {
	case "pause":
		if j.pause == nil {
			j.pause = make(chan struct{})
			j.pausedAt = time.Now()
			j.status.Phase = "paused"
			j.status.ETA = 0
			j.status.Speed = 0
		}
	case "resume":
		if j.pause != nil {
			if j.phase == "copying" {
				since := j.pausedAt
				if since.Before(j.copying) {
					since = j.copying
				}
				j.copying = j.copying.Add(time.Since(since))
			}
			close(j.pause)
			j.pause = nil
			j.status.Phase = j.phase
		}
	case "cancel":
		j.cancel()
	default:
		return svc.Bad("sync_action", "Unbekannte Aktion.")
	}
	return nil
}

// start is always called with mu held. A saved interruption marker prevents
// a reboot from replaying a daily destructive operation.
func (j *SyncJobs) start(ctx context.Context, a plans.Actor, action, day string) error {
	cfg := j.cfg
	if err := cfg.Plan.validate(); err != nil {
		return err
	}
	if len(cfg.Keys) != 1+len(cfg.Plan.Targets) {
		return syncStale()
	}
	active := cfg
	var skipped []string
	if cfg.Plan.Independent && (action == "auto" || action == "restart") {
		var err error
		active, skipped, err = cfg.online()
		if err != nil {
			return err
		}
	}
	now := time.Now().Format(time.RFC3339)
	if action == "verify" {
		cfg.LastCheck = time.Now().Unix()
	}
	writing := action != "verify" && action != "preview"
	// A queued approval is volatile. Persist a review latch before touching
	// files, so an interrupted queue cannot resume under a different digest.
	queued := action == "run" && j.queued(cfg.Plan.Revision)
	cfg.Review = cfg.Review || queued
	cfg.Unverified = cfg.Unverified || (writing && cfg.Plan.Catalog)
	cfg.Interrupted = writing && !queued && cfg.Plan.Mode == "copy" && cfg.Plan.Resume
	cfg.Last = SyncStatus{Phase: "error", Started: now, Message: "Synchronisation unterbrochen. Bitte neu prüfen.", Items: []SyncItem{}}
	if cfg.Interrupted {
		cfg.Last.Message = "Kopiervorgang unterbrochen. oraOS prüft die verfügbaren Ordner vor dem Fortsetzen."
	}
	if day != "" {
		cfg.Day = day
	}
	if err := j.store(ctx, cfg); err != nil {
		return err
	}
	if len(skipped) > 0 {
		cfg.Unverified = j.cfg.Unverified
	}
	// Hide the crash marker while the confirmed job is in progress.
	j.fromQueue = queued
	cfg.Review = j.cfg.Review
	j.cfg = cfg
	expected := ""
	if action == "run" {
		expected = j.digest
	}
	j.digest = ""
	j.status = SyncStatus{Phase: "scanning", Skipped: skipped, Checking: action == "verify", Started: now, Items: []SyncItem{}}
	j.phase = "scanning"
	jobCtx, cancel := context.WithCancel(j.Folders.Context)
	j.cancel = cancel
	go func() {
		defer cancel()
		x := syncRun{ctx: jobCtx, jobs: j, plan: cfg.Plan, restarting: action == "restart", runID: newJournalID(), preview: action == "preview"}
		var digest string
		var err error
		if action == "verify" {
			err = x.verifyInventory(cfg)
		} else {
			if len(skipped) > 0 {
				x.fullKey = inventoryKey(cfg)
				x.plan = active.Plan
			}
			digest, err = x.execute(active, action == "preview", expected)
			if x.power != nil {
				defer x.power.Close()
			}
		}
		end := context.WithoutCancel(jobCtx)
		if e := x.flush(end); err == nil {
			err = e
		}
		if err == nil && x.ejectMount != 0 {
			err = x.eject()
		}
		j.finish(end, a, action, digest, err, x.runID, x.written)
	}()
	return nil
}

func (x *syncRun) check() error {
	j, ctx := x.jobs, x.ctx
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		j.mu.Lock()
		wait := j.pause
		j.mu.Unlock()
		if wait == nil {
			if x.slots != nil && x.release == nil {
				var err error
				x.release, err = j.Folders.Files.transfers.acquire(ctx, x.slots)
				if err != nil {
					return err
				}
				continue
			}
			return nil
		}
		if x.release != nil {
			x.release()
			x.release = nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wait:
		}
	}
}
func (j *SyncJobs) advance(n int64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := &j.status
	s.Transferred += n
	if s.Transferred > 0 && j.pause == nil {
		s.Speed = int64(float64(s.Transferred) / max(0.001, time.Since(j.copying).Seconds()))
		s.ETA = int64(time.Since(j.copying).Seconds() * float64(s.Bytes-s.Transferred) / float64(s.Transferred))
	}
}

func (x *syncRun) execute(cfg syncSettings, preview bool, expected string) (string, error) {
	j := x.jobs
	p := cfg.Plan
	rs, err := j.Folders.Files.syncRoots(x.ctx, p)
	if err != nil {
		return "", err
	}
	defer rs.close()
	if p.ReportFolder != "" {
		d, e := j.Folders.Files.reportRoot(x.ctx, p, rs)
		if e != nil {
			return "", e
		}
		d.dir.Close()
		if d.key != cfg.ReportKey {
			return "", syncChanged()
		}
	}
	if !slices.Equal(cfg.Keys, rs.keys()) {
		return "", svc.Conflict("sync_identity", "Ein Ordner oder Speicherbereich wurde ausgetauscht. Bitte die Auswahl prüfen.")
	}
	x.roots = rs
	if p.Replaces != "" && (len(rs) != 2 || !rs[1].external || rs[1].network) {
		return "", syncChanged()
	}
	if !preview && p.Eject {
		x.ejectMount, err = usbMount(p.Targets[0])
		if err != nil {
			return "", err
		}
	}
	if !preview {
		defer x.watchUSB()()
	}
	x.beginScan()
	free := make([]int64, len(rs))
	for i, r := range rs {
		t, err := x.scan(i)
		if err != nil {
			return "", err
		}
		x.trees = append(x.trees, t)
		free[i] = r.free
	}
	agreedKey := scopedKey(agreedKey, cfg.ID)
	var prior agreement
	if p.Mode == "both" {
		if err := j.loadAgreement(x.ctx, agreedKey, &prior); err != nil {
			return "", err
		}
		if !slices.Equal(prior.Keys, cfg.Keys) {
			prior.Files = nil
		}
	}
	// Count allocated partial blocks only for a matching, pending copy.
	if p.Resume && !p.Spread {
		for name, src := range x.trees[0] {
			if src.kind != "file" || src.size < partialMin {
				continue
			}
			for i := 1; i < len(rs); i++ {
				dst := x.trees[i][name]
				if dst.kind != "" && (dst.kind != "file" || dst.hash == src.hash) {
					continue
				}
				allocated, e := x.allocatedPartial(syncOp{"copy", name, 0, i}, src)
				if e != nil {
					return "", e
				}
				free[i] += allocated
			}
		}
	}
	b, err := planSync(p, x.trees, free, prior.Files)
	if err != nil {
		return "", err
	}
	suspicious, examples := b.suspicious(x.trees)
	guarded := suspicious > 0 || b.guarded(x.trees)
	if expected != "" && b.digest != expected {
		if guarded {
			j.mu.Lock()
			j.status.Suspicious, j.status.SuspiciousPaths = suspicious, examples
			j.status.Guarded = true
			j.mu.Unlock()
		}
		return "", syncChanged()
	}
	if err = x.check(); err != nil {
		return "", err
	}
	if err = x.revalidate(p); err != nil {
		return "", err
	}
	j.mu.Lock()
	b.describe(p, x.trees, &j.status)
	j.status.Suspicious, j.status.SuspiciousPaths = suspicious, examples
	j.status.Guarded = guarded
	j.status.SameDevice = x.sameDevice()
	j.status.Reused = x.hits
	j.status.Current = ""
	if !preview {
		j.phase = "copying"
		j.copying = time.Now()
		if j.pause == nil {
			j.status.Phase = j.phase
		}
	}
	j.mu.Unlock()
	if preview {
		if p.Catalog {
			if err = x.indexTrees(cfg, true); err != nil {
				return "", err
			}
		}
		return b.digest, nil
	}
	if err = x.check(); err != nil {
		return "", err
	}
	if expected == "" && suspicious > 0 {
		return "", svc.Conflict("sync_guard", "Auffällige Inhaltsänderung, möglicherweise verschlüsselt. Automatik angehalten. Vor der Bestätigung Originale prüfen.")
	}
	if expected == "" && guarded {
		return "", svc.Conflict("sync_guard", "Ungewöhnlich viele Änderungen oder Löschungen. Die Automatik hat nichts übertragen. Bitte Vorschau prüfen und manuell bestätigen.")
	}
	if x.restarting {
		for _, o := range b.ops {
			if o.action == "copy" && x.trees[o.to][o.name].kind != "" {
				return "", svc.Conflict("sync_restart", "Zieldateien unterscheiden sich. Bitte vor dem Überschreiben die Vorschau prüfen.")
			}
		}
	}
	// Persist a start marker before the first change. It also makes an
	// interrupted transfer visible when the final batch could not be flushed.
	if err = j.record(x.ctx, SyncRecord{
		ID: x.runID + "-00000000", At: time.Now().UTC().Format(time.RFC3339),
		Plan: p.label(), Run: x.runID, Action: "started", From: p.Source, Path: p.Source,
	}); err != nil {
		return "", err
	}
	if slices.ContainsFunc(b.ops, func(o syncOp) bool { return o.action == "conflict" }) {
		x.conflicts = true
		x.ejectMount = 0
	}
	if err = x.apply(p, b); err != nil {
		return "", err
	}
	if p.Mode == "both" {
		if err = j.saveAgreement(x.ctx, agreedKey, cfg.Keys, b.agreed); err != nil {
			return "", err
		}
	}
	if !x.conflicts && (p.Catalog || p.Eject || p.Replaces != "" || p.ReportFolder != "") {
		if err = x.completeInventory(cfg, b); err != nil {
			return "", err
		}
		if p.ReportFolder != "" {
			if err = x.writeReport(cfg); err != nil {
				return "", svc.Conflict("report_failed", "Dateiabgleich durchgeführt, aber der Notfallbericht konnte nicht gespeichert werden. Berichtsordner und freien Platz prüfen.")
			}
		}
	}
	return "", nil
}

func syncError(err error) string {
	var se *svc.Error
	switch {
	case errors.As(err, &se):
		return se.Message
	case errors.Is(err, unix.ENOSPC), errors.Is(err, unix.EDQUOT):
		return "Am Ziel fehlt freier Speicherplatz."
	case errors.Is(err, unix.ENODEV), errors.Is(err, unix.ENXIO), errors.Is(err, unix.ENOMEDIUM), errors.Is(err, unix.ESTALE):
		return "Ein Datenträger oder eine Freigabe ist nicht mehr erreichbar. Bitte erneut verbinden und die Vorschau prüfen."
	case errors.Is(err, unix.EIO), errors.Is(err, unix.EREMOTEIO):
		// Auch ein defektes Medium kann EIO auslösen. Keine Trennung unterstellen.
		var pe *os.PathError
		if errors.As(err, &pe) {
			switch pe.Op {
			case "write", "writeat", "sync", "truncate":
				return "Schreibfehler am Ziel. Bitte Zieldatenträger und Verbindung prüfen, dann die Vorschau erneut öffnen."
			case "read", "readat", "readdir":
				return "Lesefehler. Bitte Datenträger und Verbindung prüfen, dann die Vorschau erneut öffnen."
			}
		}
		return "Ein-/Ausgabefehler. Bitte beide Datenträger und ihre Verbindungen prüfen, dann die Vorschau erneut öffnen."
	case errors.Is(err, unix.EROFS):
		return "Das Dateisystem ist schreibgeschützt. Bitte den Zustand des Datenträgers und den Schreibschutz prüfen."
	case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		return "Der Zugriff wurde verweigert. Bitte Lese- und Schreibrechte prüfen."
	case errors.Is(err, unix.EXDEV), errors.Is(err, unix.ELOOP):
		return "Unerwarteter Einhängepunkt oder Link im Ordner. Bitte die Auswahl prüfen."
	case errors.Is(err, unix.EOPNOTSUPP), errors.Is(err, unix.ENOSYS):
		return "Das Dateisystem unterstützt den sicheren Austausch von Dateien nicht."
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.EEXIST):
		return "Quelle oder Ziel wurde geändert. Bitte neu prüfen."
	}
	return "Synchronisation fehlgeschlagen. Bitte die Datenträger und den zuletzt bearbeiteten Pfad prüfen."
}

func (j *SyncJobs) finish(ctx context.Context, a plans.Actor, action, digest string, err error, runID string, written map[int]bool) {
	j.mu.Lock()
	detached := action == "emergency" || action == "salvage" || action == "inspect"
	st := j.status
	st.ETA = 0
	st.Speed = 0
	st.Throttled = false
	st.LoadReason = ""
	st.AutoMiB = 0
	st.Finished = time.Now().Format(time.RFC3339)
	level := notify.Info
	switch {
	case errors.Is(err, context.Canceled):
		st.Phase = "cancelled"
	case err != nil:
		st.Phase = "error"
		st.Message = syncError(err)
		level = notify.Warning
		j.Folders.Files.log().Error("Dateisynchronisation", "err", err)
	case action == "preview":
		st.Phase = "ready"
		st.Token = rand.Text()
		j.digest = digest
	default:
		st.Phase = "done"
		if action == "verify" {
			st.Message = "Katalogprüfung abgeschlossen. Alle erfassten Dateien stimmen überein."
		}
		if st.Ejected {
			st.Message = "Synchronisation geprüft und USB-Laufwerk ausgeworfen."
			if j.cfg.Plan.PowerSave && !st.AutoSuspend {
				level = notify.Warning
				st.Message += " USB-Energiesparen nicht verfügbar."
			}
		}
		st.Current = ""
		if len(st.Skipped) > 0 {
			st.Message = fmt.Sprintf("Erreichbare Ziele abgeglichen. %d Ziel(e) offline. %d Konflikte.", len(st.Skipped), st.Conflicts)
		}
		if len(st.USBWarnings) > 0 {
			st.Message = strings.TrimSpace(st.Message + " Auffällige USB-Leistung oder E/A-Fehler. Laufwerk und Verbindung prüfen.")
		}
		if st.Conflicts > 0 || len(st.USBWarnings) > 0 || st.Rescue != nil && (st.Rescue.Missing > 0 || !st.Rescue.Verified) {
			level = notify.Warning
		}
	}
	if !detached {
		j.cfg.Interrupted = j.cfg.Interrupted && err != nil && j.Folders.Context.Err() != nil
	}
	if len(st.Skipped) > 0 && (err != nil || st.Conflicts > 0) && j.cfg.Plan.Catalog {
		j.cfg.Unverified = true
	}
	single := action == "heal" || action == "merge" || detached || action == "folder" || action == "recover" || action == "repair"
	var problem *svc.Error
	if errors.As(err, &problem) && problem.Code == "sync_empty" {
		st.Guarded = true
	}
	if action != "inspect" && (action != "preview" || st.Phase == "error") {
		if e := j.recordSummary(ctx, runID, action, st); e != nil {
			st.Phase = "error"
			st.Message = "Verlauf konnte nicht gespeichert werden."
			level = notify.Warning
			err = e
		}
	}
	if !detached && (st.Guarded || j.fromQueue) && st.Phase != "done" {
		j.cfg.Review = true
	}
	if (action == "verify" || action == "recover" || action == "folder") && err != nil {
		j.cfg.Unverified = true
	}
	if !single && st.Phase == "done" && st.Conflicts == 0 {
		if action == "run" {
			j.cfg.Review = false
		}
		if len(st.Skipped) == 0 {
			j.cfg.Unverified = false
		}
		online := 0
		for i := range j.cfg.Evidence {
			if slices.Contains(st.Skipped, j.cfg.Evidence[i].Target) {
				continue
			}
			online++
			d := &j.cfg.Evidence[i]
			if proof, ok := st.proofs[d.Target]; ok {
				if proof.count > 0 {
					d.DrillAt, d.DrillFiles = proof.stamp, proof.count
				}
				if proof.hash != "" {
					d.PortableHash = proof.hash
				}
			}
			if action != "verify" {
				d.Success = time.Now().Unix()
				d.Overdue = false
			}
			if j.cfg.Plan.Catalog && len(st.Skipped) == 0 {
				j.cfg.LastCheck = time.Now().Unix()
			}
			if written[online] {
				d.Copied = time.Now().Unix()
			}
			if st.Reused == 0 {
				d.Verified = time.Now().Unix()
			}
		}
	}
	if !detached {
		if st.Phase == "ready" {
			j.cfg.Last = SyncStatus{Phase: "idle", Items: []SyncItem{}}
		} else {
			j.cfg.Last = st
		}
		if e := j.store(ctx, j.cfg); e != nil {
			err = e
			st.Phase = "error"
			level = notify.Warning
			st.Message = "Status konnte nicht gespeichert werden."
		}
	}
	j.Folders.Files.audit(ctx, a, "files.sync_"+action, err, map[string]any{"phase": st.Phase, "done": st.Done, "conflicts": st.Conflicts})
	if action != "inspect" && j.Folders.Notify != nil && (st.Phase == "error" || st.Phase == "done") {
		msg := st.Message
		if msg == "" {
			msg = fmt.Sprintf("Abgeschlossen. %d Dateien kopiert, %d Einträge entfernt, %d Konflikte.", st.Copies, st.Deletes, st.Conflicts)
		}
		j.Folders.Notify.Notify(ctx, level, "Dateisynchronisation", msg, "backup")
	}
	j.status = st
	if action != "inspect" && (action != "preview" || st.Phase == "error") {
		j.protectionChanged()
	}
	j.cancel = nil
	j.fromQueue = false
	j.pause = nil
	if j.dispatching {
		j.dispatching = false
		if st.Phase == "done" && st.Conflicts == 0 && j.Folders.Context.Err() == nil {
			if e := j.dispatch(ctx); e != nil {
				j.queueError = syncError(e)
			}
		}
	}
	j.mu.Unlock()
}
