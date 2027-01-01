package api

import (
	"testing"
	"time"

	"oraos/internal/system"
)

func TestHistoryCachedStatsAtSlotBoundary(t *testing.T) {
	ctx := t.Context()
	h, err := system.OpenHistory(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	sys := &system.Service{History: h, ProcRoot: t.TempDir(), SysRoot: t.TempDir()}
	sampler := system.NewSampler(sys)
	cached := sampler.Latest()
	// Der Timer ist eine Intervallgrenze weiter als die Messung im Cache.
	at := cached.At.Truncate(5 * time.Minute).Add(5 * time.Minute)
	if err := h.Record(ctx, at.Add(-5*time.Minute), []system.Measurement{system.HostMeasurement(cached)}); err != nil {
		t.Fatal(err)
	}
	s := New(Deps{System: sys, Sampler: sampler, Now: func() time.Time { return at }})
	s.recordUsage(ctx)
	got, err := h.Summary(ctx, at, "host")
	if err != nil || got.Samples != 2 {
		t.Fatalf("Messpunkte %d statt 2, Fehler %v", got.Samples, err)
	}
}
