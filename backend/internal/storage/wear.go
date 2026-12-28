package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"oraos/internal/smart"
)

// Verschleißwächter: Einmal am Tag je Laufwerk die ohnehin vorhandenen
// SMART-Werte ansehen und auf Auffälliges hinweisen. Er startet keine Tests,
// ändert nichts am Laufwerk und weckt keine schlafenden Platten.
const (
	keyWear     = "storage.wear"
	wearFirst   = 5 * time.Minute  // Ruhe nach dem Start
	wearEvery   = time.Hour        // so oft nach fälligen Laufwerken sehen
	wearRetry   = 15 * time.Minute // nach einem Lesefehler
	wearAge     = 23 * time.Hour   // Abstand der Messungen je Laufwerk
	wearTimeout = time.Minute

	wearKeep     = 90 * 24 * time.Hour  // Länge der Messreihe
	wearForget   = 365 * 24 * time.Hour // Laufwerk nicht mehr vorhanden
	wearSpan     = 14 * 24 * time.Hour  // kürzer ist keine Aussage möglich
	wearRise     = 3                    // Prozentpunkte
	wearHorizon  = 365.0                // Tage bis 100 %
	sectorsPause = 7 * 24 * time.Hour
)

var wearLevels = []int{80, 90, 99}

type wearPoint struct {
	At   int64 `json:"at"`
	Used int   `json:"used"`
}

// wearDisk merkt sich je Laufwerk, was schon gemeldet wurde.
type wearDisk struct {
	Level   int         `json:"level"`   // höchste gemeldete Stufe
	Fast    bool        `json:"fast"`    // schneller Verschleiß gemeldet
	Failing bool        `json:"failing"` // Ausfallwarnung gemeldet
	Sectors uint64      `json:"sectors"` // gemeldete defekte Sektoren
	Told    int64       `json:"told"`    // Zeitpunkt der letzten Sektormeldung
	Points  []wearPoint `json:"points"`
	Checked int64       `json:"checked"`
}

type wearNote struct{ level, title, text string }

// check bewertet eine neue Messung und liefert nur, was noch nicht gemeldet wurde.
func (d *wearDisk) check(name string, r *smart.Report, now time.Time) []wearNote {
	d.Checked = now.Unix()
	var out []wearNote
	if failing := r.Health == smart.HealthFailing; failing && !d.Failing {
		d.Failing = true
		out = append(out, wearNote{"critical", "Laufwerk droht auszufallen",
			fmt.Sprintf("%s: %s Sichere die Daten und tausche das Laufwerk.", name, r.Summary)})
	} else if !failing && r.Health != smart.HealthUnknown {
		d.Failing = false
	}
	if n, ok := r.BadSectors(); ok {
		if n < d.Sectors {
			d.Sectors = n
		}
		if n > d.Sectors && now.Sub(time.Unix(d.Told, 0)).Abs() >= sectorsPause {
			d.Sectors, d.Told = n, now.Unix()
			out = append(out, wearNote{"warning", "Defekte Sektoren auf einem Laufwerk",
				fmt.Sprintf("%s meldet %d ersetzte oder unlesbare Sektoren. Prüfe die Sicherung und beobachte das Laufwerk.", name, n)})
		}
	}
	if used, ok := r.Wear(); ok {
		out = append(out, d.checkWear(name, used, now)...)
	}
	return out
}

