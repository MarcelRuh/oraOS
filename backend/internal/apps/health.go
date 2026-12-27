package apps

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// --- Gesundheitsprüfung (0.56) -----------------------------------------------
//
// Auf Wunsch je App: oraOS schaut jede Minute nach ihren Containern und
// startet einen neu, der mehrmals hintereinander „unhealthy“ ist oder mit
// einem Fehler beendet wurde, ohne dass Docker ihn selbst neu startet.
//
// Absichtlich angehaltene Apps und Container bleiben aus: Geprüft werden nur
// Apps, die laut oraOS laufen sollen. Ein beendeter Container mit
// Neustart-Regel wurde von Hand angehalten – sonst liefe er schon wieder. Ohne
// Regel zählen Ende ohne Fehler und die Rückgabewerte von „docker stop“ und
// Strg+C als Absicht.

const (
	settingHealth = "apps.health"
	healthOp      = "health"
	// healthEvery ist der Abstand der Prüfungen, healthStrikes die Anzahl
	// schlechter Prüfungen hintereinander bis zum Neustart.
	healthEvery   = time.Minute
	healthStrikes = 3
	// healthCalm: Läuft die App so lange ohne Fehler, zählt oraOS neu.
	healthCalm = 30 * time.Minute
)

// healthPauses ist der Mindestabstand nach dem 1., 2. und 3. Neustart. Danach
// gibt oraOS auf und meldet es.
var healthPauses = []time.Duration{5 * time.Minute, 15 * time.Minute, 15 * time.Minute}

// AutoHealth ist die Gesundheitsprüfung einer App. Die Zahlen stehen in der
// Datenbank, damit auch ein Neustart von oraOS die Bremse nicht löst.
type AutoHealth struct {
	Enabled bool `json:"enabled"`
	// Restarts zählt die Neustarts, seit die App zuletzt längere Zeit
	// fehlerfrei lief; LastRestart ist der letzte (Unix-Sekunden).
	Restarts    int   `json:"restarts"`
	LastRestart int64 `json:"lastRestart"`
	// GaveUp: Neustarts haben nicht geholfen, oraOS versucht es nicht weiter.
	GaveUp bool `json:"gaveUp"`
}

// healthState hält Einstellungen und Zählung. Der Nullwert ist einsatzbereit.
type healthState struct {
	mu      sync.Mutex
	apps    map[string]AutoHealth // nil = noch nicht gelesen
	strikes map[string]int
	good    map[string]time.Time // fehlerfrei seit
}

// healthLocked liest die Einstellungen. Aufrufer hält h.mu.
func (s *Service) healthLocked(ctx context.Context) map[string]AutoHealth {
	h := &s.health
	if h.apps == nil {
		m := map[string]AutoHealth{}
		raw, ok, err := s.Store.Setting(ctx, settingHealth)
		if err != nil {
			s.log().Warn("Gesundheitsprüfung: Einstellungen nicht lesbar", "err", err)
			return m // nächstes Mal erneut versuchen
		}
		if ok && json.Unmarshal([]byte(raw), &m) != nil {
			m = map[string]AutoHealth{}
		}
		h.apps, h.strikes, h.good = m, map[string]int{}, map[string]time.Time{}
	}
	return h.apps
}

// changeHealth ändert den Eintrag einer App und speichert ihn. Meldet fn
// false, bleibt alles, wie es ist.
func (s *Service) changeHealth(ctx context.Context, id string, fn func(*AutoHealth) bool) error {
	s.health.mu.Lock()
	defer s.health.mu.Unlock()
	next := maps.Clone(s.healthLocked(ctx))
	v := next[id]
	if !fn(&v) {
		return nil
	}
	if v.Enabled {
		next[id] = v
	} else {
		delete(next, id)
	}
	b, _ := json.Marshal(next)
	if err := s.Store.SetSetting(ctx, settingHealth, string(b)); err != nil {
		return err
	}
	if s.health.apps == nil {
		s.health.strikes, s.health.good = map[string]int{}, map[string]time.Time{}
	}
	s.health.apps = next
	return nil
}

