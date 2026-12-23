package system

import (
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	h, err := OpenHistory(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	when := time.Date(2026, 1, 1, 12, 10, 0, 0, time.UTC)
	for i, ago := range []time.Duration{32 * 24 * time.Hour, 5 * 24 * time.Hour, 5 * time.Minute, 0} {
		v := HostMeasurement(Stats{CPUPercent: float64(i * 10), Net: []NetRate{{RxBytesPerSec: 5}, {RxBytesPerSec: 10}}})
		if err := h.Record(ctx, when.Add(-ago), []Measurement{v, {Source: "vm:1", Name: "Gast"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	h, err = OpenHistory(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	day, err := h.Series(ctx, when, 1, "host")
	if err != nil || len(day.Sources) != 2 || len(day.Points) != 1 || *day.Points[0].CPU != 25 || *day.Points[0].Rx != 15 {
		t.Fatal(day, err)
	}
	for _, days := range []int{7, 30} {
		v, err := h.Series(ctx, when, days, "vm:1")
		if err != nil || len(v.Points) != 2 || v.Points[0].CPU != nil {
			t.Fatal(v, err)
		}
	}
	var n int
	if err := h.db.QueryRow("SELECT COUNT(*) FROM samples").Scan(&n); err != nil || n != 6 {
		t.Fatal(n, err)
	}
}

func TestHistoryClockJump(t *testing.T) {
	ctx := t.Context()
	h, err := OpenHistory(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	at := time.Date(2026, 1, 1, 12, 10, 0, 0, time.UTC)
	for _, offset := range []time.Duration{0, 365 * 24 * time.Hour, -365 * 24 * time.Hour, 5 * time.Minute} {
		if err = h.Record(ctx, at.Add(offset), []Measurement{{Source: "host"}}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err = h.db.QueryRow("SELECT COUNT(*) FROM samples WHERE source='host' AND at=?", at.Unix()).Scan(&n); err != nil || n != 1 {
		t.Fatal("Zeitsprung hat Messwerte entfernt", n, err)
	}
}

func TestHistorySourceSelection(t *testing.T) {
	ctx := t.Context()
	h, err := OpenHistory(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	at := time.Date(2026, 1, 1, 12, 10, 0, 0, time.UTC)
	if err := h.Record(ctx, at.Add(-48*time.Hour), []Measurement{{Source: "app:x", Name: "Archiv"}, {Source: "vm:1", Name: "Alt"}}); err != nil {
		t.Fatal(err)
	}
	if err := h.Record(ctx, at, []Measurement{{Source: "vm:1", Name: "Neu"}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		days  int
		count int
	}{{1, 1}, {7, 2}, {30, 2}} {
		v, err := h.Series(ctx, at, tc.days, "vm:1")
		if err != nil || len(v.Sources) != tc.count || v.Sources[tc.count-1].Name != "Neu" {
			t.Fatal(tc, v.Sources, err)
		}
	}
}

// BenchmarkHistoryMonth simuliert einen vollständig erfassten Monat mit 50 Quellen.
func BenchmarkHistoryMonth(b *testing.B) {
	ctx := b.Context()
	h, err := OpenHistory(ctx, b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()
	when := time.Date(2026, 1, 1, 12, 10, 0, 0, time.UTC)
	_, err = h.db.ExecContext(ctx, `WITH RECURSIVE n(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM n WHERE i<8639),
 s(j) AS (VALUES(1) UNION ALL SELECT j+1 FROM s WHERE j<50)
 INSERT INTO samples SELECT ?-300*i, 'app:'||j, 'App '||j, 0.1, 150000, NULL, NULL FROM n,s`, when.Unix())
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		v, err := h.Series(ctx, when, 30, "app:8")
		if err != nil || len(v.Sources) != 50 || len(v.Points) < 120 {
			b.Fatal(len(v.Sources), len(v.Points), err)
		}
	}
}
