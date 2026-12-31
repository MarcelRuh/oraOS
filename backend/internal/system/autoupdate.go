package system

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"sync"
	"time"

	"oraos/internal/plans"
	"oraos/internal/svc"
)

// Automatische Updates nach Zeitplan: täglich oder an einem Wochentag zu
// einer Uhrzeit nach einer neuen Version suchen und sie wahlweise nur melden
// oder auch installieren. Abgefragt wird nur die öffentliche Release-Liste.
const (
	keyAutoSettings = "update.schedule"
	keyAutoStatus   = "update.auto"

	AutoOff     = "off"
	AutoNotify  = "notify"
	AutoInstall = "install"

	// Auto-Ergebnisse.
	AutoCurrent    = "current"
	AutoAvailable  = "available"
	AutoInstalling = "installing"
	AutoInstalled  = "installed"
	AutoFailed     = "failed"
	AutoSkipped    = "skipped"
	AutoError      = "error"

	// AutoInstallWindow: so lange nach dem Termin wird eine Installation
	// nachgeholt (orad war aus) bzw. auf laufende Aufträge gewartet. Danach
	// wird die neue Version nur gemeldet.
	AutoInstallWindow = 6 * time.Hour
	// autoResultTimeout: kommt nach dieser Zeit kein Ergebnis der
	// Installation, gilt sie als fehlgeschlagen.
	autoResultTimeout = 2 * time.Hour
)

var autoTimeRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// SystemActor ist der Auftraggeber automatischer Updates (Protokoll: „system“).
var SystemActor = plans.Actor{UserName: "system", IP: "-", Admin: true}

// AutoSettings ist der gespeicherte Zeitplan. Day: 0 = täglich, 1–7 = Mo–So.
type AutoSettings struct {
	Mode string `json:"mode"`
	Day  int    `json:"day"`
	Time string `json:"time"`
	// Since: Zeitpunkt (Unix) der letzten Änderung. Termine davor werden
	// nicht nachgeholt.
	Since int64 `json:"since,omitempty"`
}

// AutoStatus beschreibt den letzten automatischen Lauf.
type AutoStatus struct {
	LastRun  int64  `json:"lastRun"`
	LastSlot int64  `json:"lastSlot"`
	Result   string `json:"result"`
	Message  string `json:"message"`
	Version  string `json:"version,omitempty"`
}

// AutoView geht an die Oberfläche.
type AutoView struct {
	Mode     string `json:"mode"`
	Day      int    `json:"day"`
	Time     string `json:"time"`
	Timezone string `json:"timezone"`
	NextRun  int64  `json:"nextRun"`
	// Disabled: "" (aktiv), "dev" (Entwicklungsmodus) oder "off" (ORAD_UPDATE_CHECK=off).
	Disabled string      `json:"disabled,omitempty"`
	Last     *AutoStatus `json:"last"`
}

// AutoInput ändert den Zeitplan.
type AutoInput struct {
	Mode string `json:"mode"`
	Day  int    `json:"day"`
	Time string `json:"time"`
}

// AutoUpdater führt den Update-Zeitplan aus.
type AutoUpdater struct {
	U      *Updater
	Notify Notifier
	// Busy nennt einen Grund, warum gerade nicht installiert werden soll
	// (laufende Aufträge oder Sicherungen), sonst "".
	Busy func(ctx context.Context) string
	// Disabled: "dev" oder "off" schaltet die Ausführung ab (Einstellungen bleiben änderbar).
	Disabled string
	// Location liefert die Zeitzone des Systems (Standard: Service.Timezone).
	Location func(ctx context.Context) *time.Location
	Now      func() time.Time

	cfgMu sync.Mutex // serialisiert Einstellungen
	runMu sync.Mutex // ein Tick zur Zeit
}

func (a *AutoUpdater) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *AutoUpdater) loc(ctx context.Context) *time.Location {
	if a.Location != nil {
		return a.Location(ctx)
	}
	if l, err := time.LoadLocation(a.U.S.Timezone(ctx)); err == nil {
		return l
	}
	return time.UTC
}

func autoDefaults() AutoSettings { return AutoSettings{Mode: AutoNotify, Time: "04:00"} }

