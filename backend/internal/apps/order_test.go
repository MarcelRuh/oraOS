package apps

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/store"
	"oraos/internal/sysexec"
)

// composeLog merkt sich Start und Stopp je App und kann beides ablehnen.
type composeLog struct {
	mu    sync.Mutex
	inner sysexec.Runner
	calls []string
	fail  string
}

func (r *composeLog) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	args := c.Args()
	if len(args) > 3 && args[0] == "compose" {
		action := ""
		for _, a := range args {
			if a == "start" || a == "stop" || a == "up" {
				action = a
			}
		}
		if action != "" {
			call := action + " " + strings.TrimPrefix(args[2], "oraos-")
			r.mu.Lock()
			r.calls = append(r.calls, call)
			fail := r.fail != "" && strings.HasSuffix(call, " "+r.fail)
			r.mu.Unlock()
			if fail {
				return sysexec.Result{ExitCode: 1}, errGone
			}
			return sysexec.Result{}, nil
		}
	}
	return r.inner.Run(ctx, c)
}

func (r *composeLog) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.calls
	r.calls = nil
	return out
}

func newOrderEnv(t *testing.T) (*env, *composeLog) {
	t.Helper()
	e, d := newUsageEnv(t, nil, "db", "web", "wiki")
	addUsageApp(t, e, store.App{ID: "aus", Name: "aus", State: StateStopped})
	r := &composeLog{inner: d}
	e.s.Run = r
	e.s.order.wait = func(ctx context.Context, _ time.Duration) bool { return ctx.Err() == nil }
	return e, r
}

func TestAutostartOrder(t *testing.T) {
	e, r := newOrderEnv(t)
	ctx := context.Background()

	// Ausgeschaltet ändert sich am Neustart nichts.
	if err := e.s.PreparePower(ctx); err != nil || len(r.take()) != 0 {
		t.Fatalf("ohne Startreihenfolge angehalten: %v", err)
	}
	if _, err := e.s.SetAutostart(ctx, user, AutostartOptions{Enabled: true}); status(err) != 403 {
		t.Fatalf("Benutzer: %v", err)
	}
	for _, o := range []AutostartOptions{{DelaySeconds: -1}, {DelaySeconds: 301}, {Order: []string{"web", "web"}}, {Order: []string{"fremd"}}} {
		if _, err := e.s.SetAutostart(ctx, admin, o); status(err) != 400 {
			t.Errorf("%+v: %v", o, err)
		}
	}
	got, err := e.s.SetAutostart(ctx, admin, AutostartOptions{Enabled: true, DelaySeconds: 3, Order: []string{"wiki", "db"}})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, a := range got.Apps {
		ids = append(ids, a.ID)
	}
	if !got.Enabled || got.DelaySeconds != 3 || len(ids) != 4 || ids[0] != "wiki" || ids[1] != "db" {
		t.Fatalf("gespeichert: %+v", got)
	}

	if err := e.s.PreparePower(ctx); err != nil {
		t.Fatal(err)
	}
	if want := []string{"stop web", "stop db", "stop wiki"}; !reflect.DeepEqual(r.take(), want) {
		t.Fatal("falsche Reihenfolge beim Anhalten")
	}
	if a, _ := e.st.AppByID(ctx, "web"); a.State != StateRunning || !e.s.isBusy("web") {
		t.Fatalf("web: %s, belegt %v", a.State, e.s.isBusy("web"))
	}

	// Neustart: Die Belegung ist weg, die Vormerkung nicht.
	e.s.busy = nil
	e.s.startPending(ctx)
	if want := []string{"start wiki", "start db", "start web"}; !reflect.DeepEqual(r.take(), want) {
		t.Fatal("falsche Reihenfolge beim Start")
	}
	if p := e.s.pendingStart(ctx); len(p.Apps) != 0 || e.s.isBusy("web") {
		t.Fatalf("Vormerkung bleibt: %+v", p)
	}
}

