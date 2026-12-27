package apps

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Die normale Prüfung testet nach jedem Update auch den lokalen Port.
// Erst nach der Anlaufzeit einen Fehler melden. Niemals wegen eines
// Verbindungsfehlers automatisch Daten aus einem Backup zurückschreiben.
func (s *Service) watchUpdate(id string) {
	s.care.mu.Lock()
	defer s.care.mu.Unlock()
	if s.care.updates == nil {
		s.care.updates = map[string]time.Time{}
	}
	s.care.updates[id] = s.now()
	delete(s.care.apps, id)
}

func (s *Service) checkUpdated(ctx context.Context, a store.App, sampled time.Time, status string) {
	s.care.mu.Lock()
	start, ok := s.care.updates[a.ID]
	if !ok || sampled.Before(start) || (status != "healthy" && s.now().Sub(start) < 5*time.Minute) {
		s.care.mu.Unlock()
		return
	}
	delete(s.care.updates, a.ID)
	s.care.mu.Unlock()
	result := "done"
	if status != "healthy" {
		result = "failed"
		level, msg := "critical", a.Name+" ist nach dem Update nicht betriebsbereit. Bitte unter Apps die Fehlerdetails und die letzte Sicherung prüfen."
		if status == "unknown" || status == "starting" {
			level, msg = "warning", "Die Betriebsbereitschaft von "+a.Name+" konnte nach dem Update noch nicht bestätigt werden."
		}
		s.notify(ctx, level, "Funktionstest nach App-Update", msg)
	}
	s.audit(ctx, SystemActor, "app.update.check", result, map[string]string{"id": a.ID, "status": status})
}

// Nur exakt dieselben laufenden Container dürfen neu gestartet werden.
// Auch während eines längeren Ausfalls keine beendeten Dienste starten.
func runningSet(list []listedContainer) string {
	var ids []string
	for _, c := range list {
		if !c.running() || c.ID == "" {
			return ""
		}
		ids = append(ids, c.ID)
	}
	slices.Sort(ids)
	return strings.Join(ids, ",")
}

func unavailable(status string) bool { return status == "unreachable" || status == "unhealthy" }

// Das Budget überlebt einen Dienstneustart. Vor dem Eingriff verbuchen,
// damit auch ein abgebrochener Versuch zählt.
func (s *Service) restartBudget(ctx context.Context, id string) ([]int64, bool) {
	raw, _, err := s.Store.Setting(ctx, "apps.availability."+id)
	var attempts []int64
	if err != nil || raw != "" && json.Unmarshal([]byte(raw), &attempts) != nil {
		return nil, false
	}
	now := s.now().Unix()
	attempts = slices.DeleteFunc(attempts, func(t int64) bool { return t <= now-3600 })
	if len(attempts) >= 2 || len(attempts) > 0 && now-attempts[0] < 600 {
		return nil, false
	}
	return append(attempts, now), true
}

func (s *Service) restartUnavailable(ctx context.Context, app store.App, expected string) {
	if expected == "" || ctx.Err() != nil {
		return
	}
	if err := s.acquireChange(ctx, app, healthOp); err != nil {
		return
	}
	defer s.release(app.ID)
	latest, err := s.appByID(ctx, app.ID)
	if err != nil || latest.State != StateRunning || latest.CreatedAt != app.CreatedAt {
		return
	}
	config, err := s.careConfig(ctx, app.ID)
	if err != nil || !config.AutoRestart {
		return
	}
	attempts, ok := s.restartBudget(ctx, app.ID)
	if !ok {
		return
	}
	list, err := s.containersOf(ctx, []store.App{latest})
	if err != nil || runningSet(list[app.ID]) != expected || !unavailable(s.probe(ctx, latest, list[app.ID])) || ctx.Err() != nil {
		return
	}
	raw, _ := json.Marshal(attempts)
	if s.Store.SetSetting(ctx, "apps.availability."+app.ID, string(raw)) != nil {
		return
	}
	s.resetCare(app.ID)
	s.clearStrikes(app.ID)
	s.audit(ctx, SystemActor, "app.availability", "started", map[string]any{"id": app.ID, "attempt": len(attempts)})
	for _, c := range list[app.ID] {
		cmd, e := sysexec.ContainerAction(c.ID, "restart")
		if e == nil {
			_, e = svc.Do(ctx, s.Run, "app.health", cmd)
		}
		if e != nil {
			s.audit(ctx, SystemActor, "app.availability", "failed", map[string]string{"id": app.ID})
			s.notify(ctx, "critical", "Automatischer Neustart fehlgeschlagen", app.Name+" konnte nicht neu gestartet werden. Bitte die App prüfen.")
			return
		}
	}
	s.audit(ctx, SystemActor, "app.availability", "done", map[string]string{"id": app.ID})
	s.notify(ctx, "warning", "App neu gestartet", app.Name+" war mindestens drei Minuten nicht betriebsbereit und wurde neu gestartet.")
	s.publish(app.ID)
}
