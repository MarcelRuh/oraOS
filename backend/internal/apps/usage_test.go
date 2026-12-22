package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"oraos/internal/store"
	"oraos/internal/sysexec"
)

// testContainer ist ein Container des simulierten Docker-Dienstes.
type testContainer struct {
	n                   int // ergibt die ID
	project, state      string
	cpu, mem, processes string
}

func (c testContainer) id() string { return fmt.Sprintf("%064x", c.n) }

// usageDocker beantwortet docker ps und docker stats aus einer Liste und
// lehnt alles andere ab.
type usageDocker struct {
	mu         sync.Mutex
	containers []testContainer
	calls      []string
	measured   []string                             // an docker stats übergebene IDs
	onStats    func(d *usageDocker) (string, error) // ersetzt die nächste stats-Antwort
	psErr      error
	psOut      string // ersetzt die Zeilen aus containers
}

func (d *usageDocker) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if err := sysexec.Authorize(ctx, c); err != nil {
		return sysexec.Result{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	args := c.Args()
	d.calls = append(d.calls, args[0])
	switch args[0] {
	case "ps":
		if d.psErr != nil {
			return sysexec.Result{}, d.psErr
		}
		if d.psOut != "" {
			return sysexec.Result{Stdout: []byte(d.psOut)}, nil
		}
		var b strings.Builder
		for _, c := range d.containers {
			fmt.Fprintf(&b, "{\"id\":%q,\"state\":%q,\"project\":%q}\n", c.id(), c.state, c.project)
		}
		return sysexec.Result{Stdout: []byte(b.String())}, nil
	case "stats":
		ids := args[5:]
		d.measured = append(d.measured, ids...)
		if f := d.onStats; f != nil {
			d.onStats = nil
			out, err := f(d)
			return sysexec.Result{Stdout: []byte(out)}, err
		}
		var b strings.Builder
		for _, id := range ids {
			i := slices.IndexFunc(d.containers, func(c testContainer) bool { return c.id() == id })
			if i < 0 {
				return sysexec.Result{ExitCode: 1}, errGone
			}
			c := d.containers[i]
			fmt.Fprintf(&b, "{\"id\":%q,\"cpu\":%q,\"mem\":%q,\"pids\":%q}\n", id, c.cpu, c.mem, c.processes)
		}
		return sysexec.Result{Stdout: []byte(b.String())}, nil
	}
	return sysexec.Result{}, fmt.Errorf("unerwarteter Befehl: %s", c.String())
}

var errGone = &sysexec.ExitError{Cmd: "docker", Code: 1, Stderr: "No such container"}

// newUsageEnv legt Apps mit Compose-Datei an und ersetzt Docker.
func newUsageEnv(t *testing.T, containers []testContainer, ids ...string) (*env, *usageDocker) {
	t.Helper()
	e := newEnv(t)
	for _, id := range ids {
		addUsageApp(t, e, store.App{ID: id, Name: id, State: StateRunning})
	}
	d := &usageDocker{containers: containers}
	e.s.Run = d
	return e, d
}

func addUsageApp(t *testing.T, e *env, a store.App) {
	t.Helper()
	a.Ports, a.Settings = map[string]int{}, map[string]string{}
	if _, err := e.st.CreateApp(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	p, err := e.s.project(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p.File()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.File(), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// usageText fasst das Ergebnis lesbar zusammen ("-" = nicht gemessen).
func usageText(t *testing.T, s *Service) string {
	t.Helper()
	items, err := s.Usage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, u := range items {
		cpu, mem := "-", "-"
		if u.CPUPercent != nil {
			cpu = fmt.Sprint(*u.CPUPercent)
		}
		if u.MemoryBytes != nil {
			mem = fmt.Sprint(*u.MemoryBytes)
		}
		out = append(out, strings.Join([]string{u.ID, u.State, cpu, mem}, " "))
	}
	return strings.Join(out, "; ")
}

func TestUsage(t *testing.T) {
	const run = "running"
	tests := []struct {
		name       string
		apps       []string
		containers []testContainer
		want       string
		calls      string
	}{
		{name: "Keine Apps: kein Docker-Aufruf", containers: []testContainer{{1, "oraos-foo", run, "1.00%", "1MiB / 1GiB", "1"}}},
		{name: "Alle Container einer App zusammen", apps: []string{"foo"}, containers: []testContainer{
			{1, "oraos-foo", run, "150.10%", "1.5GiB / 7.6GiB", "9"},
			{2, "oraos-foo", run, "0.25%", "512KiB / 7.6GiB", "1"},
		}, want: "foo running 150.35 1611137024", calls: "ps stats"},
		{name: "Mehrere Apps, aber nur zwei Aufrufe", apps: []string{"a", "b", "c"}, containers: []testContainer{
			{1, "oraos-c", run, "3.00%", "3B / 1GiB", "1"},
			{2, "oraos-a", run, "1.00%", "1B / 1GiB", "1"},
			{3, "oraos-b", run, "2.00%", "2B / 1GiB", "1"},
		}, want: "a running 1 1; b running 2 2; c running 3 3", calls: "ps stats"},
		{name: "Fremde und ähnlich benannte Projekte zählen nicht", apps: []string{"foo"}, containers: []testContainer{
			{1, "oraos-foo", run, "1.00%", "1MiB / 1GiB", "1"},
			{2, "oraos-foo-bar", run, "50.00%", "9MiB / 1GiB", "1"},
			{3, "foo", run, "50.00%", "9MiB / 1GiB", "1"},
			{4, "nextcloud", run, "50.00%", "9MiB / 1GiB", "1"},
		}, want: "foo running 1 1048576", calls: "ps stats"},
		{name: "Echte Nullen bleiben Nullen", apps: []string{"foo"}, containers: []testContainer{
			{1, "oraos-foo", run, "0.00%", "0B / 7.6GiB", "1"},
		}, want: "foo running 0 0", calls: "ps stats"},
		{name: "Gestoppte App ohne Messung", apps: []string{"foo"}, containers: []testContainer{
			{1, "oraos-foo", "exited", "0.00%", "0B / 0B", "0"},
		}, want: "foo stopped - -", calls: "ps"},
		{name: "App ohne Container", apps: []string{"foo"}, want: "foo stopped - -", calls: "ps"},
		{name: "Teilweise laufend: nur laufende Container", apps: []string{"foo"}, containers: []testContainer{
			{1, "oraos-foo", run, "2.50%", "1KiB / 1GiB", "1"},
			{2, "oraos-foo", "exited", "0.00%", "0B / 0B", "0"},
		}, want: "foo partial 2.5 1024", calls: "ps stats"},
		{name: "Seit der Liste beendet: keine falsche Null", apps: []string{"foo"}, containers: []testContainer{
			{1, "oraos-foo", run, "0.00%", "0B / 0B", "0"},
		}, want: "foo running - -", calls: "ps stats"},
		{name: "Fehlender Teilwert: Summe fehlt, andere bleibt", apps: []string{"bar", "foo"}, containers: []testContainer{
			{1, "oraos-foo", run, "5.00%", "1MiB / 1GiB", "1"},
			{2, "oraos-foo", run, "--", "2MiB / 1GiB", "1"},
			{3, "oraos-bar", run, "5.00%", "-- / --", "--"},
		}, want: "bar running 5 -; foo running - 3145728", calls: "ps stats"},
		{name: "Ohne Speicherabrechnung nur CPU", apps: []string{"foo"}, containers: []testContainer{
			{1, "oraos-foo", run, "5.00%", "0B / 0B", "12"},
		}, want: "foo running 5 -", calls: "ps stats"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, d := newUsageEnv(t, tt.containers, tt.apps...)
			if got := usageText(t, e.s); got != tt.want {
				t.Errorf("Verbrauch = %q, erwartet %q", got, tt.want)
			}
			if got := strings.Join(d.calls, " "); got != tt.calls {
				t.Errorf("Docker-Aufrufe = %q, erwartet %q", got, tt.calls)
			}
			// Fremde Container werden nicht einmal gemessen.
			for _, c := range tt.containers {
				if own := slices.Contains(tt.apps, strings.TrimPrefix(c.project, "oraos-")) && strings.HasPrefix(c.project, "oraos-"); !own && slices.Contains(d.measured, c.id()) {
					t.Errorf("fremder Container aus %q gemessen", c.project)
				}
			}
		})
	}
}

func TestUsageJSON(t *testing.T) {
	e, _ := newUsageEnv(t, []testContainer{{1, "oraos-eigene", "running", "0.00%", "0B / 1GiB", "1"}})
	items, err := e.s.Usage(context.Background())
	if b, _ := json.Marshal(items); err != nil || string(b) != "[]" {
		t.Fatalf("ohne Apps = %s, %v", b, err)
	}
	addUsageApp(t, e, store.App{ID: "eigene", Name: "Meine App", Custom: true, State: StateRunning})
	addUsageApp(t, e, store.App{ID: "aus", Name: "Aus", State: StateStopped})
	items, err = e.s.Usage(context.Background())
	const want = `[{"id":"aus","name":"Aus","state":"stopped"},` +
		`{"id":"eigene","name":"Meine App","state":"running","cpuPercent":0,"memoryBytes":0}]`
	if b, _ := json.Marshal(items); err != nil || string(b) != want {
		t.Fatalf("Usage = %s, %v\nerwartet %s", b, err, want)
	}
}

// Netz- und Datenträgerzähler: nur echte Messwerte, nichts doppelt.
func TestUsageCounters(t *testing.T) {
	type row struct{ networks, net, block string }
	for _, tt := range []struct {
		name string
		rows []row
		want string
	}{
		{"Alle Container zusammen", []row{{"a_default", "1.25MB / 34kB", "5.1MB / 0B"}, {"a_default,web", "1e+03kB / 1B", "0B / 2GB"}},
			`"rxBytes":2250000,"txBytes":34001,"readBytes":5100000,"writeBytes":2000000000`},
		{"Echte Null im Netz", []row{{"none", "0B / 0B", "1B / 0B"}}, `"rxBytes":0,"txBytes":0,"readBytes":1,"writeBytes":0`},
		{"Netz des Rechners", []row{{"host", "0B / 0B", "1kB / 2kB"}}, `"readBytes":1000,"writeBytes":2000`},
		{"Netz des Rechners neben eigenem", []row{{"host", "0B / 0B", "1kB / 2kB"}, {"a_default", "5kB / 5kB", "1kB / 2kB"}},
			`"readBytes":2000,"writeBytes":4000`},
		{"Mitbenutztes Netz zählt einmal", []row{{"a_default", "7kB / 8kB", "1B / 1B"}, {"", "7kB / 8kB", "1B / 1B"}},
			`"rxBytes":7000,"txBytes":8000,"readBytes":2,"writeBytes":2`},
		{"Datenträger nicht zugeordnet", []row{{"a_default", "1B / 2B", "0B / 0B"}}, `"rxBytes":1,"txBytes":2`},
		{"Ein Container ohne Werte", []row{{"a_default", "1B / 2B", "1B / 2B"}, {"a_default", "--", "--"}}, ""},
		{"Unlesbar", []row{{"a_default", "1B", "1KiB / 1KiB"}}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, d := newUsageEnv(t, nil, "a")
			var stats strings.Builder
			for i, r := range tt.rows {
				id := testContainer{n: i + 1}.id()
				d.psOut += fmt.Sprintf("{\"id\":%q,\"state\":\"running\",\"project\":\"oraos-a\",\"networks\":%q}\n", id, r.networks)
				fmt.Fprintf(&stats, "{\"id\":%q,\"cpu\":\"--\",\"mem\":\"--\",\"pids\":\"--\",\"net\":%q,\"block\":%q}\n", id, r.net, r.block)
			}
			// Beendete Container zählen nicht mit, die App läuft damit nur teilweise.
			d.psOut += fmt.Sprintf("{\"id\":%q,\"state\":\"exited\",\"project\":\"oraos-a\",\"networks\":\"host\"}\n", testContainer{n: 99}.id())
			d.onStats = func(*usageDocker) (string, error) { return stats.String(), nil }
			items, err := e.s.Usage(context.Background())
			want := `[{"id":"a","name":"a","state":"partial"`
			if tt.want != "" {
				want += "," + tt.want
			}
			if b, _ := json.Marshal(items); err != nil || string(b) != want+"}]" {
				t.Fatalf("Usage = %s, %v\nerwartet %s}]", b, err, want)
			}
		})
	}
}

func TestParseCounters(t *testing.T) {
	for in, want := range map[string][2]int64{
		"0B / 0B": {0, 0}, "999B / 1kB": {999, 1000}, "1.23GB / 4.56TB": {1230000000, 4560000000000}, "1e+03MB / 1PB": {1e9, 1e15},
	} {
		if a, b := parseCounters(in); a == nil || b == nil || [2]int64{*a, *b} != want {
			t.Errorf("parseCounters(%q) = %v, %v; erwartet %v", in, a, b, want)
		}
	}
	for _, in := range []string{"", "--", "1kB", "1kB / --", "-1B / 1B", "1KB / 1B", "1kB / 1kB / 1kB", "1e+99B / 1B", "99EB / 1B"} {
		if a, b := parseCounters(in); a != nil || b != nil {
			t.Errorf("parseCounters(%q) = %v, %v; erwartet ungültig", in, a, b)
		}
	}
}

func TestUsageDockerFailures(t *testing.T) {
	foo := testContainer{1, "oraos-foo", "running", "1.00%", "1MiB / 1GiB", "1"}
	old := testContainer{2, "oraos-foo", "running", "1.00%", "1MiB / 1GiB", "1"}
	tests := []struct {
		name  string
		setup func(d *usageDocker)
		want  string
		calls string
	}{
		{"Docker nicht erreichbar", func(d *usageDocker) { d.psErr = errGone }, "foo running - -", "ps"},
		{"Container verschwindet: einmal wiederholen", func(d *usageDocker) {
			d.containers = append(d.containers, old)
			d.onStats = func(d *usageDocker) (string, error) {
				d.containers = d.containers[:1]
				return "", errGone
			}
		}, "foo running 1 1048576", "ps stats ps stats"},
		{"Zeitüberschreitung: nicht wiederholen", func(d *usageDocker) {
			d.onStats = func(*usageDocker) (string, error) { return "", context.DeadlineExceeded }
		}, "foo running - -", "ps stats"},
		{"Unlesbare Ausgabe", func(d *usageDocker) {
			d.onStats = func(*usageDocker) (string, error) { return "kaputt\n", nil }
		}, "foo running - -", "ps stats"},
		{"Container fehlt in der Ausgabe", func(d *usageDocker) {
			d.onStats = func(*usageDocker) (string, error) { return "", nil }
		}, "foo running - -", "ps stats"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, d := newUsageEnv(t, []testContainer{foo}, "foo")
			tt.setup(d)
			if got := usageText(t, e.s); got != tt.want {
				t.Errorf("Verbrauch = %q, erwartet %q", got, tt.want)
			}
			if got := strings.Join(d.calls, " "); got != tt.calls {
				t.Errorf("Docker-Aufrufe = %q, erwartet %q", got, tt.calls)
			}
		})
	}
	t.Run("Ohne Compose-Datei gilt der gespeicherte Zustand", func(t *testing.T) {
		e, d := newUsageEnv(t, []testContainer{foo}, "foo")
		p, _ := e.s.project("foo")
		if err := os.Remove(p.File()); err != nil {
			t.Fatal(err)
		}
		if got := usageText(t, e.s); got != "foo running - -" || len(d.calls) != 0 {
			t.Errorf("Verbrauch = %q, Aufrufe %v", got, d.calls)
		}
	})
}

func TestUsageManyContainers(t *testing.T) {
	var list []testContainer
	for i := range sysexec.MaxStatsContainers + 1 {
		list = append(list, testContainer{i + 1, "oraos-foo", "running", "1.00%", "1B / 1GiB", "1"})
	}
	e, d := newUsageEnv(t, list, "foo")
	if got := usageText(t, e.s); got != "foo running 201 201" {
		t.Errorf("Verbrauch = %q", got)
	}
	if got := strings.Join(d.calls, " "); got != "ps stats stats" {
		t.Errorf("Docker-Aufrufe = %q", got)
	}
}

func TestUsageCached(t *testing.T) {
	e, d := newUsageEnv(t, []testContainer{{1, "oraos-foo", "running", "1.00%", "1B / 1GiB", "1"}}, "foo")
	now := time.Now()
	e.s.Now = func() time.Time { return now }
	check := func(step, want string, calls int) {
		t.Helper()
		if got := usageText(t, e.s); got != want || len(d.calls) != calls {
			t.Fatalf("%s: %q nach %d Aufrufen, erwartet %q nach %d", step, got, len(d.calls), want, calls)
		}
	}
	check("erste Messung", "foo running 1 1", 2)
	d.containers[0].cpu = "2.00%"
	now = now.Add(usageTTL - time.Millisecond)
	check("noch gültig", "foo running 1 1", 2)
	now = now.Add(time.Millisecond)
	check("abgelaufen", "foo running 2 1", 4)
	d.containers[0].state = "exited"
	e.s.publish("foo")
	check("App geändert", "foo stopped - -", 5)
	d.psErr = errGone
	now = now.Add(usageTTL)
	check("Ausfall: keine alten Werte", "foo running - -", 6)
	check("Ausfall wird nicht dauernd neu versucht", "foo running - -", 6)
}

func TestUsageCacheParallel(t *testing.T) {
	start := time.Now()
	now := func() time.Time { return start }
	// blocking misst erst zu Ende, wenn release geschlossen ist.
	type blocking struct {
		started, release chan struct{}
		n, active        atomic.Int64
	}
	newBlocking := func() *blocking {
		return &blocking{started: make(chan struct{}, 10), release: make(chan struct{})}
	}
	measure := func(b *blocking) func(context.Context) usageSnapshot {
		return func(ctx context.Context) usageSnapshot {
			if b.active.Add(1) > 1 {
				t.Error("zwei Messungen gleichzeitig")
			}
			defer b.active.Add(-1)
			v := b.n.Add(1)
			b.started <- struct{}{}
			<-b.release
			if ctx.Err() != nil {
				t.Error("Messung wurde mit der Anfrage abgebrochen")
			}
			return usageSnapshot{"foo": {containerUsage: containerUsage{mem: &v}}}
		}
	}
	t.Run("Viele Anfragen, eine Messung", func(t *testing.T) {
		var c usageCache
		var wg sync.WaitGroup
		b := newBlocking()
		for range 20 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if snap, err := c.get(context.Background(), now, measure(b)); err != nil || *snap["foo"].mem != 1 {
					t.Errorf("get = %v, %v", snap, err)
				}
			}()
		}
		<-b.started
		close(b.release)
		wg.Wait()
		if n := b.n.Load(); n != 1 {
			t.Errorf("%d Messungen, erwartet 1", n)
		}
	})
	t.Run("Abbruch trifft nur den Abbrecher", func(t *testing.T) {
		var c usageCache
		b := newBlocking()
		ctx, cancel := context.WithCancel(context.Background())
		aborted := make(chan error, 1)
		go func() {
			_, err := c.get(ctx, now, measure(b))
			aborted <- err
		}()
		<-b.started
		cancel()
		if err := <-aborted; !errors.Is(err, context.Canceled) {
			t.Errorf("abgebrochene Anfrage = %v", err)
		}
		close(b.release)
		if snap, err := c.get(context.Background(), now, measure(b)); err != nil || *snap["foo"].mem != 1 {
			t.Errorf("zweite Anfrage = %v, %v; erwartet dieselbe Messung", snap, err)
		}
	})
	t.Run("Änderung während der Messung", func(t *testing.T) {
		var c usageCache
		b := newBlocking()
		first := make(chan int64, 1)
		get := func(out chan<- int64) {
			snap, err := c.get(context.Background(), now, measure(b))
			if err != nil {
				t.Errorf("get: %v", err)
				out <- 0
				return
			}
			out <- *snap["foo"].mem
		}
		go get(first)
		<-b.started
		c.invalidate()
		second := make(chan int64, 1)
		go get(second)
		close(b.release)
		if v := <-first; v != 1 {
			t.Errorf("erste Anfrage = Messung %d", v)
		}
		if v := <-second; v != 2 {
			t.Errorf("Anfrage nach der Änderung = Messung %d, erwartet eine neue", v)
		}
	})
}

