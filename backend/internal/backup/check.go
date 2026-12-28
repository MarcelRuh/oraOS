package backup

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"oraos/internal/apps"
	"oraos/internal/backupcrypt"
	"oraos/internal/notify"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

const (
	keyChecks = "backup.checks"
	maxChecks = 5000

	KindApp = "app"
	KindVM  = "vm"

	// ModeCheck liest eine Sicherung vollständig und vergleicht die
	// Prüfsummen. ModeRestore stellt sie zusätzlich testweise wieder her.
	ModeCheck   = "check"
	ModeRestore = "restore"
)

// Stored ist eine Sicherung in einem Ordner.
type Stored struct {
	File    string // "<id>/<name>"
	Name    string
	Created time.Time
}

// Source liest eine Art von Sicherungen. Keine der Funktionen darf eine
// Sicherung, App oder VM verändern.
type Source struct {
	Kind string
	// Folder ist der Ordner des Zeitplans, leer = keiner eingestellt.
	Folder  func(ctx context.Context) (string, error)
	Dir     func(ctx context.Context, folder string) (string, error)
	List    func(ctx context.Context, dir string) ([]Stored, error)
	Check   func(ctx context.Context, dir, file string) error
	Boot    func(ctx context.Context, dir, file string) error
	Restore func(ctx context.Context, dir, file string) error
}

// AppStore ist der Teil des App-Dienstes, den die Prüfung braucht.
type AppStore interface {
	BackupFolder(ctx context.Context, sel string, create bool) (string, error)
	ListBackups(ctx context.Context, dir string) ([]apps.BackupInfo, error)
	CheckBackup(ctx context.Context, dir, file string) error
	TestRestore(ctx context.Context, dir, file string) error
}

// AppSource liefert die Sicherungen der Apps.
func AppSource(a AppStore, sched *Scheduler) Source {
	var boot func(context.Context, string, string) error
	if t, ok := a.(interface {
		TestBoot(context.Context, string, string) error
	}); ok {
		boot = t.TestBoot
	}
	return Source{
		Boot: boot, Kind: KindApp,
		Folder: func(ctx context.Context) (string, error) {
			st, err := sched.settings(ctx)
			return st.Folder, err
		},
		Dir: func(ctx context.Context, folder string) (string, error) { return a.BackupFolder(ctx, folder, false) },
		List: func(ctx context.Context, dir string) ([]Stored, error) {
			list, err := a.ListBackups(ctx, dir)
			out := make([]Stored, 0, len(list))
			for _, b := range list {
				out = append(out, Stored{File: b.File, Name: b.Name, Created: b.CreatedAt})
			}
			return out, err
		},
		Check:   a.CheckBackup,
		Restore: a.TestRestore,
	}
}

// Check ist das letzte Ergebnis für eine Sicherung.
type Check struct {
	RestoredAt int64  `json:"restoredAt,omitempty"`
	Boot       string `json:"boot,omitempty"`
	Kind       string `json:"kind"`
	Folder     string `json:"folder"`
	File       string `json:"file"`
	CheckedAt  int64  `json:"checkedAt"`
	Mode       string `json:"mode"`
	OK         bool   `json:"ok"`
	Code       string `json:"code,omitempty"`
	Error      string `json:"error,omitempty"`
	// Note: Die Sicherung ist in Ordnung, ließ sich aber nicht testweise
	// wiederherstellen, z. B. weil Platz fehlt.
	Note string `json:"note,omitempty"`
}

// CheckRun fasst den letzten Lauf über alle Sicherungen zusammen.
type CheckRun struct {
	At               int64  `json:"at"`
	Scheduled        bool   `json:"scheduled"`
	Checked          int    `json:"checked"`
	Failed           int    `json:"failed"`
	Restored         int    `json:"restored"`
	RestoreRequested bool   `json:"restoreRequested,omitempty"`
	Skipped          int    `json:"skipped,omitempty"`
	Error            string `json:"error,omitempty"`
}

