package apps

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"oraos/internal/store"
)

// bootInfo liest Boot-Kennung und Laufzeit des Geräts.
func (s *Service) bootInfo() (string, time.Duration) {
	if s.order.boot != nil {
		return s.order.boot()
	}
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", 0
	}
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return "", 0
	}
	first, _, _ := strings.Cut(string(raw), " ")
	up, err := strconv.ParseFloat(first, 64)
	if err != nil {
		return "", 0
	}
	return strings.TrimSpace(string(id)), time.Duration(up * float64(time.Second))
}

// checkBoot erkennt einen Neustart, den oraOS nicht vorbereitet hat, etwa nach
// einem Stromausfall. Docker startet dann alle Apps gleichzeitig.
func (s *Service) checkBoot(ctx context.Context) {
	id, up := s.bootInfo()
	if id == "" {
		return
	}
	last, _, err := s.Store.Setting(ctx, autostartBootKey)
	if err != nil || last == id {
		return
	}
	// Beim ersten Mal ist unbekannt, ob das Gerät gerade gestartet ist. Mit
	// Vormerkung war der Neustart geplant.
	if last != "" && up < bootWindow && len(s.pendingStart(ctx).Apps) == 0 {
		s.holdAfterBoot(ctx)
	}
	if err := s.Store.SetSetting(context.WithoutCancel(ctx), autostartBootKey, id); err != nil {
		s.log().Warn("Boot-Kennung nicht gespeichert", "err", err)
	}
}

// holdAfterBoot hält Apps an, die laut Reihenfolge noch warten müssen, und
// merkt alle für den geordneten Start vor. Die erste App und reine
// Voraussetzungen (z. B. eine Datenbank) laufen weiter: Sie reparieren nach
// einem Stromausfall vielleicht gerade ihre Daten.
func (s *Service) holdAfterBoot(ctx context.Context) {
	o, err := s.autostartOptions(ctx)
	if err != nil || !o.Enabled {
		return
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return
	}
	list := slices.DeleteFunc(orderApps(all, o), func(a store.App) bool { return a.State != StateRunning })
	if len(list) < 2 {
		return
	}
	// Docker braucht nach dem Booten einen Moment.
	for range 20 {
		if _, err = s.appContainers(ctx); err == nil {
			break
		}
		if !s.pause(ctx, 3*time.Second) {
			return
		}
	}
	if err != nil {
		s.log().Warn("Startreihenfolge nach dem Booten nicht möglich", "err", err)
		return
	}
	needed := map[string]bool{}
	for _, app := range list {
		for _, dep := range o.Dependencies[app.ID] {
			needed[dep] = true
		}
	}
	held := []string{}
	for _, app := range list {
		if s.acquire(app.ID, "power") == nil {
			held = append(held, app.ID)
		}
	}
	// Zuerst vormerken: Bricht orad danach ab, starten die Apps trotzdem.
	if err := s.changePending(ctx, func(p *pendingStart) { p.Since, p.Apps = s.now().Unix(), held }); err != nil {
		s.log().Warn("Startliste nicht gespeichert", "err", err)
		for _, id := range held {
			s.release(id)
		}
		return
	}
	s.log().Info("Unerwarteter Neustart: Apps starten in der gewählten Reihenfolge", "apps", held)
	stop, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	for i := len(held) - 1; i > 0; i-- {
		id := held[i]
		if needed[id] && len(o.Dependencies[id]) == 0 {
			continue
		}
		if err := s.stopForPower(stop, id); err != nil {
			s.log().Warn("App nach dem Booten nicht angehalten", "app", id, "err", err)
		}
	}
}
