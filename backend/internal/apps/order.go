package apps

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

const (
	autostartKey        = "apps.autostart"
	autostartPendingKey = "apps.autostart.pending"
	autostartBootKey    = "apps.autostart.boot"

	// Mehr Voraussetzungen braucht keine App.
	maxDependencies = 20
	// Nur kurz nach dem Booten greift oraOS in den Start durch Docker ein.
	bootWindow = 10 * time.Minute

	// So lange darf das geordnete Anhalten einen Neustart aufhalten. Was
	// danach noch läuft, beendet und startet Docker wie gewohnt selbst.
	powerStopLimit = 45 * time.Second
	// Kam der Neustart nicht zustande, laufen die Apps danach wieder an.
	powerResume = 3 * time.Minute
	// Höchste Wartezeit, bis eine App bereit ist und die nächste folgt.
	startReadyLimit = 2 * time.Minute
)

// AutostartOptions legt fest, in welcher Reihenfolge Apps nach einem
// Neustart des Geräts starten. Nicht genannte Apps folgen am Schluss.
type AutostartOptions struct {
	Enabled      bool     `json:"enabled"`
	DelaySeconds int      `json:"delaySeconds"`
	Order        []string `json:"order"`
	// Dependencies nennt je App die Apps, die vor ihr laufen müssen. nil lässt
	// beim Speichern die bisherigen Angaben stehen.
	Dependencies map[string][]string `json:"dependencies,omitempty"`
}

type AutostartApp struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Dependencies []string `json:"dependencies"`
}

type Autostart struct {
	Enabled      bool           `json:"enabled"`
	DelaySeconds int            `json:"delaySeconds"`
	Apps         []AutostartApp `json:"apps"`
	// Starting sind Apps, die noch auf ihren Start warten.
	Starting []string `json:"starting"`
}

type pendingStart struct {
	Since int64    `json:"since"`
	Apps  []string `json:"apps"`
}

type autostartState struct {
	mu   sync.Mutex // schützt den Eintrag autostartPendingKey
	wait func(ctx context.Context, d time.Duration) bool
	// boot liefert Boot-Kennung und Laufzeit des Geräts (nil = Linux).
	boot func() (id string, up time.Duration)
}

func (s *Service) autostartOptions(ctx context.Context) (AutostartOptions, error) {
	o := AutostartOptions{DelaySeconds: 5, Order: []string{}}
	raw, ok, err := s.Store.Setting(ctx, autostartKey)
	if err != nil || !ok || raw == "" {
		return o, err
	}
	if json.Unmarshal([]byte(raw), &o) != nil {
		return AutostartOptions{DelaySeconds: 5, Order: []string{}}, nil
	}
	return o, nil
}

// orderApps sortiert nach der gewünschten Reihenfolge; übrige bleiben hinten.
// Voraussetzungen rücken immer vor die Apps, die sie brauchen.
func orderApps(all []store.App, o AutostartOptions) []store.App {
	order := o.Order
	out := slices.Clone(all)
	pos := func(id string) int {
		if i := slices.Index(order, id); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortStableFunc(out, func(a, b store.App) int { return pos(a.ID) - pos(b.ID) })
	if len(o.Dependencies) == 0 {
		return out
	}
	sorted, seen := make([]store.App, 0, len(out)), map[string]bool{}
	var visit func(app store.App)
	visit = func(app store.App) {
		if seen[app.ID] {
			return
		}
		seen[app.ID] = true
		for _, dep := range out {
			if slices.Contains(o.Dependencies[app.ID], dep.ID) {
				visit(dep)
			}
		}
		sorted = append(sorted, app)
	}
	for _, app := range out {
		visit(app)
	}
	return sorted
}

// checkDependencies prüft die Voraussetzungen und liefert sie ohne leere
// Einträge. Einen Kreis könnte niemand geordnet starten.
func checkDependencies(all []store.App, deps map[string][]string) (map[string][]string, error) {
	known := map[string]bool{}
	for _, app := range all {
		known[app.ID] = true
	}
	out := map[string][]string{}
	for id, list := range deps {
		seen := map[string]bool{id: true}
		for _, dep := range list {
			if !known[id] || !known[dep] || seen[dep] {
				return nil, svc.Bad("invalid_dependencies", "Die Voraussetzungen passen nicht zu den installierten Apps. Bitte neu laden.")
			}
			seen[dep] = true
		}
		if len(list) > maxDependencies {
			return nil, svc.Bad("invalid_dependencies", "Eine App darf höchstens 20 Voraussetzungen haben.")
		}
		if len(list) > 0 {
			out[id] = slices.Clone(list)
		}
	}
	done, open := map[string]bool{}, map[string]bool{}
	var circular func(id string) bool
	circular = func(id string) bool {
		if done[id] || open[id] {
			return open[id]
		}
		open[id] = true
		found := slices.ContainsFunc(out[id], circular)
		open[id], done[id] = false, true
		return found
	}
	for id := range out {
		if circular(id) {
			return nil, svc.Bad("dependency_cycle", "Die Apps setzen sich gegenseitig voraus. Bitte eine der Voraussetzungen entfernen.")
		}
	}
	return out, nil
}

// Autostart liefert die Startreihenfolge aller installierten Apps.
func (s *Service) Autostart(ctx context.Context) (Autostart, error) {
	if err := s.ready(); err != nil {
		return Autostart{}, err
	}
	o, err := s.autostartOptions(ctx)
	if err != nil {
		return Autostart{}, err
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return Autostart{}, err
	}
	out := Autostart{Enabled: o.Enabled, DelaySeconds: o.DelaySeconds, Apps: []AutostartApp{}, Starting: []string{}}
	for _, a := range orderApps(all, o) {
		out.Apps = append(out.Apps, AutostartApp{a.ID, a.Name, installedOnly(all, o.Dependencies[a.ID])})
	}
	if p := s.pendingStart(ctx); len(p.Apps) > 0 {
		out.Starting = p.Apps
	}
	return out, nil
}

// installedOnly lässt entfernte Apps weg.
func installedOnly(all []store.App, ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if slices.ContainsFunc(all, func(x store.App) bool { return x.ID == id }) {
			out = append(out, id)
		}
	}
	return out
}