// CheckProgress beschreibt die laufende Prüfung.
type CheckProgress struct {
	Kind   string `json:"kind"`
	Folder string `json:"folder"`
	File   string `json:"file"`
	Mode   string `json:"mode"`
	Done   int    `json:"done"`
	Total  int    `json:"total"`
}

// CheckView geht an die Oberfläche.
type CheckView struct {
	Running  bool           `json:"running"`
	Progress *CheckProgress `json:"progress"`
	NextRun  int64          `json:"nextRun"`
	Last     *CheckRun      `json:"last"`
	Checks   []Check        `json:"checks"`
}

// CheckRequest startet eine Prüfung. Ohne File werden alle Sicherungen in den
// Ordnern beider Zeitpläne geprüft.
type CheckRequest struct {
	Boot   bool   `json:"boot,omitempty"`
	Kind   string `json:"kind"`
	Folder string `json:"folder"`
	File   string `json:"file"`
	Mode   string `json:"mode"`
}

type checkState struct {
	Since    int64     `json:"since,omitempty"`
	LastSlot int64     `json:"lastSlot,omitempty"`
	Last     *CheckRun `json:"last,omitempty"`
	Checks   []Check   `json:"checks"`
}

// Protection liefert, wie oft und wann geprüft wird.
type Protection interface {
	Settings(ctx context.Context) (backupcrypt.Settings, error)
}

// Messenger verschickt Benachrichtigungen von oraOS.
type Messenger interface {
	Notify(ctx context.Context, level, title, msg, source string)
}

// Checker prüft gespeicherte Sicherungen auf Unversehrtheit. Es läuft immer
// nur eine Prüfung, und sie löscht oder verändert nie eine Sicherung.
type Checker struct {
	Store      *store.Store
	Protection Protection
	Sources    []Source
	Location   func(context.Context) *time.Location
	Busy       func() bool // laufende Sicherungen gehen vor
	Notify     Messenger
	Log        *slog.Logger
	Events     svc.Publisher
	Now        func() time.Time
	Retry      time.Duration // Abstand, wenn gerade eine andere VM-Aktion läuft

	mu       sync.Mutex // schützt die Felder darunter
	cancel   context.CancelFunc
	progress *CheckProgress
	base     context.Context
	stateMu  sync.Mutex // serialisiert Lesen/Schreiben der Ergebnisse
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Checker) log() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}

func (c *Checker) location(ctx context.Context) *time.Location {
	if c.Location != nil {
		return c.Location(ctx)
	}
	return time.Local
}

func (c *Checker) publish(running bool) {
	svc.Publish(c.Events, "backups", map[string]any{"checking": running})
}

func (c *Checker) state(ctx context.Context) (checkState, error) {
	st := checkState{}
	raw, ok, err := c.Store.Setting(ctx, keyChecks)
	if err == nil && ok && raw != "" {
		err = json.Unmarshal([]byte(raw), &st)
	}
	return st, err
}

func (c *Checker) change(ctx context.Context, f func(*checkState)) error {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	ctx = context.WithoutCancel(ctx)
	st, err := c.state(ctx)
	var bad *json.SyntaxError
	if err != nil && !errors.As(err, &bad) {
		return err
	}
	f(&st)
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return c.Store.SetSetting(ctx, keyChecks, string(raw))
}

// Failed meldet die Sicherungen eines Ordners, deren letzte Prüfung
// fehlgeschlagen ist. Das Aufräumen lässt sie liegen und zählt sie nicht mit.
// Sind die Ergebnisse nicht lesbar, gilt das für alle.
func (c *Checker) Failed(ctx context.Context, kind, folder string) func(file string) bool {
	if c == nil {
		return nil
	}
	st, err := c.state(ctx)
	if err != nil {
		c.log().Warn("Ergebnisse der Prüfung nicht lesbar", "err", err)
		return func(string) bool { return true }
	}
	failed := map[string]bool{}
	for _, r := range st.Checks {
		if r.Kind == kind && r.Folder == path.Clean(folder) && !r.OK {
			failed[r.File] = true
		}
	}
	return func(file string) bool { return failed[file] }
}

