// Package backup sichert Apps nach Zeitplan (täglich zu einer Uhrzeit) in
// einen Ordner aus „Dateien“ und meldet das Ergebnis auf Wunsch an Discord.
package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/apps"
	"oraos/internal/notify"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

const (
	keySettings = "backup.schedule"
	keyStatus   = "backup.status"

	DiscordAlways = "always"
	DiscordErrors = "errors"
	DiscordOff    = "off"

	maxApps = 200
	maxKeep = 365
)

var timeRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Apps ist der Teil des App-Dienstes, den der Zeitplan braucht.
type Apps interface {
	BackupFolder(ctx context.Context, sel string, create bool) (string, error)
	BackupApp(ctx context.Context, a plans.Actor, id, dest string, stop bool) (apps.BackupResult, error)
	Location(ctx context.Context) *time.Location
}

// Notifier verschlüsselt Geheimnisse und verschickt Meldungen.
type Notifier interface {
	Notify(ctx context.Context, level, title, msg, source string)
	Seal(plain string) (string, error)
	Open(sealed string) (string, error)
	SendDiscord(ctx context.Context, webhook, level, title, text string, fields []notify.DiscordField) error
}

// Settings ist der gespeicherte Zeitplan. Webhook ist verschlüsselt und
// verlässt den Server nie.
type Settings struct {
	Revision       string   `json:"revision"`
	ProtectUpdates bool     `json:"protectUpdates"`
	Enabled        bool     `json:"enabled"`
	Folder         string   `json:"folder"`
	Time           string   `json:"time"`
	Keep           int      `json:"keep"`
	Stop           bool     `json:"stop"`
	Apps           []string `json:"apps"`
	Discord        string   `json:"discord"`
	Webhook        string   `json:"webhook,omitempty"`
	// Since: Zeitpunkt (Unix) des Einschaltens. Zeitfenster davor werden
	// nicht nachgeholt.
	Since int64 `json:"since,omitempty"`
}

// Item ist das Ergebnis einer App in einem Lauf.
type Item struct {
	App   string `json:"app"`
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	File  string `json:"file,omitempty"`
	Size  int64  `json:"size,omitempty"`
	Error string `json:"error,omitempty"`
}

// Status beschreibt den letzten Lauf.
type Status struct {
	PlanRevision string `json:"planRevision,omitempty"`
	LastRun      int64  `json:"lastRun"`
	LastSlot     int64  `json:"lastSlot"`
	Scheduled    bool   `json:"scheduled"`
	OK           int    `json:"ok"`
	Failed       int    `json:"failed"`
	Pruned       int    `json:"pruned"`
	Error        string `json:"error,omitempty"`
	Items        []Item `json:"items"`
}

// View geht an die Oberfläche (ohne Webhook-Adresse).
type View struct {
	Revision       string   `json:"revision"`
	ProtectUpdates bool     `json:"protectUpdates"`
	Enabled        bool     `json:"enabled"`
	Folder         string   `json:"folder"`
	Time           string   `json:"time"`
	Keep           int      `json:"keep"`
	Stop           bool     `json:"stop"`
	Apps           []string `json:"apps"`
	Discord        string   `json:"discord"`
	HasWebhook     bool     `json:"hasWebhook"`
	Timezone       string   `json:"timezone"`
	NextRun        int64    `json:"nextRun"`
	Running        bool     `json:"running"`
	Last           *Status  `json:"last"`
}

// Update ändert den Zeitplan. Webhook nil = unverändert, "" = entfernen.
type Update struct {
	Revision       string   `json:"revision"`
	ProtectUpdates *bool    `json:"protectUpdates"`
	Enabled        bool     `json:"enabled"`
	Folder         string   `json:"folder"`
	Time           string   `json:"time"`
	Keep           int      `json:"keep"`
	Stop           bool     `json:"stop"`
	Apps           []string `json:"apps"`
	Discord        string   `json:"discord"`
	Webhook        *string  `json:"webhook"`
}

// Scheduler führt den Sicherungsplan aus.
type Scheduler struct {
	Store  *store.Store
	Apps   Apps
	Notify Notifier
	Log    *slog.Logger
	Events svc.Publisher
	Now    func() time.Time
	// Checks nennt beschädigte Sicherungen, die das Aufräumen übergeht.
	Checks *Checker

	mu      sync.Mutex // schützt running und base
	running bool
	base    context.Context
	cfgMu   sync.Mutex // serialisiert Lesen/Schreiben der Einstellungen
}

