// Package vmbackup sichert virtuelle Maschinen täglich zu einer Uhrzeit in
// einen Ordner aus „Dateien“. Laufende Maschinen laufen dabei weiter.
package vmbackup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"oraos/internal/backup"
	"oraos/internal/notify"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
	"oraos/internal/vms"
)

const (
	keySettings = "vmbackup.schedule"
	keyStatus   = "vmbackup.status"
	maxVMs      = 64
	maxKeep     = 365
)

var timeRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// VMs ist der Teil des VM-Dienstes, den der Zeitplan braucht.
type VMs interface {
	List(ctx context.Context) (vms.Overview, error)
	BackupFolder(ctx context.Context, folder string, create bool) (string, error)
	Backup(ctx context.Context, a plans.Actor, id, dir string) (vms.BackupFile, error)
	PruneBackups(dir, latest string, keep int, skip func(file string) bool) error
}

type Notifier interface {
	Notify(ctx context.Context, level, title, msg, source string)
}

type Settings struct {
	Revision string   `json:"revision"`
	Enabled  bool     `json:"enabled"`
	Folder   string   `json:"folder"`
	Time     string   `json:"time"`
	Keep     int      `json:"keep"`
	VMs      []string `json:"vms"` // leer = alle
}

type stored struct {
	Settings
	Since int64 `json:"since,omitempty"` // Zeitfenster davor nicht nachholen
}

type status struct {
	Archived     map[string]string
	PlanRevision string
	Saved        []string
	LastSlot     int64  `json:"lastSlot"`
	LastRun      int64  `json:"lastRun"`
	LastError    string `json:"lastError,omitempty"`
}

type View struct {
	Archived     map[string]string `json:"-"`
	PlanRevision string            `json:"-"`
	Saved        []string          `json:"-"`
	Settings
	LastRun   int64  `json:"lastRun,omitempty"` // Beginn des letzten Laufs, Unix-Sekunden
	LastError string `json:"lastError,omitempty"`
	Running   bool   `json:"running,omitempty"`
}

type Scheduler struct {
	Store    *store.Store
	VMs      VMs
	Location func(context.Context) *time.Location
	Notify   Notifier
	Log      *slog.Logger
	Events   svc.Publisher
	Now      func() time.Time
	Retry    time.Duration // Abstand, wenn gerade eine andere VM-Aktion läuft
	// Checks nennt beschädigte Sicherungen, die das Aufräumen übergeht.
	Checks *backup.Checker

	mu      sync.Mutex
	running bool
	base    context.Context
	cfgMu   sync.Mutex
}

// Backups ist der Teil des VM-Dienstes, den die Prüfung der Sicherungen braucht.
type Backups interface {
	BackupFolder(ctx context.Context, folder string, create bool) (string, error)
	ListBackups(ctx context.Context, dir string) ([]vms.BackupInfo, error)
	CheckBackup(ctx context.Context, dir, file string) error
	TestRestore(ctx context.Context, dir, file string) error
}

// Source liefert der Prüfung die Sicherungen der virtuellen Maschinen.
func Source(b Backups, sched *Scheduler) backup.Source {
	return backup.Source{
		Kind: backup.KindVM,
		Folder: func(ctx context.Context) (string, error) {
			st, err := sched.settings(ctx)
			return st.Folder, err
		},
		Dir: func(ctx context.Context, folder string) (string, error) { return b.BackupFolder(ctx, folder, false) },
		List: func(ctx context.Context, dir string) ([]backup.Stored, error) {
			list, err := b.ListBackups(ctx, dir)
			out := make([]backup.Stored, 0, len(list))
			for _, v := range list {
				out = append(out, backup.Stored{File: v.File, Name: v.Name, Created: v.Created})
			}
			return out, err
		},
		Check:   b.CheckBackup,
		Restore: b.TestRestore,
	}
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Scheduler) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *Scheduler) location(ctx context.Context) *time.Location {
	if s.Location != nil {
		return s.Location(ctx)
	}
	return time.Local
}

func (s *Scheduler) read(ctx context.Context, key string, v any) error {
	raw, ok, err := s.Store.Setting(ctx, key)
	if err == nil && ok && raw != "" {
		err = json.Unmarshal([]byte(raw), v)
	}
	if err != nil {
		return svc.Internal("Der Zeitplan der VM-Sicherungen ist nicht lesbar.", err)
	}
	return nil
}

func (s *Scheduler) write(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, key, string(raw))
}

func (s *Scheduler) settings(ctx context.Context) (stored, error) {
	// 04:00: nach der Voreinstellung der App-Sicherungen.
	st := stored{Settings: Settings{Revision: svc.InitialPlanRevision, Time: "04:00", Keep: 7}}
	err := s.read(ctx, keySettings, &st)
	if st.VMs == nil {
		st.VMs = []string{}
	}
	return st, err
}

