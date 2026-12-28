package system

import (
	"testing"
	"time"
)

func TestHistorySaverBatches(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	h, err := OpenHistory(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	saverOn.Store(true)
	t.Cleanup(func() { saverOn.Store(false) })
	count := func() (n int) {
		if err := h.db.QueryRow("SELECT COUNT(*) FROM samples").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	at, cpu := time.Unix(1800000000, 0), 10.0
	record := func() {
		at = at.Add(5 * time.Minute)
		if err := h.Record(ctx, at, []Measurement{{Source: "host", Name: "oraOS", CPU: &cpu}}); err != nil {
			t.Fatal(err)
		}
	}
	for range historyBatch - 1 {
		record()
	}
	if n := count(); n != 0 {
		t.Fatal("zu früh geschrieben", n)
	}
	if record(); count() != historyBatch {
		t.Fatal("nicht gesammelt geschrieben")
	}
	// Eine Abfrage zeigt auch noch nicht geschriebene Messungen.
	record()
	if s, err := h.Series(ctx, at, 1, "host"); err != nil || len(s.Points) == 0 || count() != historyBatch+1 {
		t.Fatal(s, err)
	}
	record()
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if h, err = OpenHistory(ctx, dir); err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if n := count(); n != historyBatch+2 {
		t.Fatal("beim Beenden verloren", n)
	}
	// Ohne Sparmodus wird sofort geschrieben.
	saverOn.Store(false)
	if record(); count() != historyBatch+3 {
		t.Fatal("verzögert")
	}
}