// Running meldet, ob gerade eine Prüfung läuft.
func (c *Checker) Running() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cancel != nil
}

// Get liefert Ergebnisse und Fortschritt.
func (c *Checker) Get(ctx context.Context) (CheckView, error) {
	cfg, err := c.Protection.Settings(ctx)
	if err != nil {
		return CheckView{}, svc.Internal("", err)
	}
	// A stopped run must never be reported with the previous snapshot.
	c.mu.Lock()
	defer c.mu.Unlock()
	st, err := c.state(ctx)
	if err != nil {
		return CheckView{}, svc.Internal("Die Ergebnisse der Prüfung sind nicht lesbar.", err)
	}
	v := CheckView{Last: st.Last, Checks: st.Checks}
	if v.Checks == nil {
		v.Checks = []Check{}
	}
	if cfg.CheckDays > 0 {
		v.NextRun = c.next(ctx, cfg, st).Unix()
	}

	v.Running = c.cancel != nil
	if c.progress != nil {
		p := *c.progress
		v.Progress = &p
	}
	return v, nil
}

// due meldet, ob der regelmäßige Lauf fällig ist.
func (c *Checker) due(ctx context.Context, cfg backupcrypt.Settings, st checkState) (bool, time.Time) {
	now := c.now()
	due, t := Due(now, cfg.CheckTime, c.location(ctx), st.LastSlot, st.Since)
	if due && st.LastSlot > 0 && st.LastSlot <= now.Unix() {
		due = t.AddDate(0, 0, -cfg.CheckDays).Unix() >= st.LastSlot
	}
	return due, t
}

func (c *Checker) next(ctx context.Context, cfg backupcrypt.Settings, st checkState) time.Time {
	now := c.now()
	if due, _ := c.due(ctx, cfg, st); due {
		return now
	}
	t := Next(now, cfg.CheckTime, c.location(ctx), st.LastSlot, st.Since)
	if st.LastSlot > 0 && st.LastSlot <= now.Unix() {
		for i := 0; i < cfg.CheckDays && t.AddDate(0, 0, -cfg.CheckDays).Unix() < st.LastSlot; i++ {
			t = t.AddDate(0, 0, 1)
		}
	}
	return t
}

// Run prüft jede Minute, ob ein Lauf fällig ist, bis ctx endet.
func (c *Checker) Run(ctx context.Context) {
	c.mu.Lock()
	c.base = ctx
	c.mu.Unlock()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		c.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick startet den Lauf, wenn er fällig ist.
func (c *Checker) Tick(ctx context.Context) {
	cfg, err := c.Protection.Settings(ctx)
	if err != nil || cfg.CheckDays == 0 {
		return
	}
	st, err := c.state(ctx)
	if err != nil {
		c.log().Warn("Ergebnisse der Prüfung nicht lesbar", "err", err)
		return
	}
	if st.Since == 0 {
		// Nach der Einrichtung oder einem Update nicht sofort loslegen.
		if err := c.change(ctx, func(st *checkState) { st.Since = c.now().Unix() }); err != nil {
			c.log().Warn("Beginn der Prüfungen nicht gespeichert", "err", err)
		}
		return
	}
	due, t := c.due(ctx, cfg, st)
	if !due || (c.Busy != nil && c.Busy()) {
		return
	}
	run, ok := c.begin(ctx)
	if !ok {
		return
	}
	defer c.end()
	c.allWithBoot(run, cfg.CheckRestore, true, t.Unix(), cfg.CheckBoot)
}

func (c *Checker) begin(ctx context.Context) (context.Context, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		return nil, false
	}
	ctx, c.cancel = context.WithCancel(ctx)
	return ctx, true
}

func (c *Checker) end() {
	c.mu.Lock()
	c.cancel()
	c.cancel, c.progress = nil, nil
	c.mu.Unlock()
	c.publish(false)
}

// Stop bricht die laufende Prüfung ab.
func (c *Checker) Stop(ctx context.Context, a plans.Actor) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel == nil {
		return svc.Conflict("check_not_running", "Es läuft gerade keine Prüfung.")
	}
	c.cancel()
	_ = svc.Audit(ctx, c.Store, c.log(), a, "backup.check", "stopped", nil)
	return nil
}