// SetAutostart speichert die Startreihenfolge.
func (s *Service) SetAutostart(ctx context.Context, a plans.Actor, o AutostartOptions) (Autostart, error) {
	if !a.Admin {
		return Autostart{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return Autostart{}, err
	}
	if o.DelaySeconds < 0 || o.DelaySeconds > 300 {
		return Autostart{}, svc.Bad("invalid_delay", "Die Pause zwischen zwei Apps darf 0 bis 300 Sekunden betragen.")
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return Autostart{}, err
	}
	seen := map[string]bool{}
	for _, id := range o.Order {
		if seen[id] || !slices.ContainsFunc(all, func(x store.App) bool { return x.ID == id }) {
			return Autostart{}, svc.Bad("invalid_order", "Die Liste passt nicht mehr zu den installierten Apps. Bitte neu laden.")
		}
		seen[id] = true
	}
	if o.Order == nil {
		o.Order = []string{}
	}
	if o.Dependencies == nil {
		// Ältere Oberflächen kennen das Feld nicht.
		old, err := s.autostartOptions(ctx)
		if err != nil {
			return Autostart{}, err
		}
		o.Dependencies = map[string][]string{}
		for _, app := range all {
			if deps := installedOnly(all, old.Dependencies[app.ID]); len(deps) > 0 {
				o.Dependencies[app.ID] = deps
			}
		}
	}
	if o.Dependencies, err = checkDependencies(all, o.Dependencies); err != nil {
		return Autostart{}, err
	}
	raw, err := json.Marshal(o)
	if err != nil {
		return Autostart{}, err
	}
	if err := s.Store.SetSetting(ctx, autostartKey, string(raw)); err != nil {
		return Autostart{}, err
	}
	s.audit(ctx, a, "app.autostart", "changed", o)
	return s.Autostart(ctx)
}

func (s *Service) pendingStart(ctx context.Context) (p pendingStart) {
	raw, _, err := s.Store.Setting(ctx, autostartPendingKey)
	if err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &p)
	}
	return p
}

func (s *Service) changePending(ctx context.Context, change func(*pendingStart)) error {
	s.order.mu.Lock()
	defer s.order.mu.Unlock()
	p := s.pendingStart(ctx)
	change(&p)
	raw := ""
	if len(p.Apps) > 0 {
		b, err := json.Marshal(p)
		if err != nil {
			return err
		}
		raw = string(b)
	}
	return s.Store.SetSetting(context.WithoutCancel(ctx), autostartPendingKey, raw)
}

