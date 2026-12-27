package apps

import (
	"testing"
	"time"

	"oraos/internal/fakesys"
)

func TestAvailabilityLimits(t *testing.T) {
	h := newHealthEnv(t)
	ctx := t.Context()
	if err := h.s.SetCare(ctx, admin, "nextcloud", Care{AutoRestart: true}); err != nil {
		t.Fatal(err)
	}
	tick := func(n int) {
		for range n {
			h.sick()
			h.s.sampleCare(ctx)
			h.check(1)
		}
	}
	tick(3)
	h.restarts(0)
	h.set(fakesys.Container{State: "exited", ExitCode: 0})
	h.s.sampleCare(ctx)
	h.check(1)
	tick(3)
	h.restarts(0)
	tick(1)
	h.restarts(1)
	tick(9)
	h.restarts(1)
	tick(1)
	h.restarts(2)
	tick(15)
	h.restarts(2)
	if _, allowed := h.s.restartBudget(ctx, "nextcloud"); allowed {
		t.Fatal("Budget")
	}
	if err := h.s.SetCare(ctx, admin, "nextcloud", Care{}); err != nil {
		t.Fatal(err)
	}
	if err := h.s.SetHealth(ctx, admin, "nextcloud", false); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.now = h.now.Add(time.Hour)
	h.mu.Unlock()
	tick(5)
	h.restarts(2)
}

func TestUpdateProbe(t *testing.T) {
	h := newHealthEnv(t)
	ctx := t.Context()
	h.mustDone(t)(h.s.Action(ctx, admin, "nextcloud", "update"))
	app, err := h.st.AppByID(ctx, "nextcloud")
	if err != nil {
		t.Fatal(err)
	}
	// Eine kurz vor dem Update gestartete Probe ist kein Beleg für den Erfolg.
	h.s.checkUpdated(ctx, app, h.s.now().Add(-time.Second), "healthy")
	h.s.checkUpdated(ctx, app, h.s.now(), "starting")
	h.mu.Lock()
	h.now = h.now.Add(6 * time.Minute)
	h.mu.Unlock()
	before := len(h.notes.msgs)
	h.s.checkUpdated(ctx, app, h.s.now(), "unhealthy")
	h.s.checkUpdated(ctx, app, h.s.now(), "unreachable")
	if len(h.notes.msgs) != before+1 {
		t.Fatal(h.notes.msgs)
	}
	h.s.watchUpdate(app.ID)
	h.s.checkUpdated(ctx, app, h.s.now(), "healthy")
	h.mu.Lock()
	h.now = h.now.Add(6 * time.Minute)
	h.mu.Unlock()
	h.s.checkUpdated(ctx, app, h.s.now(), "unreachable")
	if len(h.notes.msgs) != before+1 {
		t.Fatal("spurious alert")
	}
}