func (c *Checker) source(kind string) (Source, bool) {
	i := slices.IndexFunc(c.Sources, func(s Source) bool { return s.Kind == kind })
	if i < 0 {
		return Source{}, false
	}
	return c.Sources[i], true
}

// Start prüft eine Sicherung oder alle im Hintergrund.
func (c *Checker) Start(ctx context.Context, a plans.Actor, in CheckRequest) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if in.Mode != ModeCheck && in.Mode != ModeRestore {
		return svc.Bad("invalid_input", "Bitte Prüfung oder Testwiederherstellung wählen.")
	}
	if in.Boot && (in.Mode != ModeRestore || in.Kind == KindVM) {
		return svc.Bad("invalid_input", "Der Starttest erfordert eine App-Testwiederherstellung.")
	}
	var task func(context.Context)
	if in.File == "" {
		if in.Kind != "" || in.Folder != "" {
			return svc.Bad("invalid_input", "Bitte eine Sicherung angeben.")
		}
		task = func(ctx context.Context) { c.allWithBoot(ctx, in.Mode == ModeRestore, false, 0, in.Boot) }
	} else {
		src, ok := c.source(in.Kind)
		if !ok {
			return svc.Bad("invalid_input", "Diese Art von Sicherung gibt es nicht.")
		}
		dir, err := src.Dir(ctx, in.Folder)
		if err != nil {
			return err
		}
		list, err := src.List(ctx, dir)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(list, func(b Stored) bool { return b.File == in.File }) {
			return svc.NotFound("backup_not_found", "Diese Sicherung gibt es nicht mehr.")
		}
		j := checkJob{boot: in.Boot, src: src, dir: dir, folder: path.Clean(in.Folder), Stored: Stored{File: in.File}, restore: in.Mode == ModeRestore}
		task = func(ctx context.Context) {
			c.step(j, 0, 1)
			if _, err := c.one(ctx, j); err != nil {
				c.log().Warn("Prüfung nicht beendet", "file", j.File, "err", err)
			}
		}
	}
	c.mu.Lock()
	base := c.base
	c.mu.Unlock()
	if base == nil {
		base = context.Background()
	}
	run, ok := c.begin(base)
	if !ok {
		return svc.Conflict("check_running", "Es läuft schon eine Prüfung. Bitte warten, bis sie fertig ist.")
	}
	c.publish(true)
	_ = svc.Audit(ctx, c.Store, c.log(), a, "backup.check", "started", map[string]any{"kind": in.Kind, "file": in.File, "mode": in.Mode})
	go func() {
		defer c.end()
		task(run)
	}()
	return nil
}

// checkJob ist eine Sicherung, die geprüft werden soll.
type checkJob struct {
	Stored
	src         Source
	dir, folder string
	boot        bool
	restore     bool
}

func (c *Checker) step(j checkJob, done, total int) {
	mode := ModeCheck
	if j.restore {
		mode = ModeRestore
	}
	c.mu.Lock()
	c.progress = &CheckProgress{Kind: j.src.Kind, Folder: j.folder, File: j.File, Mode: mode, Done: done, Total: total}
	c.mu.Unlock()
	c.publish(true)
}

// untestable sind Gründe, aus denen nur die Testwiederherstellung nicht geht.
// Über die Sicherung selbst sagen sie nichts aus.
var untestable = []string{
	"restore_test_no_space", "vm_busy", "vm_unavailable", "vm_size", "no_pool", "pool_offline",
	"app_not_in_catalog", "invalid_target",
}

func errCode(err error) string {
	var se *svc.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}

