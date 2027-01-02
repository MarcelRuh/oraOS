package system

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestPowerBufferedWhileReadingUsage(t *testing.T) {
	ctx := t.Context()
	h, err := OpenHistory(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	now := time.Date(2026, 1, 1, 12, 10, 0, 0, time.UTC)
	system := powerReading(42, "system")
	h.recordPower(now.Add(-2*time.Second), now, system, system)
	if _, err := h.Summary(ctx, now, "host"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Series(ctx, now, 1, "host"); err != nil {
		t.Fatal(err)
	}
	data, err := h.PowerHistory(ctx, now, 1, "system")
	if err != nil || data.Today.Seconds != 2 {
		t.Fatalf("Puffer: %+v %v", data, err)
	}
	var rows int
	if err := h.db.QueryRow("SELECT COUNT(*) FROM power_samples").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("Lesen anderer Statistiken löste Schreibzugriff aus: %d %v", rows, err)
	}
}

func TestBackgroundPower(t *testing.T) {
	ctx := t.Context()
	h, err := OpenHistory(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	root := t.TempDir()
	const zone = "class/powercap/intel-rapl:0/"
	write(t, root, zone+"name", "package-0")
	write(t, root, zone+"energy_uj", "10000000")
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := start
	sm := NewSampler(&Service{SysRoot: root, ProcRoot: root, nowFn: func() time.Time { return now }})
	sm.SetPowerHistory(h)
	for _, value := range []string{"70000000", "130000000", "190000000"} {
		now = now.Add(6 * time.Second)
		write(t, root, zone+"energy_uj", value)
		sm.backgroundPower()
	}
	if !sm.at.Equal(start) {
		t.Fatal("Hintergrundmessung ändert den Live-Takt")
	}
	checkPower(t, sm.Latest(), "cpu", 10)
	data, err := h.PowerHistory(ctx, now, 1, "")
	if err != nil || data.Scope != "cpu" || data.Today.Seconds != 12 || *data.Today.AverageWatts != 10 {
		t.Fatalf("%+v %v", data, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := h.flush(canceled, true); err == nil {
		t.Fatal("Abbruch erwartet")
	}
	if err := h.flush(ctx, true); err != nil {
		t.Fatal(err)
	}
	data, err = h.PowerHistory(ctx, now, 1, "")
	if err != nil || data.Today.Seconds != 12 {
		t.Fatalf("Nach erneutem Schreiben: %+v %v", data, err)
	}
}

func TestPowerLocalDay(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range []time.Time{time.Date(2026, 3, 29, 0, 0, 0, 0, loc), time.Date(2026, 10, 25, 0, 0, 0, 0, loc)} {
		h, err := OpenHistory(t.Context(), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		now := day.AddDate(0, 0, 1).Add(-time.Minute)
		cpu := powerReading(42, "cpu")
		h.recordPower(day.Add(-2*time.Second), day.Add(4*time.Second), cpu, cpu)
		h.recordPower(now.Add(-2*time.Second), now, cpu, cpu)
		d, err := h.PowerHistory(t.Context(), now, 1, "cpu")
		if err != nil || d.Today.Seconds != 6 || *d.Today.AverageWatts != 42 {
			t.Fatalf("%v: %+v %v", day, d, err)
		}
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPowerHistoryScopeDurationMidnightAndReopen(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	h, err := OpenHistory(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("Test", 3600))
	cpu := &PowerReading{Scope: "cpu", Watts: 40}
	high := &PowerReading{Scope: "cpu", Watts: 100}
	system := &PowerReading{Scope: "system", Watts: 140}
	add := func(from, to int, a, b *PowerReading) {
		h.recordPower(now.Add(time.Duration(from)*time.Second), now.Add(time.Duration(to)*time.Second), a, b)
	}
	add(-2, 4, cpu, cpu)
	add(4, 6, cpu, high)
	add(6, 8, high, system)
	add(8, 10, system, system)
	add(10, 12, system, nil)
	add(12, 14, nil, cpu)
	add(14, 32, cpu, cpu)
	check := func() {
		t.Helper()
		d, err := h.PowerHistory(ctx, now.Add(time.Minute), 1, "cpu")
		if err != nil || len(d.Points) != 2 || d.Points[0].Watts != 40 || d.Points[1].Watts != 60 || d.Today.Seconds != 6 || *d.Today.AverageWatts != 60 || *d.Today.PeakWatts != 100 || math.Abs(*d.Today.KWh-0.0001) > 1e-10 {
			t.Fatalf("cpu: %+v %v", d, err)
		}
		s, err := h.PowerHistory(ctx, now.Add(time.Minute), 30, "system")
		if err != nil || len(s.Points) != 1 || *s.Today.AverageWatts != 140 || s.Today.Seconds != 2 {
			t.Fatalf("system: %+v %v", s, err)
		}
		empty, err := h.PowerHistory(ctx, now.Add(time.Minute), 7, "platform")
		if err != nil || empty.Points == nil || len(empty.Points) != 0 || empty.Today.KWh != nil {
			t.Fatalf("empty: %+v %v", empty, err)
		}
	}
	check()
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	h, err = OpenHistory(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	check()
	add(32, 34, cpu, cpu)
	if err := h.flush(ctx, true); err != nil {
		t.Fatal(err)
	}
	d, err := h.PowerHistory(ctx, now.Add(time.Minute), 7, "cpu")
	if err != nil || d.Today.Seconds != 8 || *d.Today.AverageWatts != 55 {
		t.Fatalf("combined: %+v %v", d, err)
	}
}
