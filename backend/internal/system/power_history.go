package system

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"math"
	"sort"
	"time"
)

// Pro Messbereich zählen nur die Zeiten zwischen gültigen Werten.
// Das Fünf-Minuten-Raster entspricht dem übrigen Ressourcenverlauf.
type powerSlot struct {
	At    int64
	Scope string
}

type powerBucket struct {
	Seconds     float64
	WattSeconds float64
	Last        int64
	Peak        float64
}

func (b *powerBucket) add(v powerBucket) {
	b.Seconds += v.Seconds
	b.WattSeconds += v.WattSeconds
	b.Last = max(b.Last, v.Last)
	b.Peak = max(b.Peak, v.Peak)
}

func (h *History) recordPower(start, end time.Time, last, reading *PowerReading) {
	if reading == nil || last == nil || last.Scope != reading.Scope || !(reading.Watts > 0 && reading.Watts < 100000) {
		return
	}
	// Bei Standby, Uhrkorrektur oder Lücken keine Energie hochrechnen.
	dt := end.Sub(start)
	wall := end.Round(0).Sub(start.Round(0))
	if dt <= 0 || dt > 10*time.Second || wall <= 0 || wall > 10*time.Second || math.Abs((wall-dt).Seconds()) > 0.1 {
		return
	}
	h.powerMu.Lock()
	defer h.powerMu.Unlock()
	if h.power == nil {
		h.power = make(map[powerSlot]powerBucket)
	}
	if len(h.power) >= 3*288*30 {
		cutoff := end.Add(-30 * 24 * time.Hour).Unix()
		for k := range h.power {
			if k.At < cutoff {
				delete(h.power, k)
			}
		}
	}
	for start.Before(end) {
		boundary := start.Truncate(5 * time.Minute)
		slot := powerSlot{boundary.Unix(), reading.Scope}
		stop := boundary.Add(5 * time.Minute)
		if end.Before(stop) {
			stop = end
		}
		seconds := stop.Sub(start).Seconds()
		b := h.power[slot]
		b.add(powerBucket{Seconds: seconds, WattSeconds: seconds * reading.Watts, Last: stop.UnixMilli(), Peak: reading.Watts})
		h.power[slot] = b
		start = stop
	}
}

// Der Sampler wartet nie auf SQLite. Während des Schreibens eingehende
// Messungen landen im nächsten Puffer. Bei Fehlern beide Puffer vereinen.
func (h *History) takePower() map[powerSlot]powerBucket {
	h.powerMu.Lock()
	defer h.powerMu.Unlock()
	batch := h.power
	h.power = nil
	return batch
}

func (h *History) restorePower(batch map[powerSlot]powerBucket) {
	h.powerMu.Lock()
	defer h.powerMu.Unlock()
	if h.power == nil {
		h.power = batch
		return
	}
	for k, v := range batch {
		b := h.power[k]
		b.add(v)
		h.power[k] = b
	}
}

func writePower(ctx context.Context, tx *sql.Tx, batch map[powerSlot]powerBucket) error {
	for k, b := range batch {
		_, err := tx.ExecContext(ctx, `INSERT INTO power_samples (at,scope,seconds,watt_seconds,peak,last_ms)
     VALUES(?,?,?,?,?,?) ON CONFLICT(at,scope) DO UPDATE SET
     seconds=seconds+excluded.seconds, watt_seconds=watt_seconds+excluded.watt_seconds,
     peak=max(peak,excluded.peak),last_ms=max(last_ms,excluded.last_ms)`, k.At, k.Scope, b.Seconds, b.WattSeconds, b.Peak, b.Last)
		if err != nil {
			return err
		}
	}
	return nil
}

type PowerPoint struct {
	At    int64   `json:"at"`
	Watts float64 `json:"watts"`
}
type PowerDay struct {
	Seconds      float64  `json:"seconds"`
	AverageWatts *float64 `json:"averageWatts,omitempty"`
	PeakWatts    *float64 `json:"peakWatts,omitempty"`
	KWh          *float64 `json:"kWh,omitempty"`
}
type PowerHistory struct {
	Scope    string       `json:"scope"`
	From     int64        `json:"from"`
	Until    int64        `json:"until"`
	Interval int64        `json:"interval"`
	Points   []PowerPoint `json:"points"`
	Today    PowerDay     `json:"today"`
}

func (h *History) PowerHistory(ctx context.Context, now time.Time, days int, scope string) (PowerHistory, error) {
	if (days != 1 && days != 7 && days != 30) || (scope != "" && scope != "cpu" && scope != "system" && scope != "platform") {
		return PowerHistory{}, errors.New("invalid power history query")
	}
	interval := int64(300)
	switch days {
	case 7:
		interval = 1800
	case 30:
		interval = 7200
	}
	start := now.Add(-time.Duration(days) * 24 * time.Hour).Unix()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	result := PowerHistory{Scope: scope, From: start, Until: now.Unix(), Interval: interval, Points: []PowerPoint{}}
	// Am Tag der Zeitumstellung kann der lokale Tag mehr als 24 Stunden haben.
	from := min(start-start%300, midnight)
	bins := make(map[int64]powerBucket)
	var today powerBucket
	collect := func(slot powerSlot, b powerBucket) {
		if slot.Scope != result.Scope || slot.At > result.Until || b.Seconds <= 0 {
			return
		}
		if slot.At >= midnight {
			today.add(b)
		}
		if slot.At+300 <= start {
			return
		}
		at := slot.At - slot.At%interval
		merged := bins[at]
		merged.add(b)
		bins[at] = merged
	}
	// Während der Abfrage darf kein Puffer in die Datenbank wandern.
	h.mu.Lock()
	defer h.mu.Unlock()
	h.powerMu.Lock()
	pending := maps.Clone(h.power)
	h.powerMu.Unlock()
	if result.Scope == "" {
		var newest int64
		err := h.db.QueryRowContext(ctx, `SELECT last_ms,scope FROM power_samples WHERE at>=? AND at<=? ORDER BY last_ms DESC,scope LIMIT 1`, from, result.Until).Scan(&newest, &result.Scope)
		if err != nil && err != sql.ErrNoRows {
			return result, err
		}
		for slot, b := range pending {
			if slot.At >= from && b.Last > newest && slot.At <= result.Until {
				newest, result.Scope = b.Last, slot.Scope
			}
		}
		if result.Scope == "" {
			result.Scope = "cpu"
		}
	}
	rows, err := h.db.QueryContext(ctx, `SELECT at,seconds,watt_seconds,peak FROM power_samples WHERE at>=? AND at<=? AND scope=?`, from, result.Until, result.Scope)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		slot := powerSlot{Scope: result.Scope}
		var b powerBucket
		if err := rows.Scan(&slot.At, &b.Seconds, &b.WattSeconds, &b.Peak); err != nil {
			return result, err
		}
		collect(slot, b)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	for slot, b := range pending {
		collect(slot, b)
	}
	for at, b := range bins {
		result.Points = append(result.Points, PowerPoint{max(at, start), b.WattSeconds / b.Seconds})
	}
	sort.Slice(result.Points, func(i, j int) bool { return result.Points[i].At < result.Points[j].At })
	if today.Seconds > 0 {
		average, kwh := today.WattSeconds/today.Seconds, today.WattSeconds/3600000
		result.Today = PowerDay{today.Seconds, &average, &today.Peak, &kwh}
	}
	return result, nil
}