// one prüft eine Sicherung und speichert das Ergebnis. Der Fehler sagt nur,
// dass es kein Ergebnis gibt: abgebrochen, inzwischen gelöscht oder nicht
// gespeichert.
func (c *Checker) one(ctx context.Context, j checkJob) (Check, error) {
	r := Check{Kind: j.src.Kind, Folder: j.folder, File: j.File, Mode: ModeCheck}
	var err error
	if j.restore {
		fn := j.src.Restore
		if j.boot && j.src.Boot != nil {
			fn = j.src.Boot
		}
		err = c.patient(ctx, func() error { return fn(ctx, j.dir, j.File) })
		if j.boot {
			switch errCode(err) {
			case "trial_unsupported", "trial_unavailable", "trial_failed":
				r.Boot = "skipped"
				if errCode(err) == "trial_failed" {
					r.Boot = "failed"
				}
				r.Note = errText(err)
				err = nil
			default:
				if err == nil && j.src.Boot != nil {
					r.Boot = "passed"
				} else {
					r.Boot = "skipped"
				}
			}
		}
		if err != nil && ctx.Err() == nil && slices.Contains(untestable, errCode(err)) {
			r.Note = errText(err)
		} else {
			r.Mode = ModeRestore
		}
	}
	if r.Mode == ModeCheck {
		err = j.src.Check(ctx, j.dir, j.File)
	}
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if errCode(err) == "backup_not_found" {
		return r, err
	}
	r.OK, r.CheckedAt = err == nil, c.now().Unix()
	if err != nil {
		r.Code, r.Error = errCode(err), errText(err)
		c.log().Warn("Sicherung hat die Prüfung nicht bestanden", "kind", r.Kind, "file", r.File, "mode", r.Mode, "err", err)
	}
	if r.Mode == ModeRestore && r.OK {
		r.RestoredAt = r.CheckedAt
	}
	return r, c.change(ctx, func(st *checkState) {
		for _, o := range st.Checks {
			if o.Kind == r.Kind && o.Folder == r.Folder && o.File == r.File && r.RestoredAt == 0 {
				r.RestoredAt = o.RestoredAt
			}
		}
		st.Checks = slices.DeleteFunc(st.Checks, func(o Check) bool {
			return o.Kind == r.Kind && o.Folder == r.Folder && o.File == r.File
		})
		st.Checks = append(st.Checks, r)
		if n := len(st.Checks) - maxChecks; n > 0 {
			st.Checks = st.Checks[n:]
		}
	})
}