func TestParsePercent(t *testing.T) {
	for in, want := range map[string]float64{"0.00%": 0, "12.34%": 12.34, "1600.00%": 1600, "7%": 7} {
		if got, ok := parsePercent(in); !ok || got != want {
			t.Errorf("parsePercent(%q) = %v, %v; erwartet %v", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "--", "%", "1.5", "-1.00%", "NaN%", "+Inf%", "1e3%", "1,5%", "1.%"} {
		if got, ok := parsePercent(in); ok {
			t.Errorf("parsePercent(%q) = %v, erwartet ungültig", in, got)
		}
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{
		"0B": 0, "17B": 17, "1KiB": 1024, "1.5KiB": 1536, "512.3MiB": 537185485,
		"7.6GiB": 8160437862, "2TiB": 2 << 40, "1PiB": 1 << 50, " 1MiB ": 1 << 20,
	} {
		if got, ok := parseSize(in); !ok || got != want {
			t.Errorf("parseSize(%q) = %v, %v; erwartet %v", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "--", "5", "MiB", "-1MiB", "1MB", "1 MiB", "1.2.3MiB", "NaNB", "999999999PiB"} {
		if got, ok := parseSize(in); ok {
			t.Errorf("parseSize(%q) = %v, erwartet ungültig", in, got)
		}
	}
}