func validMode(m string) bool { return m == AutoOff || m == AutoNotify || m == AutoInstall }

func (a *AutoUpdater) settings(ctx context.Context) (AutoSettings, error) {
	st := autoDefaults()
	raw, ok, err := a.U.S.Store.Setting(ctx, keyAutoSettings)
	if err != nil {
		return st, err
	}
	if ok && raw != "" && json.Unmarshal([]byte(raw), &st) != nil {
		st = autoDefaults()
	}
	if !validMode(st.Mode) {
		st.Mode = AutoNotify
	}
	if st.Day < 0 || st.Day > 7 {
		st.Day = 0
	}
	if !autoTimeRe.MatchString(st.Time) {
		st.Time = "04:00"
	}
	return st, nil
}

func (a *AutoUpdater) status(ctx context.Context) *AutoStatus {
	raw, ok, err := a.U.S.Store.Setting(ctx, keyAutoStatus)
	if err != nil || !ok || raw == "" {
		return nil
	}
	var st AutoStatus
	if json.Unmarshal([]byte(raw), &st) != nil {
		return nil
	}
	return &st
}

func (a *AutoUpdater) saveStatus(ctx context.Context, st AutoStatus) {
	raw, _ := json.Marshal(st)
	if err := a.U.S.Store.SetSetting(context.WithoutCancel(ctx), keyAutoStatus, string(raw)); err != nil {
		a.U.S.log().Warn("Status der automatischen Updates nicht gespeichert", "err", err)
	}
	svc.Publish(a.U.S.Events, "updateSchedule", map[string]any{"result": st.Result})
}

// isoDay: Montag = 1 … Sonntag = 7.
func isoDay(t time.Time) int {
	if d := int(t.Weekday()); d != 0 {
		return d
	}
	return 7
}

func atClock(t time.Time, hhmm string, loc *time.Location, addDays int) time.Time {
	h, _ := strconv.Atoi(hhmm[:2])
	m, _ := strconv.Atoi(hhmm[3:])
	n := t.In(loc)
	return time.Date(n.Year(), n.Month(), n.Day()+addDays, h, m, 0, 0, loc)
}

// PrevSlot liefert den letzten Termin vor oder genau zu now.
func PrevSlot(now time.Time, day int, hhmm string, loc *time.Location) time.Time {
	for i := 0; i <= 8; i++ {
		t := atClock(now, hhmm, loc, -i)
		if t.After(now) || (day != 0 && isoDay(t) != day) {
			continue
		}
		return t
	}
	return atClock(now, hhmm, loc, -7)
}

// NextSlot liefert den ersten Termin nach now.
func NextSlot(now time.Time, day int, hhmm string, loc *time.Location) time.Time {
	for i := 0; i <= 8; i++ {
		t := atClock(now, hhmm, loc, i)
		if !t.After(now) || (day != 0 && isoDay(t) != day) {
			continue
		}
		return t
	}
	return atClock(now, hhmm, loc, 7)
}

// Run prüft nach first und danach jede Minute, ob ein Termin fällig ist.
func (a *AutoUpdater) Run(ctx context.Context, first time.Duration) {
	if a.Disabled != "" {
		return
	}
	t := time.NewTimer(first)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		a.Tick(ctx)
		a.checkPackagesDue(ctx)
		t.Reset(time.Minute)
	}
}

// Nach einem Suchfehler eine Viertelstunde warten. Nur im ursprünglichen
// Zeitfenster erneut suchen, eine gestartete Installation nie wiederholen.
func dueCheck(now, slot time.Time, last *AutoStatus) (time.Time, bool) {
	if last == nil || last.LastSlot < slot.Unix() {
		return slot, true
	}
	if last.LastSlot == slot.Unix() && last.Result == AutoError && !now.After(slot.Add(AutoInstallWindow)) {
		retry := time.Unix(last.LastRun, 0).Add(15 * time.Minute)
		return retry, !retry.After(slot.Add(AutoInstallWindow))
	}
	return time.Time{}, false
}