func TestAutostartKeepsForeignLock(t *testing.T) {
	e, r := newOrderEnv(t)
	ctx := context.Background()
	if _, err := e.s.SetAutostart(ctx, admin, AutostartOptions{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.PreparePower(ctx); err != nil {
		t.Fatal(err)
	}
	r.take()
	e.s.busy = map[string]string{"db": "backup"}
	e.s.startPending(ctx)
	if slices.Contains(r.take(), "start db") || !e.s.isBusy("db") {
		t.Fatal("fremde Belegung übergangen")
	}
	if p := e.s.pendingStart(ctx); !reflect.DeepEqual(p.Apps, []string{"db"}) {
		t.Fatalf("Vormerkung: %+v", p)
	}
	e.s.release("db")
	e.s.startPending(ctx)
	if !reflect.DeepEqual(r.take(), []string{"start db"}) {
		t.Fatal("db nicht nachgeholt")
	}
}

func TestAutostartFailureContinues(t *testing.T) {
	e, r := newOrderEnv(t)
	ctx := context.Background()
	if _, err := e.s.SetAutostart(ctx, admin, AutostartOptions{Enabled: true, Order: []string{"db"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.PreparePower(ctx); err != nil {
		t.Fatal(err)
	}
	r.take()
	e.s.busy, r.fail = nil, "db"
	e.s.startPending(ctx)
	if got := r.take(); !slices.Contains(got, "start web") || !slices.Contains(got, "start wiki") {
		t.Fatalf("Start bricht ab: %v", got)
	}
	if a, _ := e.st.AppByID(ctx, "db"); a.State != StateError || a.Message == "" {
		t.Fatalf("db: %+v", a)
	}
}

func TestAutostartDependencies(t *testing.T) {
	e, r := newOrderEnv(t)
	ctx := t.Context()
	set := func(deps map[string][]string) (Autostart, error) {
		return e.s.SetAutostart(ctx, admin, AutostartOptions{Enabled: true, Order: []string{"web", "wiki", "db"}, Dependencies: deps})
	}
	for name, tc := range map[string]struct {
		deps map[string][]string
		code string
	}{
		"fremd":       {map[string][]string{"web": {"fremd"}}, "invalid_dependencies"},
		"fremde App":  {map[string][]string{"fremd": {"web"}}, "invalid_dependencies"},
		"sich selbst": {map[string][]string{"web": {"web"}}, "invalid_dependencies"},
		"doppelt":     {map[string][]string{"web": {"db", "db"}}, "invalid_dependencies"},
		"Kreis":       {map[string][]string{"web": {"db"}, "db": {"wiki"}, "wiki": {"web"}}, "dependency_cycle"},
	} {
		if _, err := set(tc.deps); status(err) != 400 || codeOf(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	got, err := set(map[string][]string{"web": {"db"}, "wiki": {}})
	if err != nil {
		t.Fatal(err)
	}
	// Die Voraussetzung rückt vor, obwohl sie in der Reihenfolge hinten steht.
	if got.Apps[0].ID != "db" || got.Apps[1].ID != "web" || !reflect.DeepEqual(got.Apps[1].Dependencies, []string{"db"}) || got.Apps[0].Dependencies == nil {
		t.Fatalf("%+v", got.Apps)
	}
	// Ohne Angabe bleiben die Voraussetzungen erhalten.
	if got, err = set(nil); err != nil || got.Apps[0].ID != "db" {
		t.Fatalf("%+v, %v", got.Apps, err)
	}
	if err := e.s.PreparePower(ctx); err != nil {
		t.Fatal(err)
	}
	if calls := r.take(); !reflect.DeepEqual(calls, []string{"stop wiki", "stop web", "stop db"}) {
		t.Fatalf("Anhalten: %v", calls)
	}
}

func TestAutostartAfterPowerLoss(t *testing.T) {
	e, r := newOrderEnv(t)
	ctx := t.Context()
	boot, up := "a", time.Minute
	e.s.order.boot = func() (string, time.Duration) { return boot, up }
	if _, err := e.s.SetAutostart(ctx, admin, AutostartOptions{Enabled: true, Order: []string{"wiki", "web", "db"},
		Dependencies: map[string][]string{"web": {"db"}}}); err != nil {
		t.Fatal(err)
	}
	step := func(name string, want ...string) {
		t.Helper()
		e.s.checkBoot(ctx)
		e.s.startPending(ctx)
		if got := r.take(); !slices.Equal(got, want) {
			t.Fatalf("%s: %v, erwartet %v", name, got, want)
		}
		if p := e.s.pendingStart(ctx); len(p.Apps) != 0 || e.s.isBusy("web") {
			t.Fatalf("%s: noch vorgemerkt %v", name, p.Apps)
		}
	}
	step("erster Start von oraOS")
	step("nur orad neu gestartet")
	boot = "b"
	// db ist nur Voraussetzung und wird nicht unterbrochen.
	step("Stromausfall", "stop web", "start wiki", "start db", "start web")
	boot, up = "c", time.Hour
	step("orad startet viel später")

	// Geplanter Neustart: Die Apps sind schon geordnet angehalten.
	if err := e.s.PreparePower(ctx); err != nil {
		t.Fatal(err)
	}
	r.take()
	boot, up = "d", time.Minute
	step("geplanter Neustart", "start wiki", "start db", "start web")

	if _, err := e.s.SetAutostart(ctx, admin, AutostartOptions{Order: []string{}}); err != nil {
		t.Fatal(err)
	}
	boot = "e"
	step("ausgeschaltet")
}
