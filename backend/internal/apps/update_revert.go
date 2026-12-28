package apps

import (
	"context"
	"slices"
	"strings"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

const (
	// Eine App gilt nach einem Update als stabil, sobald sie so viele
	// Prüfungen hintereinander ohne Absturz läuft.
	settleStable = 4
	// Danach steht fest: Sie kommt nicht hoch.
	settleChecks = 24
)

// failingContainers liefert die Container, die abgestürzt sind oder in einer
// Neustart-Schleife hängen. Langsame oder „ungesunde“ Container zählen nicht:
// Dort kann gerade eine Datenumstellung laufen, die niemand abbrechen darf.
func failingContainers(list []listedContainer) []string {
	out := []string{}
	for _, c := range list {
		if c.State == "restarting" || c.State == "dead" ||
			c.State == "exited" && !strings.HasPrefix(c.Status, "Exited (0)") {
			out = append(out, c.name())
		}
	}
	return out
}

// failingNow merkt sich vor dem Update, welche Container schon vorher nicht
// liefen. Sie sprechen später nicht gegen die neue Version.
func (s *Service) failingNow(ctx context.Context, app store.App) []string {
	if s.SettleStep <= 0 || app.State != StateRunning {
		return nil
	}
	cs, err := s.appContainers(ctx)
	if err != nil {
		return nil
	}
	return failingContainers(cs[app.ID])
}

// settle beobachtet eine App nach dem Start. Nur ein nachgewiesener Absturz
// ist ein Fehler, fehlende Auskunft von Docker nicht.
func (s *Service) settle(ctx context.Context, id string, before []string) error {
	if s.SettleStep <= 0 {
		return nil
	}
	good, failed := 0, 0
	for range settleChecks {
		if !s.pause(ctx, s.SettleStep) {
			return nil // Abbruch: nichts entscheiden.
		}
		cs, err := s.appContainers(ctx)
		if err != nil || len(cs[id]) == 0 {
			good = 0
			continue
		}
		if slices.ContainsFunc(failingContainers(cs[id]), func(n string) bool { return !slices.Contains(before, n) }) {
			good = 0
			failed++
			continue
		}
		if good++; good >= settleStable {
			return nil
		}
	}
	if failed < settleStable {
		return nil // Unklar, aber kein Beleg für eine Absturz-Schleife.
	}
	return &upError{svc.Conflict("app_crashing", "Die App stürzt nach dem Start immer wieder ab.")}
}

// recoverVersion startet nach einem fehlgeschlagenen Update wieder die vorige
// Version: alte Compose-Dateien, alte Ports und genau die Images, die vorher
// liefen. App-Daten bleiben unangetastet; sie stellt nur der Update-Schutz mit
// Sicherung wieder her (recoverUpdate).
func (s *Service) recoverVersion(ctx context.Context, a plans.Actor, app store.App, pins map[string]string, before []string, revertProject func(), progress progressFn) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTimeout)
	defer cancel()
	progress(0.86, "Start fehlgeschlagen. Die vorherige Version wird gestartet …")
	s.audit(ctx, a, "app.revert", "started", map[string]string{"id": app.ID, "version": app.Version})
	revertProject()
	err := s.deployImages(ctx, app.ID, "app.update", func(p float64, _ string) {
		progress(0.86+0.1*p, "Die vorherige Version wird gestartet …")
	}, pins)
	if err == nil {
		err = s.settle(ctx, app.ID, before)
	}
	if err == nil {
		err = s.Store.SetAppState(ctx, app.ID, StateRunning, "")
	}
	if err != nil {
		s.log().Error("Rückkehr zur vorherigen Version fehlgeschlagen", "app", app.ID, "err", err)
		s.audit(ctx, a, "app.revert", "failed", map[string]string{"id": app.ID})
		msg := "Update und Rückkehr zur vorherigen Version sind fehlgeschlagen. Die App-Daten wurden nicht zurückgesetzt. Bitte das Protokoll der App prüfen."
		_ = s.Store.SetAppState(ctx, app.ID, StateError, msg)
		s.notify(ctx, "critical", app.Name, msg)
		return svc.Conflict("rollback_failed", msg)
	}
	// Spätere Änderungen an der App sollen nicht doch die neue Version laden,
	// und die nächste automatische Prüfung soll sie nicht erneut versuchen.
	if err := s.saveRecovery(ctx, app.ID); err != nil {
		s.log().Warn("Vorherige Image-Versionen nicht vermerkt", "app", app.ID, "err", err)
	}
	if _, auto := s.appUpdate(ctx, app.ID); auto {
		if err := s.SetAutoUpdate(ctx, a, app.ID, false); err != nil {
			s.log().Warn("Automatische Updates nicht ausgeschaltet", "app", app.ID, "err", err)
		}
	}
	s.audit(ctx, a, "app.revert", "done", map[string]string{"id": app.ID, "version": app.Version})
	msg := "Die neue Version ließ sich nicht starten. Die vorherige Version läuft wieder. App-Daten wurden nicht zurückgesetzt."
	s.notify(ctx, "warning", app.Name, msg)
	return svc.Conflict("version_reverted", msg)
}

// updatePins liefert die Images, die gerade laufen. Ohne eindeutigen Stand
// (z. B. selbst gebautes Image) gibt es keine automatische Rückkehr.
func (s *Service) updatePins(ctx context.Context, id string, g updateGuard) map[string]string {
	if len(g.pins) > 0 {
		return g.pins
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	pins, _, err := s.installedImages(ctx, id)
	if err != nil {
		s.log().Info("Keine automatische Rückkehr für dieses Update", "app", id, "err", err)
		return nil
	}
	return pins
}