// Get liefert Einstellungen und Ergebnis des letzten Laufs.
func (s *Scheduler) Get(ctx context.Context) (View, error) {
	st, err := s.settings(ctx)
	if err != nil {
		return View{}, err
	}
	var last status
	if err := s.read(ctx, keyStatus, &last); err != nil {
		return View{}, err
	}
	return View{Settings: st.Settings, LastRun: last.LastRun, LastError: last.LastError, Running: s.Running(), Saved: last.Saved, Archived: last.Archived, PlanRevision: last.PlanRevision}, nil
}

// Save prüft und speichert den Zeitplan.
func (s *Scheduler) Save(ctx context.Context, a plans.Actor, in Settings) (View, error) {
	if !a.Admin {
		return View{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	in.Folder = strings.TrimSpace(in.Folder)
	switch {
	case !timeRe.MatchString(in.Time):
		return View{}, svc.Bad("invalid_time", "Bitte eine Uhrzeit im Format HH:MM angeben.")
	case in.Keep < 1 || in.Keep > maxKeep:
		return View{}, svc.Bad("invalid_keep", "Bitte 1 bis 365 Sicherungen je VM behalten.")
	case in.Enabled && in.Folder == "":
		return View{}, svc.Bad("no_folder", "Bitte einen Zielordner wählen.")
	case len(in.VMs) > maxVMs:
		return View{}, svc.Bad("invalid_input", "Es sind zu viele VMs ausgewählt.")
	}
	ids := slices.Clone(in.VMs)
	slices.Sort(ids)
	in.VMs = append([]string{}, slices.Compact(ids)...)
	for _, id := range in.VMs {
		if _, err := sysexec.VMUnit(id); err != nil {
			return View{}, svc.Bad("invalid_input", "Ungültige VM-Kennung.")
		}
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	old, err := s.settings(ctx)
	if err != nil {
		return View{}, err
	}
	// Auch bei abgezogener Platte muss sich der Zeitplan abschalten lassen.
	in.Revision, err = svc.NextPlanRevision(in.Revision, old.Revision)
	if err != nil {
		return View{}, err
	}
	if in.Folder != "" && (in.Enabled || in.Folder != old.Folder) {
		if _, err := s.VMs.BackupFolder(ctx, in.Folder, false); err != nil {
			return View{}, err
		}
	}
	next := stored{in, old.Since}
	if in.Enabled && (!old.Enabled || old.Time != in.Time) {
		next.Since = s.now().Unix()
	}
	if err := s.write(ctx, keySettings, next); err != nil {
		return View{}, svc.Internal("Der Zeitplan konnte nicht gespeichert werden.", err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "vmbackup.settings", "done", map[string]any{
		"enabled": in.Enabled, "folder": in.Folder, "time": in.Time, "keep": in.Keep, "vms": in.VMs})
	s.publish()
	return s.Get(ctx)
}

func (s *Scheduler) publish() { svc.Publish(s.Events, "backups", map[string]any{"vms": true}) }

// Run prüft jede Minute, ob eine Sicherung fällig ist, bis ctx endet.
func (s *Scheduler) Run(ctx context.Context) {
	s.mu.Lock()
	s.base = ctx
	s.mu.Unlock()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick sichert, wenn der tägliche Lauf fällig ist.
func (s *Scheduler) Tick(ctx context.Context) {
	st, err := s.settings(ctx)
	var last status
	if err == nil {
		err = s.read(ctx, keyStatus, &last)
	}
	if err != nil {
		s.log().Warn("Zeitplan der VM-Sicherungen", "err", err)
		return
	}
	if !st.Enabled || st.Folder == "" {
		return
	}
	due, slot := backup.Due(s.now(), st.Time, s.location(ctx), last.LastSlot, st.Since)
	if !due || !s.begin() {
		return
	}
	defer s.end()
	s.run(ctx, st.Settings, slot.Unix())
}

func (s *Scheduler) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return false
	}
	s.running = true
	return true
}

func (s *Scheduler) end() {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
	s.publish()
}

// Running meldet, ob gerade ein Lauf des Zeitplans aktiv ist.
func (s *Scheduler) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// RunNow startet einen Lauf im Hintergrund, auch bei ausgeschaltetem Zeitplan.
func (s *Scheduler) RunNow(ctx context.Context, a plans.Actor) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	st, err := s.settings(ctx)
	if err != nil {
		return err
	}
	if st.Folder == "" {
		return svc.Bad("no_folder", "Bitte zuerst einen Zielordner wählen und speichern.")
	}
	if h, err := s.VMs.List(ctx); err != nil {
		return err
	} else if !h.Available {
		return svc.Unavailable("vm_unavailable", h.Reason, nil)
	}
	if _, err := s.VMs.BackupFolder(ctx, st.Folder, true); err != nil {
		return err
	}
	if !s.begin() {
		return svc.Conflict("backup_running", "Es läuft schon eine Sicherung.")
	}
	// Erst jetzt lesen: Davor könnte noch ein geplanter Lauf geendet haben.
	var last status
	if err := s.read(ctx, keyStatus, &last); err != nil {
		s.end()
		return err
	}
	s.mu.Lock()
	base := s.base
	s.mu.Unlock()
	if base == nil {
		base = context.WithoutCancel(ctx)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "vmbackup.run", "started", map[string]any{"folder": st.Folder})
	go func() {
		defer s.end()
		s.run(base, st.Settings, last.LastSlot)
	}()
	return nil
}

// run sichert die gewählten VMs nacheinander und merkt sich das Ergebnis.
func (s *Scheduler) run(ctx context.Context, st Settings, slot int64) {
	s.publish()
	res := status{PlanRevision: st.Revision, LastSlot: slot, LastRun: s.now().Unix()}
	saved, failed := s.saveAll(ctx, st, &res)
	if ctx.Err() != nil {
		// oraOS wird beendet: Status unverändert lassen, damit der nächste
		// Start einen fälligen Lauf nachholt.
		return
	}
	res.LastError = summary(failed)
	if err := s.write(ctx, keyStatus, res); err != nil {
		s.log().Warn("Status der VM-Sicherung nicht gespeichert", "err", err)
	}
	if s.Notify != nil && len(failed) == 0 && saved > 0 && ctx.Err() == nil {
		s.Notify.Notify(ctx, notify.Info, "VM-Sicherung fertig", fmt.Sprintf("Gesicherte VMs: %d.", saved), "backup")
	}
	if len(failed) == 0 || s.Notify == nil {
		return
	}
	level, title := notify.Critical, "VM-Sicherung fehlgeschlagen"
	if saved > 0 {
		level, title = notify.Warning, "VM-Sicherung mit Fehlern"
	}
	s.Notify.Notify(ctx, level, title, res.LastError, "backup")
}

func (s *Scheduler) saveAll(ctx context.Context, st Settings, recorded *status) (saved int, failed []string) {
	dir, err := s.VMs.BackupFolder(ctx, st.Folder, true)
	if err != nil {
		return 0, []string{errText(err)}
	}
	h, err := s.VMs.List(ctx)
	if err != nil {
		return 0, []string{errText(err)}
	}
	if !h.Available {
		return 0, []string{h.Reason}
	}
	names := map[string]string{}
	ids := slices.Clone(st.VMs)
	for _, v := range h.Items {
		names[v.ID] = v.Name
		if len(st.VMs) == 0 {
			ids = append(ids, v.ID)
		}
	}
	if len(ids) == 0 {
		return 0, []string{"Es sind keine virtuellen Maschinen zum Sichern vorhanden."}
	}
	for _, id := range ids {
		name, ok := names[id]
		if !ok {
			failed = append(failed, "Die ausgewählte VM "+id+" gibt es nicht mehr.")
			continue
		}
		file, err := s.saveOne(ctx, id, dir)
		if err != nil {
			if ctx.Err() != nil {
				return saved, failed
			}
			failed = append(failed, "„"+name+"“: "+errText(err))
			continue
		}
		saved++
		recorded.Saved = append(recorded.Saved, id)
		if recorded.Archived == nil {
			recorded.Archived = make(map[string]string)
		}
		recorded.Archived[id] = file.File
		// Alte Sicherungen erst löschen, wenn die neue fertig geprüft ist.
		if err := s.VMs.PruneBackups(dir, file.File, st.Keep, s.Checks.Failed(ctx, backup.KindVM, st.Folder)); err != nil {
			s.log().Warn("Alte VM-Sicherungen nicht aufgeräumt", "id", id, "err", err)
			failed = append(failed, "„"+name+"“: Alte Sicherungen konnten nicht entfernt werden.")
		}
	}
	return saved, failed
}

// saveOne lässt einer laufenden VM-Erstellung Zeit für den ganzen Download.
func (s *Scheduler) saveOne(ctx context.Context, id, dir string) (vms.BackupFile, error) {
	const interval = 10 * time.Second
	wait := s.Retry
	if wait == 0 {
		wait = interval
	}
	for n := 0; ; n++ {
		file, err := s.VMs.Backup(ctx, backup.System, id, dir)
		var se *svc.Error
		if n >= int(vms.CreateTimeout/interval) || !errors.As(err, &se) || se.Code != "vm_busy" {
			return file, err
		}
		select {
		case <-ctx.Done():
			return vms.BackupFile{}, ctx.Err()
		case <-time.After(wait):
		}
	}
}

func summary(failed []string) string {
	const most = 5
	text := strings.Join(failed[:min(len(failed), most)], " ")
	if n := len(failed) - most; n > 0 {
		text += fmt.Sprintf(" Dazu %d weitere Fehler.", n)
	}
	return text
}

func errText(err error) string {
	var se *svc.Error
	if errors.As(err, &se) && se.Message != "" {
		return se.Message
	}
	return err.Error()
}