func (s *Service) autoHealth(ctx context.Context, id string) AutoHealth {
	s.health.mu.Lock()
	defer s.health.mu.Unlock()
	return s.healthLocked(ctx)[id]
}

// SetHealth schaltet die Gesundheitsprüfung einer App.
func (s *Service) SetHealth(ctx context.Context, a plans.Actor, id string, enabled bool) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return err
	}
	if _, err := s.appByID(ctx, id); err != nil {
		return err
	}
	if err := s.changeHealth(ctx, id, func(h *AutoHealth) bool {
		*h = AutoHealth{Enabled: enabled}
		return true
	}); err != nil {
		return err
	}
	s.clearStrikes(id)
	s.audit(ctx, a, "app.health", "changed", map[string]any{"id": id, "enabled": enabled})
	s.publish(id)
	return nil
}

// resetHealth beginnt die Zählung neu, weil jemand die App geändert hat.
func (s *Service) resetHealth(ctx context.Context, id string) {
	s.clearStrikes(id)
	if err := s.changeHealth(ctx, id, func(h *AutoHealth) bool {
		if *h == (AutoHealth{Enabled: h.Enabled}) {
			return false
		}
		*h = AutoHealth{Enabled: h.Enabled}
		return true
	}); err != nil {
		s.log().Warn("Gesundheitsprüfung: Zählung nicht gespeichert", "app", id, "err", err)
	}
}

func (s *Service) clearStrikes(id string) {
	s.health.mu.Lock()
	defer s.health.mu.Unlock()
	delete(s.health.strikes, id)
	delete(s.health.good, id)
}

// forgetHealth entfernt die Einstellung einer gelöschten App.
func (s *Service) forgetHealth(ctx context.Context, id string) {
	s.clearStrikes(id)
	_ = s.changeHealth(ctx, id, func(h *AutoHealth) bool {
		found := h.Enabled
		*h = AutoHealth{}
		return found
	})
}

// RunHealth prüft regelmäßig alle Apps mit eingeschalteter
// Gesundheitsprüfung, bis ctx endet.
func (s *Service) RunHealth(ctx context.Context) {
	t := time.NewTicker(healthEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.checkHealth(ctx)
		}
	}
}

// checkHealth ist ein Durchgang der Prüfung.
func (s *Service) checkHealth(ctx context.Context) {
	if s.ready() != nil {
		return
	}
	s.health.mu.Lock()
	enabled := maps.Clone(s.healthLocked(ctx))
	s.health.mu.Unlock()
	if len(enabled) == 0 {
		return
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		s.log().Warn("Gesundheitsprüfung nicht möglich", "err", err)
		return
	}
	watched := slices.DeleteFunc(all, func(a store.App) bool {
		if !enabled[a.ID].Enabled {
			return true
		}
		if a.State != StateRunning || s.isBusy(a.ID) {
			s.clearStrikes(a.ID)
			return true
		}
		return false
	})
	if len(watched) == 0 {
		return
	}
	list, err := s.containersOf(ctx, watched)
	if err != nil { // Docker antwortet nicht: Das sagt nichts über die Apps.
		s.log().Warn("Gesundheitsprüfung nicht möglich", "err", err)
		return
	}
	for _, a := range watched {
		if ctx.Err() != nil {
			return
		}
		bad, err := s.healthFaults(ctx, a.ID, list[a.ID])
		if err != nil {
			s.log().Warn("Gesundheitsprüfung nicht möglich", "app", a.ID, "err", err)
			continue
		}
		s.judge(ctx, a, enabled[a.ID], list[a.ID], bad)
	}
}

// Kein zweiter Neustartpfad für laufende, ungesunde Container, wenn
// die Erreichbarkeitsprüfung den Neustart bereits verwaltet.
func (s *Service) healthFaults(ctx context.Context, id string, cs []listedContainer) ([]listedContainer, error) {
	c, err := s.careConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	if c.AutoRestart && runningSet(cs) != "" {
		return nil, nil
	}
	return s.faulty(ctx, cs)
}