// Tick verarbeitet ein Ergebnis einer laufenden Installation und startet den
// fälligen Lauf.
func (a *AutoUpdater) Tick(ctx context.Context) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	last := a.status(ctx)
	if last != nil && last.Result == AutoInstalling {
		a.reconcile(ctx, *last)
		return
	}
	st, err := a.settings(ctx)
	if err != nil || st.Mode == AutoOff {
		return
	}
	now := a.now()
	slot := PrevSlot(now, st.Day, st.Time, a.loc(ctx))
	due, ok := dueCheck(now, slot, last)
	if slot.Unix() < st.Since || !ok || now.Before(due) {
		return
	}
	if st.Mode == AutoInstall && now.Sub(slot) < AutoInstallWindow && (BackgroundBusy() || a.Busy != nil && a.Busy(ctx) != "") {
		return // später noch einmal versuchen
	}
	res := AutoStatus{LastRun: now.Unix(), LastSlot: slot.Unix()}
	v, err := a.U.autoCheck(ctx)
	if errors.Is(err, errUpdaterBusy) || ctx.Err() != nil {
		return
	}
	// Während der Netzabfrage können Aufträge beginnen und der Zeitplan
	// kann sich ändern. Nur den letzten Abgleich und Start mit Save sperren.
	why := ""
	if st.Mode == AutoInstall && v != "" && a.Busy != nil {
		why = a.Busy(ctx)
	}
	a.cfgMu.Lock()
	current, readErr := a.settings(ctx)
	now = a.now()
	if readErr != nil || current != st || ctx.Err() != nil ||
		!PrevSlot(now, st.Day, st.Time, a.loc(ctx)).Equal(slot) ||
		(why != "" && now.Sub(slot) < AutoInstallWindow) {
		a.cfgMu.Unlock()
		return // Termin offenlassen
	}
	var startErr error
	install := st.Mode == AutoInstall && v != "" && why == "" && now.Sub(slot) <= AutoInstallWindow
	if install {
		_, startErr = a.U.startInstall(ctx, SystemActor, v)
	}
	a.cfgMu.Unlock()
	if errors.Is(startErr, errUpdaterBusy) {
		return // Inzwischen wurde von Hand gesucht oder installiert.
	}
	switch {
	case err != nil:
		res.Result, res.Message = AutoError, checkMessage(err)
	case v == "":
		res.Result, res.Message = AutoCurrent, "oraOS ist auf dem neuesten Stand."
	case !install:
		res.Result, res.Version = AutoAvailable, v
		res.Message = "Version " + v + " ist verfügbar."
		switch {
		case st.Mode == AutoInstall && why != "":
			res.Result = AutoSkipped
			res.Message = "Version " + v + " wurde nicht installiert: " + why + " Nächster Versuch beim nächsten Termin."
			a.notify(ctx, "warning", "Automatisches Update verschoben", res.Message)
		case st.Mode == AutoInstall:
			res.Result = AutoSkipped
			res.Message = "Version " + v + " wurde nicht installiert, weil der Termin verpasst wurde. Nächster Versuch beim nächsten Termin."
			a.notifyNew(ctx, v)
		default:
			a.notifyNew(ctx, v)
		}
	default:
		res.Version = v
		if startErr != nil {
			res.Result, res.Message = AutoFailed, "Das Update auf Version "+v+" konnte nicht gestartet werden: "+errText(startErr)
			a.notify(ctx, "warning", "Automatisches Update fehlgeschlagen", res.Message)
		} else {
			res.Result, res.Message = AutoInstalling, "Version "+v+" wird installiert."
			a.notify(ctx, "info", "oraOS wird aktualisiert", "Version "+v+" wird automatisch installiert. Die Oberfläche ist dabei kurz nicht erreichbar.")
			a.U.setNotified(v)
		}
	}
	a.saveStatus(ctx, res)
}