// patient wartet, solange gerade eine andere VM-Aktion läuft.
func (c *Checker) patient(ctx context.Context, f func() error) error {
	wait := cmp.Or(c.Retry, 10*time.Second)
	for i := 0; ; i++ {
		err := f()
		if errCode(err) != "vm_busy" || i == 60 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// jobs sammelt alle Sicherungen in den Ordnern der Zeitpläne. Mit restore wird
// die neueste jeder App und VM zusätzlich testweise wiederhergestellt.
func (c *Checker) jobs(ctx context.Context, restore bool) (jobs []checkJob, failed []string) {
	for _, src := range c.Sources {
		folder, err := src.Folder(ctx)
		if err == nil && folder == "" {
			continue
		}
		folder = path.Clean(folder)
		var dir string
		if err == nil {
			dir, err = src.Dir(ctx, folder)
		}
		var list []Stored
		if err == nil {
			list, err = src.List(ctx, dir)
		}
		if err != nil {
			// Ein Ordner, in dem noch nie etwas lag, ist kein Fehler.
			var se *svc.Error
			if !errors.As(err, &se) || se.Status != http.StatusNotFound || c.known(ctx, src.Kind, folder) {
				failed = append(failed, folder+": "+errText(err))
			}
			continue
		}
		slices.SortStableFunc(list, func(a, b Stored) int { return b.Created.Compare(a.Created) })
		seen := map[string]bool{}
		for _, b := range list {
			id, _, _ := strings.Cut(b.File, "/")
			jobs = append(jobs, checkJob{Stored: b, src: src, dir: dir, folder: folder, restore: restore && !seen[id]})
			seen[id] = true
		}
		// Ergebnisse gelöschter Sicherungen vergessen. Ist der Ordner leer,
		// fehlt vielleicht nur das Laufwerk.
		if len(list) == 0 {
			continue
		}
		err = c.change(ctx, func(st *checkState) {
			st.Checks = slices.DeleteFunc(st.Checks, func(o Check) bool {
				return o.Kind == src.Kind && o.Folder == folder &&
					!slices.ContainsFunc(list, func(b Stored) bool { return b.File == o.File })
			})
		})
		if err != nil {
			c.log().Warn("Ergebnisse der Prüfung nicht aufgeräumt", "err", err)
		}
	}
	return jobs, failed
}

// known meldet, ob in diesem Ordner schon einmal etwas geprüft wurde.
func (c *Checker) known(ctx context.Context, kind, folder string) bool {
	st, err := c.state(ctx)
	return err != nil || slices.ContainsFunc(st.Checks, func(o Check) bool { return o.Kind == kind && o.Folder == folder })
}

// all prüft alle Sicherungen nacheinander. slot 0 = von Hand gestartet.
func (c *Checker) all(ctx context.Context, restore, scheduled bool, slot int64) {
	c.allWithBoot(ctx, restore, scheduled, slot, false)
}
func (c *Checker) allWithBoot(ctx context.Context, restore, scheduled bool, slot int64, boot bool) {
	c.publish(true)
	res := CheckRun{At: c.now().Unix(), Scheduled: scheduled, RestoreRequested: restore}
	jobs, problems := c.jobs(ctx, restore)
	var bad, notes []string
	for i, j := range jobs {
		if ctx.Err() != nil {
			break
		}
		j.boot = boot && j.restore && j.src.Kind == KindApp
		c.step(j, i, len(jobs))
		r, err := c.one(ctx, j)
		if err != nil {
			if ctx.Err() == nil && errCode(err) != "backup_not_found" {
				problems = append(problems, j.File+": "+errText(err))
			}
			continue
		}
		res.Checked++
		if r.OK && r.Mode == ModeRestore && (r.Boot == "failed" || r.Boot == "skipped") {
			res.Skipped++
			notes = append(notes, fmt.Sprintf("%s: %s", j.File, r.Note))
		}
		switch {
		case !r.OK:
			res.Failed++
			bad = append(bad, fmt.Sprintf("%s (%s): %s", cmp.Or(j.Name, j.File), j.File, r.Error))
		case r.Mode == ModeRestore:
			res.Restored++
		case r.Note != "":
			res.Skipped++
			notes = append(notes, fmt.Sprintf("%s: %s", cmp.Or(j.Name, j.File), r.Note))
		}
	}
	if err := ctx.Err(); err != nil {
		c.mu.Lock()
		base := c.base
		c.mu.Unlock()
		if base != nil && base.Err() != nil {
			return // oraOS wird beendet: der nächste Start holt den Lauf nach
		}
		problems = append(problems, "Die Prüfung wurde abgebrochen.")
	}
	res.Error = shorten(problems)
	err := c.change(ctx, func(st *checkState) {
		st.Last = &res
		if slot > 0 {
			st.LastSlot = slot
		}
	})
	if err != nil {
		c.log().Warn("Ergebnis der Prüfung nicht gespeichert", "err", err)
	}
	if c.Notify == nil || ctx.Err() != nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if len(bad) > 0 {
		c.Notify.Notify(ctx, notify.Critical, "Sicherung hat die Prüfung nicht bestanden",
			fmt.Sprintf("%d von %d Sicherungen: %s Es wurde nichts gelöscht. Bitte bald neu sichern.", res.Failed, res.Checked, shorten(bad)), "backup")
	}
	if len(problems) > 0 {
		c.Notify.Notify(ctx, notify.Warning, "Sicherungen nicht vollständig geprüft", res.Error, "backup")
	}
	if len(notes) > 0 {
		c.Notify.Notify(ctx, notify.Warning, "Testwiederherstellung nicht möglich", shorten(notes), "backup")
	}
}

// shorten begrenzt eine Aufzählung für Meldungen.
func shorten(list []string) string {
	const most = 5
	if len(list) > most {
		list = append(slices.Clone(list[:most]), fmt.Sprintf("und %d weitere.", len(list)-most))
	}
	return strings.Join(list, " ")
}
