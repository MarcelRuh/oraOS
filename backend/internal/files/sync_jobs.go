package files

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/notify"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

const syncKey = "files.sync"
const agreedKey = "files.sync.agreed"

type SyncView struct {
	Plan   SyncPlan   `json:"plan"`
	Status SyncStatus `json:"status"`
}

type syncSettings struct {
	Plan       SyncPlan
	Keys       []string
	Disks      []string
	Day        string
	Connection string
	Last       SyncStatus
}
type agreement struct {
	Keys  []string
	Files map[string]string
}

type SyncJobs struct {
	Folders     *FolderJobs
	Reconnect   func(context.Context, []string)
	mu          sync.Mutex
	initialized bool
	cfg         syncSettings
	status      SyncStatus
	cancel      context.CancelFunc
	pause       chan struct{}
	phase       string
	digest      string
	copying     time.Time
	pausedAt    time.Time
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
	if err := j.Folders.get(ctx, syncKey, &cfg); err != nil {
		return err
	}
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
	return SyncView{j.cfg.Plan, j.status}, nil
}

func syncBusy() error { return svc.Conflict("sync_busy", "Es läuft bereits eine Synchronisation.") }
func syncStale() error {
	return svc.Conflict("sync_stale", "Plan oder Vorschau ist nicht mehr aktuell. Bitte neu laden und prüfen.")
}

func (j *SyncJobs) Save(ctx context.Context, actor plans.Actor, p SyncPlan) error {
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
	if p.Revision == "" || p.Revision != j.cfg.Plan.Revision {
		return syncStale()
	}
	cfg := syncSettings{Plan: p, Last: SyncStatus{Phase: "idle", Items: []SyncItem{}}}
	cfg.Plan.Revision = rand.Text()
	rs, err := j.Folders.Files.syncRoots(ctx, p)
	if err != nil {
		// Disabling automation must be possible with a disconnected disk.
		old := j.cfg.Plan
		if p.Daily || p.OnConnect || p.Source != old.Source || !slices.Equal(p.Targets, old.Targets) {
			return err
		}
		cfg.Keys = j.cfg.Keys
		cfg.Disks = j.cfg.Disks
	} else {
		defer rs.close()
		cfg.Keys = rs.keys()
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
		if cfg.Connection == "" {
			return offlineErr()
		}
	}
	if p.Daily {
		now := time.Now()
		if j.Folders.Location != nil {
			now = now.In(j.Folders.Location(ctx))
		}
		if now.Format("15:04") >= p.Time {
			cfg.Day = now.Format("2006-01-02")
		}
	}
	if err = j.Folders.put(ctx, syncKey, cfg); err != nil {
		return err
	}
	j.cfg = cfg
	j.status = cfg.Last
	j.digest = ""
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
	if action == "preview" || action == "run" {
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
	now := time.Now().Format(time.RFC3339)
	cfg.Last = SyncStatus{Phase: "error", Started: now, Message: "Synchronisation unterbrochen. Bitte neu prüfen.", Items: []SyncItem{}}
	if day != "" {
		cfg.Day = day
	}
	if err := j.Folders.put(ctx, syncKey, cfg); err != nil {
		return err
	}
	j.cfg = cfg
	expected := ""
	if action == "run" {
		expected = j.digest
	}
	j.digest = ""
	j.status = SyncStatus{Phase: "scanning", Started: now, Items: []SyncItem{}}
	j.phase = "scanning"
	jobCtx, cancel := context.WithCancel(j.Folders.Context)
	j.cancel = cancel
	go func() {
		defer cancel()
		x := syncRun{ctx: jobCtx, jobs: j}
		digest, err := x.execute(cfg, action == "preview", expected)
		j.finish(context.WithoutCancel(jobCtx), a, action, digest, err)
	}()
	return nil
}

func (j *SyncJobs) check(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		j.mu.Lock()
		wait := j.pause
		j.mu.Unlock()
		if wait == nil {
			return nil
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
	if !slices.Equal(cfg.Keys, rs.keys()) {
		return "", svc.Conflict("sync_identity", "Ein Ordner oder Speicherbereich wurde ausgetauscht. Bitte die Auswahl prüfen.")
	}
	x.roots = rs
	free := make([]int64, len(rs))
	for i, r := range rs {
		t, err := x.scan(i)
		if err != nil {
			return "", err
		}
		x.trees = append(x.trees, t)
		free[i] = r.free
	}
	var prior agreement
	if p.Mode == "both" {
		if err := j.Folders.get(x.ctx, agreedKey, &prior); err != nil {
			return "", err
		}
		if !slices.Equal(prior.Keys, cfg.Keys) {
			prior.Files = nil
		}
	}
	b, err := planSync(p, x.trees, free, prior.Files)
	if err != nil {
		return "", err
	}
	if expected != "" && b.digest != expected {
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
		return b.digest, nil
	}
	if err = x.check(); err != nil {
		return "", err
	}
	if err = x.apply(p, b); err != nil {
		return "", err
	}
	if p.Mode == "both" {
		if err = j.Folders.put(x.ctx, agreedKey, agreement{cfg.Keys, b.agreed}); err != nil {
			return "", err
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
	case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM), errors.Is(err, unix.EROFS):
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

func (j *SyncJobs) finish(ctx context.Context, a plans.Actor, action, digest string, err error) {
	j.mu.Lock()
	st := j.status
	st.ETA = 0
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
		st.Current = ""
		if st.Conflicts > 0 {
			level = notify.Warning
		}
	}
	if st.Phase == "ready" {
		j.cfg.Last = SyncStatus{Phase: "idle", Items: []SyncItem{}}
	} else {
		j.cfg.Last = st
	}
	if e := j.Folders.put(ctx, syncKey, j.cfg); e != nil {
		err = e
		st.Phase = "error"
		level = notify.Warning
		st.Message = "Status konnte nicht gespeichert werden."
	}
	j.Folders.Files.audit(ctx, a, "files.sync_"+action, err, map[string]any{"phase": st.Phase, "done": st.Done, "conflicts": st.Conflicts})
	if j.Folders.Notify != nil && (st.Phase == "error" || st.Phase == "done") {
		msg := st.Message
		if msg == "" {
			msg = fmt.Sprintf("Abgeschlossen. %d Dateien kopiert, %d Einträge entfernt, %d Konflikte.", st.Copies, st.Deletes, st.Conflicts)
		}
		j.Folders.Notify.Notify(ctx, level, "Dateisynchronisation", msg, "backup")
	}
	j.status = st
	j.cancel = nil
	j.pause = nil
	j.mu.Unlock()
}