// System ist der Auftraggeber geplanter Sicherungen.
var System = plans.Actor{UserName: "system", IP: "-", Admin: true}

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

func defaults() Settings {
	return Settings{Revision: svc.InitialPlanRevision, Time: "03:00", Keep: 7, Stop: true, Discord: DiscordAlways}
}

func (s *Scheduler) settings(ctx context.Context) (Settings, error) {
	st := defaults()
	raw, ok, err := s.Store.Setting(ctx, keySettings)
	if err != nil {
		return st, err
	}
	if ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return defaults(), nil
		}
	}
	if !timeRe.MatchString(st.Time) {
		st.Time = "03:00"
	}
	if st.Keep < 1 || st.Keep > maxKeep {
		st.Keep = 7
	}
	switch st.Discord {
	case DiscordAlways, DiscordErrors, DiscordOff:
	default:
		st.Discord = DiscordAlways
	}
	return st, nil
}

func (s *Scheduler) status(ctx context.Context) *Status {
	raw, ok, err := s.Store.Setting(ctx, keyStatus)
	if err != nil || !ok || raw == "" {
		return nil
	}
	var st Status
	if json.Unmarshal([]byte(raw), &st) != nil {
		return nil
	}
	return &st
}

// slot liefert das heutige Zeitfenster in loc.
func slot(now time.Time, hhmm string, loc *time.Location) time.Time {
	h, _ := strconv.Atoi(hhmm[:2])
	m, _ := strconv.Atoi(hhmm[3:])
	n := now.In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), h, m, 0, 0, loc)
}

// Due meldet, ob der tägliche Lauf fällig ist: das heutige Zeitfenster ist
// erreicht und weder seit dem Einschalten noch seit dem letzten Lauf vorbei.
func Due(now time.Time, hhmm string, loc *time.Location, lastSlot, since int64) (bool, time.Time) {
	t := slot(now, hhmm, loc)
	if now.Before(t) {
		return false, t
	}
	// Nach einer Uhrkorrektur dürfen Zeitstempel in der Zukunft den
	// heutigen Lauf nicht verhindern.
	if (lastSlot >= t.Unix() && lastSlot <= now.Unix()) || (since > t.Unix() && since <= now.Unix()) {
		return false, t
	}
	return true, t
}

// Next liefert den nächsten geplanten Lauf.
func Next(now time.Time, hhmm string, loc *time.Location, lastSlot, since int64) time.Time {
	due, t := Due(now, hhmm, loc, lastSlot, since)
	if due {
		return now
	}
	if now.Before(t) {
		return t
	}
	n := t.In(loc)
	return time.Date(n.Year(), n.Month(), n.Day()+1, n.Hour(), n.Minute(), 0, 0, loc)
}

// Run prüft jede Minute, ob eine Sicherung fällig ist, bis ctx endet.
func (s *Scheduler) Run(ctx context.Context) {
	s.mu.Lock()
	s.base = ctx
	s.mu.Unlock()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	s.Tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Tick(ctx)
		}
	}
}

// Tick startet den Lauf, wenn er fällig ist.
func (s *Scheduler) Tick(ctx context.Context) {
	st, err := s.settings(ctx)
	if err != nil || !st.Enabled || st.Folder == "" {
		return
	}
	var lastSlot int64
	if last := s.status(ctx); last != nil {
		lastSlot = last.LastSlot
	}
	due, t := Due(s.now(), st.Time, s.Apps.Location(ctx), lastSlot, st.Since)
	if !due || !s.begin() {
		return
	}
	defer s.end()
	s.run(ctx, st, t.Unix(), true)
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
	svc.Publish(s.Events, "backups", map[string]any{"running": false})
}

// Running meldet, ob gerade gesichert wird.
func (s *Scheduler) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// RunNow startet sofort einen Lauf im Hintergrund.
func (s *Scheduler) RunNow(ctx context.Context, a plans.Actor) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	st, err := s.settings(ctx)
	if err != nil {
		return svc.Internal("", err)
	}
	if st.Folder == "" {
		return svc.Bad("no_folder", "Bitte zuerst einen Zielordner wählen und speichern.")
	}
	if _, err := s.Apps.BackupFolder(ctx, st.Folder, true); err != nil {
		return err
	}
	if !s.begin() {
		return svc.Conflict("backup_running", "Es läuft schon eine Sicherung.")
	}
	s.mu.Lock()
	base := s.base
	s.mu.Unlock()
	if base == nil {
		base = context.Background()
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "backup.run", "started", map[string]any{"folder": st.Folder})
	go func() {
		defer s.end()
		var lastSlot int64
		if last := s.status(base); last != nil {
			lastSlot = last.LastSlot
		}
		s.run(base, st, lastSlot, false)
	}()
	return nil
}