// faulty liefert die Container, die ein Neustart retten könnte.
func (s *Service) faulty(ctx context.Context, cs []listedContainer) ([]listedContainer, error) {
	var bad, ended []listedContainer
	var ids []string
	for _, c := range cs {
		switch {
		case c.health() == "unhealthy":
			bad = append(bad, c)
		case c.State == "exited":
			ended, ids = append(ended, c), append(ids, c.ID)
		}
	}
	if len(ended) == 0 {
		return bad, nil
	}
	details, err := s.containerDetails(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, c := range ended {
		d, ok := details[c.ID]
		if ok && (d.Restart == "" || d.Restart == "no") && !slices.Contains([]int{0, 130, 137, 143}, d.ExitCode) {
			bad = append(bad, c)
		}
	}
	return bad, nil
}

type containerDetail struct {
	ID           string `json:"id"`
	Image        string `json:"image"`
	Restart      string `json:"restart"`
	RestartCount int    `json:"restartCount"`
	ExitCode     int    `json:"exitCode"`
	OOMKilled    bool   `json:"oomKilled"`
	StartedAt    string `json:"startedAt"`
}

// containerDetails liest Image-ID, Neustart-Regel und Rückgabewert.
func (s *Service) containerDetails(ctx context.Context, ids []string) (map[string]containerDetail, error) {
	out := make(map[string]containerDetail, len(ids))
	for part := range slices.Chunk(ids, sysexec.MaxStatsContainers) {
		cmd, err := sysexec.ContainerDetails(part)
		if err != nil {
			return nil, err
		}
		res, err := s.Run.Run(ctx, cmd)
		if err != nil {
			return nil, err
		}
		list, err := parseLines[containerDetail](res.Stdout)
		if err != nil {
			return nil, err
		}
		for _, d := range list {
			out[d.ID] = d
		}
	}
	return out, nil
}

// judge zählt das Ergebnis und entscheidet, ob oraOS eingreift.
func (s *Service) judge(ctx context.Context, a store.App, h AutoHealth, cs, bad []listedContainer) {
	now := s.now()
	if len(bad) == 0 {
		// Ein Container, der noch startet, ist weder gut noch schlecht.
		starting := slices.ContainsFunc(cs, func(c listedContainer) bool { return c.health() == "starting" || c.State == "restarting" })
		s.health.mu.Lock()
		delete(s.health.strikes, a.ID)
		if starting || len(cs) == 0 {
			delete(s.health.good, a.ID)
		} else if s.health.good[a.ID].IsZero() {
			s.health.good[a.ID] = now
		}
		since := s.health.good[a.ID]
		s.health.mu.Unlock()
		if h.Restarts > 0 && !since.IsZero() && now.Sub(since) >= healthCalm {
			s.resetHealth(ctx, a.ID)
			s.publish(a.ID)
		}
		return
	}
	s.health.mu.Lock()
	delete(s.health.good, a.ID)
	s.health.strikes[a.ID]++
	n := s.health.strikes[a.ID]
	s.health.mu.Unlock()
	if n < healthStrikes || h.GaveUp {
		return
	}
	if h.Restarts > 0 {
		pause := healthPauses[min(h.Restarts, len(healthPauses))-1]
		if d := now.Sub(time.Unix(h.LastRestart, 0)); d >= 0 && d < pause {
			return
		}
	}
	if h.Restarts >= len(healthPauses) {
		s.giveUp(ctx, a, bad)
		return
	}
	s.healthRestart(ctx, a, bad)
}

func (s *Service) giveUp(ctx context.Context, a store.App, bad []listedContainer) {
	if err := s.changeHealth(ctx, a.ID, func(h *AutoHealth) bool {
		if !h.Enabled || h.GaveUp {
			return false
		}
		h.GaveUp = true
		return true
	}); err != nil {
		s.log().Warn("Gesundheitsprüfung: Stand nicht gespeichert", "app", a.ID, "err", err)
		return
	}
	names := containerNames(bad)
	s.log().Error("App bleibt fehlerhaft, keine weiteren Neustarts", "app", a.ID, "containers", names)
	s.audit(ctx, SystemActor, "app.health", "failed", map[string]any{"id": a.ID, "containers": names})
	s.publish(a.ID)
	s.notify(ctx, "warning", "App braucht Hilfe", a.Name+" läuft auch nach mehreren Neustarts nicht fehlerfrei (Container: "+
		strings.Join(names, ", ")+"). oraOS startet die App nicht weiter neu. Öffne unter „Apps → Installiert“ die Fehlerdetails der App.")
}

// healthRestart startet die fehlerhaften Container einer App neu.
func (s *Service) healthRestart(ctx context.Context, a store.App, bad []listedContainer) {
	if err := s.acquireChange(ctx, a, healthOp); err != nil {
		s.log().Info("Neustart durch die Gesundheitsprüfung verschoben", "app", a.ID, "err", err)
		return
	}
	names := containerNames(bad)
	s.audit(ctx, SystemActor, JobAction, "started", map[string]any{"id": a.ID, "action": healthOp, "containers": names})
	_, err := s.startJob(ctx, SystemActor, JobAction, a.ID, func(ctx context.Context, progress progressFn) (any, error) {
		// Seit der Prüfung kann jemand die App angehalten haben. Jetzt ist sie
		// gesperrt, der Stand gilt.
		app, err := s.appByID(ctx, a.ID)
		if err != nil || app.State != StateRunning || !s.autoHealth(ctx, a.ID).Enabled {
			return nil, err
		}
		list, err := s.containersOf(ctx, []store.App{app})
		if err != nil {
			return nil, err
		}
		bad, err := s.healthFaults(ctx, a.ID, list[a.ID])
		if err != nil || len(bad) == 0 {
			return nil, err
		}
		// Erst zählen, dann neu starten: Auch ein Absturz löst die Bremse nicht.
		if err := s.changeHealth(ctx, a.ID, func(h *AutoHealth) bool {
			h.Restarts++
			h.LastRestart = s.now().Unix()
			return true
		}); err != nil {
			return nil, err
		}
		s.clearStrikes(a.ID)
		progress(0.3, "Fehlerhafte Container werden neu gestartet …")
		names := containerNames(bad)
		s.log().Warn("Fehlerhafte App wird neu gestartet", "app", a.ID, "containers", names)
		s.notify(ctx, "warning", "App neu gestartet", app.Name+" hat nicht richtig funktioniert. oraOS startet neu: "+strings.Join(names, ", ")+".")
		for _, c := range withDependents(bad, list[a.ID]) {
			cmd, err := sysexec.ContainerAction(c.ID, "restart")
			if err != nil {
				return nil, err
			}
			if _, err := svc.Do(ctx, s.Run, "app.health", cmd); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}, "Der automatische Neustart hat nicht geklappt. Öffne unter „Apps → Installiert“ die Fehlerdetails der App.")
	if err != nil {
		s.log().Warn("Neustart durch die Gesundheitsprüfung nicht möglich", "app", a.ID, "err", err)
	}
}

// withDependents hängt laufende Container an, die das Netz eines anderen
// mitbenutzen (network_mode: service:…). Sie verlieren es, wenn dieser neu
// startet, und müssen danach ebenfalls neu starten.
func withDependents(bad, all []listedContainer) []listedContainer {
	out := slices.Clone(bad)
	// Zuerst die mit eigenem Netz.
	slices.SortStableFunc(out, func(a, b listedContainer) int {
		return boolInt(a.Networks == "") - boolInt(b.Networks == "")
	})
	if out[0].Networks == "" {
		return out
	}
	for _, c := range all {
		if c.running() && c.Networks == "" && !slices.ContainsFunc(out, func(o listedContainer) bool { return o.ID == c.ID }) {
			out = append(out, c)
		}
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func containerNames(cs []listedContainer) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.name())
	}
	slices.Sort(out)
	return out
}

func (s *Service) notify(ctx context.Context, level, title, msg string) {
	if s.Notify != nil {
		s.Notify.Notify(context.WithoutCancel(ctx), level, title, msg, "apps")
	}
}