func (d *wearDisk) checkWear(name string, used int, now time.Time) []wearNote {
	// Deutlich weniger Verschleiß als zuvor: anderes Zählwerk, neu beginnen.
	// Ebenso, wenn die Uhr zurückgestellt wurde.
	if n := len(d.Points); n > 0 && (used < d.Points[n-1].Used-5 || now.Unix() < d.Points[n-1].At) {
		d.Points, d.Level, d.Fast = nil, 0, false
	}
	d.Points = slices.DeleteFunc(d.Points, func(p wearPoint) bool { return now.Unix()-p.At > int64(wearKeep/time.Second) })
	d.Points = append(d.Points, wearPoint{now.Unix(), used})

	var out []wearNote
	level := 0
	for _, l := range wearLevels {
		if used >= l {
			level = l
		}
	}
	if level > d.Level {
		d.Level = level
		severity, text := "warning", "Plane einen Austausch ein."
		if level == wearLevels[len(wearLevels)-1] {
			severity, text = "critical", "Tausche das Laufwerk bald und prüfe die Sicherung."
		}
		out = append(out, wearNote{severity, "SSD stark abgenutzt",
			fmt.Sprintf("%s hat %d %% der vom Hersteller vorgesehenen Lebensdauer verbraucht. %s", name, used, text)})
	}

	first := d.Points[0]
	rise, days := used-first.Used, float64(now.Unix()-first.At)/86400
	switch {
	case rise <= 0:
		d.Fast = false
	case !d.Fast && used < 100 && rise >= wearRise && days >= wearSpan.Hours()/24:
		if left := float64(100-used) / (float64(rise) / days); left < wearHorizon {
			d.Fast = true
			out = append(out, wearNote{"warning", "SSD nutzt sich ungewöhnlich schnell ab",
				fmt.Sprintf("%s hat in %.0f Tagen %d Prozentpunkte Lebensdauer verbraucht. Bleibt es dabei, ist sie in etwa %.0f Tagen aufgebraucht. Prüfe, was so viel schreibt.", name, days, rise, left)})
		}
	}
	return out
}

// watchWear läuft im Takt des Zeitplans, aber außerhalb seiner Sperre: Ein
// langsames Laufwerk darf andere Speicheraufgaben nicht aufhalten.
func (s *Service) watchWear(ctx context.Context, now time.Time, n Notifier) {
	if !s.wearMu.TryLock() {
		return
	}
	defer s.wearMu.Unlock()
	if s.wearNext.IsZero() {
		s.wearNext = now.Add(wearFirst)
		return
	}
	// Liegt der Termin zu weit in der Zukunft, wurde die Uhr zurückgestellt.
	if wait := s.wearNext.Sub(now); wait > 0 && wait <= wearEvery {
		return
	}
	s.wearNext = now.Add(wearEvery)
	if err := s.checkWear(ctx, now, n); err != nil && ctx.Err() == nil {
		s.wearNext = now.Add(wearRetry)
		s.log().Warn("Verschleiß der Laufwerke nicht prüfbar", "err", err)
	}
}

func (s *Service) checkWear(parent context.Context, now time.Time, n Notifier) error {
	ctx, cancel := context.WithTimeout(parent, wearTimeout)
	defer cancel()
	inv, err := s.Disks.Identify(ctx)
	if err != nil {
		return err
	}
	raw, _, err := s.Store.Setting(ctx, keyWear)
	if err != nil {
		return err
	}
	state := map[string]*wearDisk{}
	if raw != "" && (json.Unmarshal([]byte(raw), &state) != nil || state == nil) {
		s.log().Warn("Merker zum Verschleiß unlesbar, beginne neu")
		state = map[string]*wearDisk{}
	}
	names := map[string]string{}
	var due []smart.Target
	for _, d := range inv.Disks {
		if d.ByID == "" {
			continue
		}
		if old := state[d.ByID]; old != nil && now.Sub(time.Unix(old.Checked, 0)).Abs() < wearAge {
			continue
		}
		names[d.ByID] = d.Label()
		due = append(due, smart.Target{ByID: d.ByID, Serial: d.Serial})
	}
	if len(due) == 0 {
		return nil
	}
	looks, err := s.looks(ctx)
	if err != nil {
		return err
	}
	reports, err := s.health().CheckMany(ctx, due)
	if len(reports) == 0 && err != nil {
		return err
	}
	var found []wearNote
	changed := false
	for _, t := range due {
		r := reports[t.ByID]
		// Schlafende Laufwerke liefern nur alte Werte: beim nächsten Mal wieder.
		if r == nil || r.Standby {
			continue
		}
		d := state[t.ByID]
		if d == nil {
			d = &wearDisk{}
			state[t.ByID] = d
		}
		name := names[t.ByID]
		if l := looks[t.ByID]; l.Name != "" {
			name = l.Name
		}
		found = append(found, d.check(name, r, now)...)
		changed = true
	}
	if !changed {
		return nil
	}
	for id, d := range state {
		if d == nil || now.Sub(time.Unix(d.Checked, 0)) > wearForget {
			delete(state, id)
		}
	}
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	// Erst merken, dann melden: Ohne Merker käme dieselbe Meldung stündlich.
	if err := s.Store.SetSetting(parent, keyWear, string(b)); err != nil {
		return err
	}
	for _, v := range found {
		s.notify(parent, n, v.level, v.title, v.text)
	}
	return nil
}