// run sichert alle gewählten Apps nacheinander.
func (s *Scheduler) run(ctx context.Context, st Settings, slotUnix int64, scheduled bool) {
	svc.Publish(s.Events, "backups", map[string]any{"running": true})
	started := s.now()
	res := Status{PlanRevision: st.Revision, LastRun: started.Unix(), LastSlot: slotUnix, Scheduled: scheduled, Items: []Item{}}
	var prevSlot int64
	if last := s.status(ctx); last != nil {
		prevSlot = last.LastSlot
	}
	defer func() {
		// Beim Beenden von oraOS abgebrochen: Der nächste Start holt den Lauf nach.
		if ctx.Err() != nil && (res.Failed > 0 || res.Error != "") {
			res.LastSlot = prevSlot
		}
		raw, _ := json.Marshal(res)
		if err := s.Store.SetSetting(context.WithoutCancel(ctx), keyStatus, string(raw)); err != nil {
			s.log().Warn("Status der Sicherung nicht gespeichert", "err", err)
		}
	}()

	dir, err := s.Apps.BackupFolder(ctx, st.Folder, true)
	var list []store.App
	if err == nil {
		list, err = s.selected(ctx, st.Apps)
	}
	if err != nil {
		res.Error = errText(err)
		s.report(ctx, st, res, started)
		return
	}
	for _, app := range list {
		if ctx.Err() != nil {
			res.Items = append(res.Items, Item{App: app.ID, Name: app.Name, Error: "abgebrochen (oraOS wird beendet)"})
			res.Failed++
			continue
		}
		r, err := s.Apps.BackupApp(ctx, System, app.ID, dir, st.Stop)
		if err != nil {
			res.Items = append(res.Items, Item{App: app.ID, Name: app.Name, Error: errText(err)})
			res.Failed++
			continue
		}
		n, err := apps.PruneBackups(dir, r, st.Keep, s.now(), s.Checks.Failed(ctx, KindApp, st.Folder))
		res.Pruned += n
		if errors.Is(err, apps.ErrBackupChanged) {
			res.Items = append(res.Items, Item{App: app.ID, Name: app.Name, Error: apps.ErrBackupChanged.Error()})
			res.Failed++
			continue
		}
		res.Items = append(res.Items, Item{App: app.ID, Name: app.Name, OK: true, File: r.File, Size: r.Size})
		res.OK++
		if err != nil {
			s.log().Warn("Alte Sicherungen nicht aufgeräumt", "app", app.ID, "err", err)
		}
	}
	if len(list) == 0 {
		res.Error = "Keine App zum Sichern gefunden."
	}
	s.report(ctx, st, res, started)
}

// selected liefert die zu sichernden Apps (leere Auswahl = alle).
func (s *Scheduler) selected(ctx context.Context, ids []string) ([]store.App, error) {
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return all, nil
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []store.App
	for _, a := range all {
		if want[a.ID] {
			out = append(out, a)
		}
	}
	return out, nil
}

func errText(err error) string {
	var se *svc.Error
	if errors.As(err, &se) && se.Message != "" {
		return se.Message
	}
	return err.Error()
}

