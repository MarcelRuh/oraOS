package apps

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/fakesys"
	"oraos/internal/sysexec"
)

// healthEnv ist eine laufende App mit eingeschalteter Prüfung.
type healthEnv struct {
	*env
	t     *testing.T
	notes *recNotifier

	mu      sync.Mutex
	now     time.Time
	actions []string
}

func (h *healthEnv) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if a := c.Args(); len(a) > 2 && a[0] == "container" && slices.Contains([]string{"start", "stop", "restart"}, a[1]) {
		h.mu.Lock()
		h.actions = append(h.actions, a[1]+" "+a[len(a)-1])
		h.mu.Unlock()
	}
	return h.run.Run(ctx, c)
}

func newHealthEnv(t *testing.T) *healthEnv {
	t.Helper()
	h := &healthEnv{env: newEnv(t), t: t, notes: &recNotifier{}, now: time.Unix(1_800_000_000, 0)}
	h.mustDone(t)(h.s.Install(context.Background(), admin, InstallInput{CatalogID: "nextcloud", Pool: "tank", Settings: settingsFor["nextcloud"]}))
	h.s.Run, h.s.Notify = h, h.notes
	h.s.Now = func() time.Time { h.mu.Lock(); defer h.mu.Unlock(); return h.now }
	if err := h.s.SetHealth(context.Background(), admin, "nextcloud", true); err != nil {
		t.Fatal(err)
	}
	return h
}

// check prüft n-mal im Abstand einer Minute.
func (h *healthEnv) check(n int) {
	h.t.Helper()
	for range n {
		h.mu.Lock()
		h.now = h.now.Add(healthEvery)
		h.mu.Unlock()
		h.s.checkHealth(context.Background())
		h.s.wg.Wait()
	}
}

func (h *healthEnv) set(c fakesys.Container) { h.fs.SetContainer("oraos-nextcloud", c) }

func (h *healthEnv) sick() { h.set(fakesys.Container{State: "running", Health: "unhealthy"}) }

// restarts prüft die Anzahl der Eingriffe; andere als „restart“ gibt es nie.
func (h *healthEnv) restarts(want int) {
	h.t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, a := range h.actions {
		if a != "restart "+fakesys.DockerID("oraos-nextcloud-app-1") {
			h.t.Fatalf("unerwarteter Eingriff: %v", h.actions)
		}
	}
	if len(h.actions) != want {
		h.t.Fatalf("Neustarts = %d, erwartet %d", len(h.actions), want)
	}
}

func (h *healthEnv) state() AutoHealth {
	h.t.Helper()
	return h.app(h.t, "nextcloud").HealthCheck
}

func TestHealthOff(t *testing.T) {
	h := newHealthEnv(t)
	ctx := context.Background()
	if err := h.s.SetHealth(ctx, user, "nextcloud", false); status(err) != 403 {
		t.Fatalf("Benutzer: %v", err)
	}
	if err := h.s.SetHealth(ctx, admin, "gibtsnicht", true); status(err) != 404 {
		t.Fatalf("unbekannte App: %v", err)
	}
	if err := h.s.SetHealth(ctx, admin, "nextcloud", false); err != nil {
		t.Fatal(err)
	}
	h.sick()
	h.check(10)
	h.restarts(0)
}

func TestHealthRestartsAfterThreeChecks(t *testing.T) {
	h := newHealthEnv(t)
	h.sick()
	h.check(2)
	h.set(fakesys.Container{State: "running", Health: "healthy"})
	h.check(1) // einmal gut: zählt neu
	h.sick()
	h.check(2)
	h.restarts(0)
	h.check(1)
	h.restarts(1)
	if got := h.state(); got.Restarts != 1 || got.LastRestart != h.s.now().Unix() || got.GaveUp || !got.Enabled {
		t.Fatalf("Stand = %+v", got)
	}
	if len(h.notes.msgs) != 1 || !strings.Contains(h.notes.msgs[0], "oraos-nextcloud-app-1") {
		t.Fatalf("Meldungen = %v", h.notes.msgs)
	}
	h.check(10) // läuft wieder
	h.restarts(1)
}

func TestHealthThrottleAndGiveUp(t *testing.T) {
	h := newHealthEnv(t)
	h.sick()
	h.check(3)
	h.restarts(1)

	// Neustarts helfen nicht: Die Pausen werden länger.
	h.sick()
	h.check(4)
	h.restarts(1)
	h.check(1)
	h.restarts(2)

	// Ein neu gestartetes oraOS kennt die Bremse noch.
	h.s.health = healthState{}
	h.sick()
	h.check(14)
	h.restarts(2)
	h.check(1)
	h.restarts(3)

	h.sick()
	h.check(14)
	if h.state().GaveUp {
		t.Fatal("zu früh aufgegeben")
	}
	h.check(60)
	h.restarts(3)
	if got := h.state(); !got.GaveUp || got.Restarts != 3 {
		t.Fatalf("Stand = %+v", got)
	}
	if n := len(h.notes.msgs); n != 4 || !strings.HasPrefix(h.notes.msgs[3], "App braucht Hilfe") {
		t.Fatalf("Meldungen = %v", h.notes.msgs)
	}
}