// reconcile übernimmt das Ergebnis einer automatischen Installation.
func (a *AutoUpdater) reconcile(ctx context.Context, last AutoStatus) {
	us := a.U.Status()
	switch {
	case us.State == UpdateDone || (last.Version != "" && !newerVersion(last.Version, a.U.S.Version)):
		last.Result, last.Message = AutoInstalled, "Version "+last.Version+" wurde automatisch installiert."
		a.notify(ctx, "info", "oraOS aktualisiert", last.Message)
	case us.State == UpdateFailed && us.FailurePhase != "check":
		last.Result, last.Message = AutoFailed, us.Message
		a.notify(ctx, "warning", "Automatisches Update fehlgeschlagen", "Version "+last.Version+": "+us.Message)
	case (us.State == UpdateIdle || us.FailurePhase == "check") && a.now().Sub(time.Unix(last.LastRun, 0)) > autoResultTimeout:
		last.Result, last.Message = AutoFailed, "Die Installation hat kein Ergebnis gemeldet. Details stehen im Systemprotokoll."
		a.notify(ctx, "warning", "Automatisches Update fehlgeschlagen", "Version "+last.Version+": "+last.Message)
	default:
		return // läuft noch
	}
	a.saveStatus(ctx, last)
}

func (a *AutoUpdater) notify(ctx context.Context, level, title, msg string) {
	if a.Notify != nil {
		a.Notify.Notify(context.WithoutCancel(ctx), level, title, msg, "update")
	}
}

// notifyNew meldet jede neue Version genau einmal.
func (a *AutoUpdater) notifyNew(ctx context.Context, v string) {
	if v == a.U.notified() {
		return
	}
	a.notify(ctx, "info", "Neue oraOS-Version", "Version "+v+" ist verfügbar. Installieren unter System → Updates.")
	a.U.setNotified(v)
}

func errText(err error) string {
	var se *svc.Error
	if errors.As(err, &se) && se.Message != "" {
		return se.Message
	}
	return err.Error()
}

// Get liefert den Zeitplan für die Oberfläche.
func (a *AutoUpdater) Get(ctx context.Context) (AutoView, error) {
	st, err := a.settings(ctx)
	if err != nil {
		return AutoView{}, svc.Internal("", err)
	}
	loc := a.loc(ctx)
	v := AutoView{Mode: st.Mode, Day: st.Day, Time: st.Time, Timezone: loc.String(), Disabled: a.Disabled, Last: a.status(ctx)}
	if st.Mode != AutoOff && a.Disabled == "" {
		now := a.now()
		next := NextSlot(now, st.Day, st.Time, loc)
		// Ein verpasster Termin wird beim nächsten Durchlauf nachgeholt.
		prev := PrevSlot(now, st.Day, st.Time, loc)
		if due, ok := dueCheck(now, prev, v.Last); ok && prev.Unix() >= st.Since {
			next = due
			if next.Before(now) {
				next = now
			}
		}
		v.NextRun = next.Unix()
	}
	return v, nil
}

// Save prüft und speichert den Zeitplan.
func (a *AutoUpdater) Save(ctx context.Context, actor plans.Actor, in AutoInput) (AutoView, error) {
	if !actor.Admin {
		return AutoView{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if !validMode(in.Mode) {
		return AutoView{}, svc.Bad("invalid_mode", "Unbekannte Einstellung für automatische Updates.")
	}
	if in.Day < 0 || in.Day > 7 {
		return AutoView{}, svc.Bad("invalid_day", "Bitte „täglich“ oder einen Wochentag wählen.")
	}
	if !autoTimeRe.MatchString(in.Time) {
		return AutoView{}, svc.Bad("invalid_time", "Bitte eine Uhrzeit im Format HH:MM angeben.")
	}
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	old, err := a.settings(ctx)
	if err != nil {
		return AutoView{}, svc.Internal("", err)
	}
	st := AutoSettings{Mode: in.Mode, Day: in.Day, Time: in.Time, Since: old.Since}
	// Geänderter Termin: einen schon vergangenen Termin nicht sofort nachholen.
	if st.Mode != old.Mode || st.Day != old.Day || st.Time != old.Time {
		st.Since = a.now().Unix()
	}
	raw, _ := json.Marshal(st)
	if err := a.U.S.Store.SetSetting(ctx, keyAutoSettings, string(raw)); err != nil {
		return AutoView{}, svc.Internal("", err)
	}
	_ = svc.Audit(ctx, a.U.S.Store, a.U.S.log(), actor, "system.update_schedule", "done", map[string]any{
		"mode": st.Mode, "day": st.Day, "time": st.Time,
	})
	svc.Publish(a.U.S.Events, "updateSchedule", map[string]any{"settings": true})
	return a.Get(ctx)
}