// report meldet das Ergebnis an Discord und bei Fehlern an die
// Benachrichtigungen von oraOS.
func (s *Scheduler) report(ctx context.Context, st Settings, res Status, started time.Time) {
	failed := res.Failed > 0 || res.Error != ""
	if !failed && (ctx.Err() != nil || res.OK == 0) {
		return
	}
	ctx = context.WithoutCancel(ctx)
	level, title := notify.Info, "Sicherung fertig"
	switch {
	case res.Error != "" || (res.OK == 0 && res.Failed > 0):
		level, title = notify.Critical, "Sicherung fehlgeschlagen"
	case res.Failed > 0:
		level, title = notify.Warning, "Sicherung mit Fehlern"
	}
	var b strings.Builder
	if res.Error != "" {
		b.WriteString(res.Error)
	} else {
		fmt.Fprintf(&b, "%d von %d Apps gesichert nach %s.", res.OK, res.OK+res.Failed, st.Folder)
		if res.Pruned > 0 {
			fmt.Fprintf(&b, " %d alte Sicherungen entfernt.", res.Pruned)
		}
	}
	if d := s.now().Sub(started).Round(time.Second); d > 0 {
		fmt.Fprintf(&b, " Dauer: %s.", d)
	}
	text := b.String()

	if failed && s.Notify != nil {
		var names []string
		for _, it := range res.Items {
			if !it.OK {
				names = append(names, it.Name+": "+it.Error)
			}
		}
		msg := text
		if len(names) > 0 {
			msg += " " + strings.Join(names, "; ")
		}
		s.Notify.Notify(ctx, level, title, msg, "backup")
	} else if !failed && s.Notify != nil {
		s.Notify.Notify(ctx, notify.Info, "App-Sicherung fertig", fmt.Sprintf("Gesicherte Apps: %d.", res.OK), "backup")
	}
	if st.Webhook == "" || st.Discord == DiscordOff || (st.Discord == DiscordErrors && !failed) || s.Notify == nil {
		return
	}
	hook, err := s.Notify.Open(st.Webhook)
	if err != nil || hook == "" {
		s.log().Warn("Discord-Webhook nicht lesbar", "err", err)
		return
	}
	fields := make([]notify.DiscordField, 0, len(res.Items))
	for i, it := range res.Items {
		if i == 24 && len(res.Items) > 25 {
			fields = append(fields, notify.DiscordField{Name: "…", Value: fmt.Sprintf("und %d weitere", len(res.Items)-24)})
			break
		}
		v := "✅ " + Size(it.Size)
		if !it.OK {
			v = "❌ " + it.Error
		}
		fields = append(fields, notify.DiscordField{Name: it.Name, Value: v, Inline: it.OK})
	}
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.Notify.SendDiscord(sctx, hook, level, title, text, fields); err != nil {
		s.log().Warn("Discord-Meldung nicht gesendet", "err", err)
	}
}

// Size formatiert Bytes lesbar.
func Size(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	v := strconv.FormatFloat(float64(n)/float64(div), 'f', 1, 64)
	return strings.Replace(v, ".", ",", 1) + " " + string("KMGTP"[exp]) + "B"
}

// Get liefert den Zeitplan für die Oberfläche.
func (s *Scheduler) Get(ctx context.Context) (View, error) {
	st, err := s.settings(ctx)
	if err != nil {
		return View{}, svc.Internal("", err)
	}
	last := s.status(ctx)
	loc := s.Apps.Location(ctx)
	v := View{Revision: st.Revision, ProtectUpdates: st.ProtectUpdates, Enabled: st.Enabled, Folder: st.Folder, Time: st.Time, Keep: st.Keep, Stop: st.Stop,
		Apps: st.Apps, Discord: st.Discord, HasWebhook: st.Webhook != "", Timezone: loc.String(),
		Running: s.Running(), Last: last}
	if v.Apps == nil {
		v.Apps = []string{}
	}
	if st.Enabled && st.Folder != "" {
		var lastSlot int64
		if last != nil {
			lastSlot = last.LastSlot
		}
		v.NextRun = Next(s.now(), st.Time, loc, lastSlot, st.Since).Unix()
	}
	return v, nil
}

// UpdateFolder liest den Schutz unabhängig von Aktivierung und App-Auswahl
// des Zeitplans. Lesefehler dürfen den Schutz nicht stillschweigend abschalten.
func (s *Scheduler) UpdateFolder(ctx context.Context) (string, error) {
	raw, ok, err := s.Store.Setting(ctx, keySettings)
	if err != nil || !ok {
		return "", err
	}
	var st Settings
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return "", err
	}
	if !st.ProtectUpdates {
		return "", nil
	}
	if st.Folder == "" {
		return "", svc.Bad("no_folder", "Bitte einen Zielordner für den Update-Schutz wählen.")
	}
	return st.Folder, nil
}