func TestHealthCountsAnew(t *testing.T) {
	ctx := context.Background()
	for name, step := range map[string]func(h *healthEnv){
		"30 Minuten gut": func(h *healthEnv) {
			h.check(30)
			if h.state().Restarts != 1 {
				t.Error("zu früh neu gezählt")
			}
			h.check(1)
		},
		"neu gestartet": func(h *healthEnv) { h.mustDone(t)(h.s.Action(ctx, admin, "nextcloud", "restart")) },
		"eingeschaltet": func(h *healthEnv) {
			if err := h.s.SetHealth(ctx, admin, "nextcloud", true); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHealthEnv(t)
			h.sick()
			h.check(3)
			h.restarts(1)
			step(h)
			if got := h.state(); got != (AutoHealth{Enabled: true}) {
				t.Fatalf("Stand = %+v", got)
			}
		})
	}
}

// Startet ein Container noch, ist das kein Beweis für eine gesunde App.
func TestHealthStartingIsNotCalm(t *testing.T) {
	h := newHealthEnv(t)
	h.sick()
	h.check(3)
	h.set(fakesys.Container{State: "running", Health: "starting"})
	h.check(60)
	h.restarts(1)
	if got := h.state(); got.Restarts != 1 {
		t.Fatalf("Stand = %+v", got)
	}
}

func TestHealthRespectsStopped(t *testing.T) {
	h := newHealthEnv(t)
	h.mustDone(t)(h.s.Action(context.Background(), admin, "nextcloud", "stop"))
	for _, c := range []fakesys.Container{
		{State: "exited", ExitCode: 1, Restart: "no"},
		{State: "running", Health: "unhealthy"},
	} {
		h.set(c)
		h.check(5)
		h.restarts(0)
	}
}

func TestHealthExited(t *testing.T) {
	for name, tc := range map[string]struct {
		c    fakesys.Container
		want int
	}{
		"Absturz ohne Regel":        {fakesys.Container{State: "exited", ExitCode: 1, Restart: "no"}, 1},
		"mit Regel: angehalten":     {fakesys.Container{State: "exited", ExitCode: 1, Restart: "unless-stopped"}, 0},
		"fertig":                    {fakesys.Container{State: "exited", Restart: "no"}, 0},
		"docker stop":               {fakesys.Container{State: "exited", ExitCode: 143, Restart: "no"}, 0},
		"docker stop, hart beendet": {fakesys.Container{State: "exited", ExitCode: 137, Restart: "no"}, 0},
		"nur angelegt":              {fakesys.Container{State: "created", Restart: "no"}, 0},
		"pausiert":                  {fakesys.Container{State: "paused", Restart: "no"}, 0},
		"Docker startet neu":        {fakesys.Container{State: "restarting", ExitCode: 1, Restart: "always"}, 0},
		"ohne Prüfung im Image":     {fakesys.Container{State: "running"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHealthEnv(t)
			h.set(tc.c)
			h.check(4)
			h.restarts(tc.want)
		})
	}
}

func TestHealthSkipsBusy(t *testing.T) {
	h := newHealthEnv(t)
	h.sick()
	h.check(2)
	if err := h.s.acquire("nextcloud", "backup"); err != nil {
		t.Fatal(err)
	}
	h.check(5)
	h.s.release("nextcloud")
	h.restarts(0)
	h.check(2) // nach der Sicherung zählt es neu
	h.restarts(0)
	h.check(1)
	h.restarts(1)
}

func TestHealthForgotten(t *testing.T) {
	h := newHealthEnv(t)
	h.s.forgetHealth(context.Background(), "nextcloud")
	raw, _, err := h.st.Setting(context.Background(), settingHealth)
	if err != nil || raw != "{}" {
		t.Fatalf("Einstellung = %q, %v", raw, err)
	}
}

func TestWithDependents(t *testing.T) {
	vpn := listedContainer{ID: "vpn", State: "running", Networks: "app_default"}
	dl := listedContainer{ID: "dl", State: "running"}
	off := listedContainer{ID: "off", State: "exited"}
	web := listedContainer{ID: "web", State: "running", Networks: "app_default"}
	all := []listedContainer{dl, off, web, vpn}
	ids := func(cs []listedContainer) (out []string) {
		for _, c := range cs {
			out = append(out, c.ID)
		}
		return
	}
	for name, tc := range map[string]struct {
		bad  []listedContainer
		want []string
	}{
		"Netzgeber zieht mit": {[]listedContainer{vpn}, []string{"vpn", "dl"}},
		"Netzgeber zuerst":    {[]listedContainer{dl, vpn}, []string{"vpn", "dl"}},
		"Mitbenutzer allein":  {[]listedContainer{dl}, []string{"dl"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := ids(withDependents(tc.bad, all)); !slices.Equal(got, tc.want) {
				t.Fatalf("%v, erwartet %v", got, tc.want)
			}
		})
	}
}