// PreparePower hält die Apps vor Neustart oder Ausschalten in umgekehrter
// Reihenfolge an. Docker startet von Hand angehaltene Container beim Booten
// nicht selbst (Ausnahme: restart: always). So kann RunAutostart sie danach
// geordnet starten. Nach einem Stromausfall hilft holdAfterBoot.
func (s *Service) PreparePower(ctx context.Context) error {
	if s.ready() != nil {
		return nil
	}
	o, err := s.autostartOptions(ctx)
	if err != nil || !o.Enabled {
		return err
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, powerStopLimit)
	defer cancel()
	list := orderApps(all, o)
	slices.Reverse(list)
	for _, app := range list {
		if app.State != StateRunning || s.acquire(app.ID, "power") != nil {
			continue
		}
		// Zuerst vormerken: Bricht orad danach ab, startet die App trotzdem.
		err := s.changePending(ctx, func(p *pendingStart) {
			p.Since = s.now().Unix()
			if !slices.Contains(p.Apps, app.ID) {
				p.Apps = append([]string{app.ID}, p.Apps...)
			}
		})
		if err == nil {
			err = s.stopForPower(ctx, app.ID)
		}
		if err != nil {
			s.log().Warn("App vor dem Neustart nicht angehalten", "app", app.ID, "err", err)
		}
		// Bleibt belegt, bis sie wieder startet. Sonst meldet die Überwachung
		// einen Ausfall.
		if ctx.Err() != nil {
			break
		}
	}
	return nil
}

// stopForPower hält nur die Container an. Der gewünschte Zustand der App
// bleibt „läuft“.
func (s *Service) stopForPower(ctx context.Context, id string) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	c, err := sysexec.ComposeAction(p, "stop")
	if err != nil {
		return err
	}
	_, err = svc.Do(ctx, s.Run, "app.stop", c)
	return err
}

// heldForPower meldet, ob die Startreihenfolge die App belegt.
func (s *Service) heldForPower(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy[id] == "power"
}

// RunAutostart startet vorgemerkte Apps nacheinander: gleich nach dem Booten
// und auch dann, wenn ein Neustart nicht zustande kam.
func (s *Service) RunAutostart(ctx context.Context) {
	if s.ready() != nil {
		return
	}
	s.checkBoot(ctx)
	s.startPending(ctx)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if p := s.pendingStart(ctx); len(p.Apps) > 0 && s.now().Sub(time.Unix(p.Since, 0)) >= powerResume {
				s.startPending(ctx)
			}
		}
	}
}

func (s *Service) startPending(ctx context.Context) {
	p := s.pendingStart(ctx)
	if len(p.Apps) == 0 {
		return
	}
	o, err := s.autostartOptions(ctx)
	if err != nil {
		s.log().Warn("Startreihenfolge nicht lesbar", "err", err)
	}
	for _, id := range p.Apps {
		// Nach dem Booten noch frei; sonst seit PreparePower belegt.
		_ = s.acquire(id, "power")
	}
	for i, id := range p.Apps {
		if ctx.Err() != nil {
			return
		}
		if !s.heldForPower(id) {
			continue // Gerade läuft etwas anderes; in einer Minute erneut.
		}
		started := s.startOrdered(ctx, id)
		if ctx.Err() != nil {
			return // Beim nächsten Start von orad geht es hier weiter.
		}
		if err := s.changePending(ctx, func(p *pendingStart) {
			p.Apps = slices.DeleteFunc(p.Apps, func(x string) bool { return x == id })
		}); err != nil {
			s.log().Warn("Startliste nicht gespeichert", "err", err)
		}
		s.release(id)
		s.publish(id)
		if started && i < len(p.Apps)-1 {
			s.awaitReady(ctx, id)
			s.pause(ctx, time.Duration(o.DelaySeconds)*time.Second)
		}
	}
}

func (s *Service) startOrdered(ctx context.Context, id string) bool {
	app, err := s.Store.AppByID(ctx, id)
	if err != nil || app.State != StateRunning {
		return false // Inzwischen entfernt oder bewusst angehalten.
	}
	run, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := s.runSimple(run, app, "start", func(float64, string) {}); err != nil {
		// Fehlende Container legt nur „up“ wieder an.
		if err = s.localUp(run, id); err != nil {
			if ctx.Err() != nil {
				return false
			}
			s.log().Error("App nach dem Neustart nicht gestartet", "app", id, "err", err)
			_ = s.Store.SetAppState(ctx, id, StateError, "Die App konnte nach dem Neustart nicht gestartet werden.")
			s.notify(ctx, "critical", "App nicht gestartet", app.Name+" konnte nach dem Neustart des Geräts nicht gestartet werden.")
			return false
		}
	}
	return true
}

// awaitReady wartet, bis kein Container der App mehr hochfährt.
func (s *Service) awaitReady(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(ctx, startReadyLimit)
	defer cancel()
	for ctx.Err() == nil {
		if cs, err := s.appContainers(ctx); err == nil && !slices.ContainsFunc(cs[id], func(c listedContainer) bool {
			return c.health() == "starting" || c.State == "created" || c.State == "restarting"
		}) {
			return
		}
		if !s.pause(ctx, 3*time.Second) {
			return
		}
	}
}

func (s *Service) pause(ctx context.Context, d time.Duration) bool {
	if s.order.wait != nil {
		return s.order.wait(ctx, d)
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