// Save prüft und speichert den Zeitplan.
func (s *Scheduler) Save(ctx context.Context, a plans.Actor, u Update) (View, error) {
	if !a.Admin {
		return View{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	old, err := s.settings(ctx)
	if err != nil {
		return View{}, svc.Internal("", err)
	}
	revision, err := svc.NextPlanRevision(u.Revision, old.Revision)
	if err != nil {
		return View{}, err
	}
	u.Folder = strings.TrimSpace(u.Folder)
	if !timeRe.MatchString(u.Time) {
		return View{}, svc.Bad("invalid_time", "Bitte eine Uhrzeit im Format HH:MM angeben.")
	}
	if u.Keep < 1 || u.Keep > maxKeep {
		return View{}, svc.Bad("invalid_keep", fmt.Sprintf("Bitte zwischen 1 und %d Sicherungen pro App behalten.", maxKeep))
	}
	switch u.Discord {
	case "":
		u.Discord = DiscordAlways
	case DiscordAlways, DiscordErrors, DiscordOff:
	default:
		return View{}, svc.Bad("invalid_input", "Unbekannte Einstellung für Discord.")
	}
	if len(u.Apps) > maxApps {
		return View{}, svc.Bad("invalid_input", "Zu viele Apps ausgewählt.")
	}
	ids := make([]string, 0, len(u.Apps))
	seen := map[string]bool{}
	for _, id := range u.Apps {
		if !apps.ValidAppID(id) {
			return View{}, svc.Bad("invalid_input", "Unbekannte App in der Auswahl.")
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	protect := old.ProtectUpdates
	if u.ProtectUpdates != nil {
		protect = *u.ProtectUpdates
	}
	if (u.Enabled || protect) && u.Folder == "" {
		return View{}, svc.Bad("no_folder", "Bitte einen Zielordner wählen.")
	}
	// Ein abgezogenes Ziel darf das Abschalten nicht verhindern. Beim
	// Einschalten eines der beiden Schalter das Ziel immer neu prüfen.
	turningOff := (old.Enabled && !u.Enabled || old.ProtectUpdates && !protect) &&
		(!u.Enabled || old.Enabled) && (!protect || old.ProtectUpdates)
	if u.Folder != "" && (u.Folder != old.Folder || !turningOff) {
		if _, err := s.Apps.BackupFolder(ctx, u.Folder, false); err != nil {
			return View{}, err
		}
	}
	st := Settings{Revision: revision, ProtectUpdates: protect, Enabled: u.Enabled, Folder: u.Folder, Time: u.Time, Keep: u.Keep, Stop: u.Stop,
		Apps: ids, Discord: u.Discord, Webhook: old.Webhook, Since: old.Since}
	if u.Webhook != nil {
		hook := strings.TrimSpace(*u.Webhook)
		if hook == "" {
			st.Webhook = ""
		} else {
			if err := notify.ValidDiscordWebhook(hook); err != nil {
				return View{}, err
			}
			sealed, err := s.Notify.Seal(hook)
			if err != nil {
				return View{}, svc.Internal("", err)
			}
			st.Webhook = sealed
		}
	}
	// Neu eingeschaltet oder Uhrzeit geändert: ein heute schon vergangenes
	// Zeitfenster nicht sofort nachholen.
	if st.Enabled && (!old.Enabled || old.Time != st.Time) {
		st.Since = s.now().Unix()
	}
	raw, _ := json.Marshal(st)
	if err := s.Store.SetSetting(ctx, keySettings, string(raw)); err != nil {
		return View{}, svc.Internal("", err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "backup.settings", "done", map[string]any{
		"protectUpdates": protect, "enabled": st.Enabled, "folder": st.Folder, "time": st.Time, "keep": st.Keep,
		"stop": st.Stop, "apps": len(st.Apps), "discord": st.Discord, "webhook": st.Webhook != "",
	})
	svc.Publish(s.Events, "backups", map[string]any{"settings": true})
	return s.Get(ctx)
}

// TestWebhook schickt eine Probe an Discord: an raw oder, wenn leer, an den
// gespeicherten Webhook.
func (s *Scheduler) TestWebhook(ctx context.Context, a plans.Actor, raw string) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	hook := strings.TrimSpace(raw)
	if hook == "" {
		st, err := s.settings(ctx)
		if err != nil {
			return svc.Internal("", err)
		}
		if st.Webhook == "" {
			return svc.Bad("no_webhook", "Bitte zuerst eine Webhook-Adresse eintragen.")
		}
		if hook, err = s.Notify.Open(st.Webhook); err != nil {
			return svc.Internal("", err)
		}
	}
	if err := notify.ValidDiscordWebhook(hook); err != nil {
		return err
	}
	tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := s.Notify.SendDiscord(tctx, hook, notify.Info, "Test von oraOS",
		"Der Discord-Webhook für Sicherungen funktioniert.", nil)
	_ = svc.Audit(ctx, s.Store, s.log(), a, "backup.webhook_test", result(err), nil)
	if err != nil {
		return svc.Failed("Discord hat die Nachricht nicht angenommen: "+err.Error(), err)
	}
	return nil
}

func result(err error) string {
	if err != nil {
		return "failed"
	}
	return "done"
}
