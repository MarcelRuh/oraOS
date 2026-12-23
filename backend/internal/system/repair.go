package system

import (
	"context"
	"strings"
	"time"

	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Repair startet ausschließlich einen zuvor als inaktiv erkannten Dienst.
// Auch wenn mehrere Fenster gleichzeitig prüfen, wird kein Dienst neu gestartet.
func (s *Service) Repair(ctx context.Context, a plans.Actor, name, confirm string) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	c, err := sysexec.SystemctlUnit("start", name)
	valid := false
	for _, u := range watched {
		if u.Name == name {
			valid = true
			break
		}
	}
	if err != nil || !valid || name != confirm {
		return svc.Bad("invalid_service", "Bitte bestätige den ausgewählten Dienst.")
	}
	if s.Run == nil {
		return svc.Unavailable("no_runner", "Die Dienstverwaltung ist nicht verfügbar.", nil)
	}
	check, err := sysexec.SystemctlIsActive(name)
	if err != nil {
		return err
	}
	state, _ := s.Run.Run(ctx, check)
	switch strings.TrimSpace(string(state.Stdout)) {
	case "inactive", "failed":
	default:
		return svc.Conflict("state_changed", "Der Zustand hat sich geändert oder ist unbekannt. Bitte erneut prüfen.")
	}
	const op = "system.repair"
	detail := map[string]string{"service": name}
	if err := svc.Audit(ctx, s.Store, s.log(), a, op, "requested", detail); err != nil {
		return err
	}
	_, err = svc.Do(ctx, s.Run, op, c)
	if err == nil {
		state, err = s.Run.Run(ctx, check)
		if err == nil && strings.TrimSpace(string(state.Stdout)) != "active" {
			err = svc.Conflict("still_inactive", "Der Dienst läuft noch nicht. Bitte das Systemprotokoll prüfen.")
		}
	}
	event := "success"
	if err != nil {
		event = "failed"
	}
	_ = svc.Audit(context.WithoutCancel(ctx), s.Store, s.log(), a, op, event, detail)
	return svc.Failed("Der Dienst konnte nicht gestartet werden. Prüfe das Systemprotokoll.", err)
}

// Nur zuvor aktive Dienste beobachten. Optionale, nie gestartete Dienste
// bleiben still. Ein kurzer Neustart löst noch keine Meldung aus.
type serviceWatch map[string]int

func (w serviceWatch) down(s ServiceState) bool {
	if s.Active {
		w[s.Name] = 0
	} else if count, ok := w[s.Name]; ok {
		if count == 1 {
			delete(w, s.Name)
			return true
		}
		w[s.Name]++
	}
	return false
}

func (s *Service) WatchServices(ctx context.Context, n Notifier) {
	if n == nil {
		return
	}
	w := serviceWatch{}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		for _, state := range s.services(ctx) {
			if w.down(state) && ctx.Err() == nil {
				n.Notify(ctx, "warning", "Systemdienst ausgefallen", state.Title+" ("+state.Name+") läuft nicht mehr. Prüfe den Dienst unter System → Diagnose.", "system")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
