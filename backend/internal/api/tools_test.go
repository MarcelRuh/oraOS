package api

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"oraos/internal/apps"
	"oraos/internal/files"
	"oraos/internal/storage"
	"oraos/internal/system"
)

func toolsEnv(t *testing.T) (*env, string) {
	t.Helper()
	e := newEnv(t)
	if !slices.Contains(e.srv.Routes(), "GET /api/v1/files/tools/sizes") {
		e.srv.registerTools()
	}
	dir := t.TempDir()
	e.srv.Files = &files.Service{SystemRoot: dir, Store: e.st}
	return e, dir
}

func put(t *testing.T, dir string, list map[string]string) {
	t.Helper()
	for name, text := range list {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestToolsNeedAdmin(t *testing.T) {
	e, _ := toolsEnv(t)
	routes := [][2]string{
		{"GET", "resources/unused"}, {"GET", "resources/compare"}, {"GET", "files/tools/sizes?path=/DATA"},
		{"GET", "files/tools/large?path=/DATA"}, {"POST", "files/tools/duplicates"}, {"POST", "files/tools/compare"},
		{"POST", "files/tools/rename/preview"}, {"POST", "files/tools/rename"},
	}
	for _, r := range routes {
		e.call(r[0], "/api/v1/"+r[1], nil, 401, nil)
	}
	e.setup()
	e.srv.Files, e.srv.Apps, e.srv.System = nil, nil, nil
	for _, r := range routes {
		var body any
		if r[0] == "POST" {
			body = map[string]any{}
		}
		e.call(r[0], "/api/v1/"+r[1], body, 503, nil)
	}
}

func TestFileTools(t *testing.T) {
	e, dir := toolsEnv(t)
	e.setup()
	put(t, dir, map[string]string{"a/eins.txt": "gleich", "a/zwei.txt": "gleich", "a/b/drei.txt": "anders"})
	const p = "/api/v1/files/tools/"
	var sizes files.FolderSizes
	e.call("GET", p+"sizes?path=/DATA/a", nil, 200, &sizes)
	if sizes.Bytes != 18 || len(sizes.Items) != 3 {
		t.Fatalf("Größen = %+v", sizes)
	}
	var large files.LargeFiles
	e.call("GET", p+"large?path=/DATA&minBytes=1&days=0", nil, 200, &large)
	if large.Count != 3 {
		t.Fatalf("große Dateien = %+v", large)
	}
	e.fail("GET", p+"large?path=/DATA&days=viele", nil, 400, "invalid_filter")
	var dup files.Duplicates
	e.call("POST", p+"duplicates", map[string]any{"path": "/DATA", "minBytes": 1}, 200, &dup)
	if len(dup.Groups) != 1 || dup.Wasted != 6 {
		t.Fatalf("Duplikate = %+v", dup)
	}
	var cmp files.Comparison
	e.call("POST", p+"compare", map[string]any{"a": "/DATA/a/eins.txt", "b": "/DATA/a/b/drei.txt"}, 200, &cmp)
	if cmp.Equal || cmp.FirstDifference == nil || *cmp.FirstDifference != 0 {
		t.Fatalf("Vergleich = %+v", cmp)
	}
	e.fail("POST", p+"compare", map[string]any{"a": "/DATA/a", "b": "/DATA/a/eins.txt"}, 400, "not_a_file")
}

func TestRenameManyKeepsFavorites(t *testing.T) {
	e, dir := toolsEnv(t)
	e.setup()
	put(t, dir, map[string]string{"Teil 1/x": "1", "Teil 2/x": "2", "Teil 2/tief/y": ""})
	const p = "/api/v1/files/tools/rename"
	for _, f := range []string{"/DATA/Teil 1", "/DATA/Teil 2/tief"} {
		e.call("POST", "/api/v1/files/favorites", map[string]any{"path": f}, 204, nil)
	}
	in := map[string]any{"folder": "/DATA", "names": []string{"Teil 2", "Teil 1"}, "rule": map[string]any{"name": "Teil", "number": true, "start": 1}}
	var pv files.RenamePreview
	e.call("POST", p+"/preview", in, 200, &pv)
	if pv.Changes != 2 || pv.Problems != 0 || pv.Token == "" {
		t.Fatalf("Vorschau = %+v", pv)
	}
	in["token"] = "falsch"
	e.fail("POST", p, in, 409, "preview_outdated")
	in["token"] = pv.Token
	var out struct{ Items []files.Renamed }
	e.call("POST", p, in, 200, &out)
	b, _ := os.ReadFile(filepath.Join(dir, "Teil 1", "x"))
	if len(out.Items) != 2 || string(b) != "2" {
		t.Fatalf("Tausch = %+v, Inhalt %q", out, b)
	}
	// Die Favoriten folgen ihren Ordnern, auch über Kreuz.
	var roots struct{ Favorites []struct{ Path string } }
	e.call("GET", "/api/v1/files/roots", nil, 200, &roots)
	var got []string
	for _, f := range roots.Favorites {
		got = append(got, f.Path)
	}
	if !slices.Contains(got, "/DATA/Teil 2") || !slices.Contains(got, "/DATA/Teil 1/tief") || slices.Contains(got, "/DATA/Teil 1") {
		t.Fatalf("Favoriten = %v", got)
	}
}

func TestUsageCompare(t *testing.T) {
	e, _ := toolsEnv(t)
	e.setup()
	h, err := system.OpenHistory(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	e.srv.System.History = h
	now := e.srv.Now()
	num := func(v float64) *float64 { return &v }
	for _, m := range []struct {
		days int
		cpu  float64
	}{{20, 90}, {3, 30}, {0, 10}, {0, 20}} {
		at := now.Add(-time.Duration(m.days)*24*time.Hour - time.Duration(m.cpu)*time.Minute)
		if err := h.Record(t.Context(), at, []system.Measurement{{Source: "app:demo", Name: "Demo", CPU: num(m.cpu)}}); err != nil {
			t.Fatal(err)
		}
	}
	var out UsageComparison
	e.call("GET", "/api/v1/resources/compare", nil, 200, &out)
	if len(out.Items) != 1 || out.Items[0].Name != "Demo" || len(out.Items[0].Windows) != 3 {
		t.Fatalf("Vergleich = %+v", out)
	}
	for i, want := range []struct {
		days, samples int
		avg, peak     float64
	}{{1, 2, 15, 20}, {7, 3, 20, 30}, {30, 4, 37.5, 90}} {
		w := out.Items[0].Windows[i]
		if w.Days != want.days || w.Samples != want.samples || w.CPUAvg == nil || *w.CPUAvg != want.avg || *w.CPUPeak != want.peak || w.RAMAvg != nil {
			t.Errorf("%d Tage = %+v", want.days, w)
		}
	}
}

func TestUnusedRoute(t *testing.T) {
	e, _ := toolsEnv(t)
	e.setup()
	e.srv.Apps = &apps.Service{Store: e.st, Run: e.fs, Storage: &storage.Service{Store: e.st, Run: e.fs}, Dir: t.TempDir()}
	var out map[string]any
	e.call("GET", "/api/v1/resources/unused", nil, 200, &out)
	for _, k := range []string{"dockerAvailable", "images", "volumes", "data", "imageBytes", "dataBytes", "limited"} {
		if _, ok := out[k]; !ok {
			t.Errorf("%s fehlt", k)
		}
	}
}

func TestUsageComparePartialMetrics(t *testing.T) {
	h, err := system.OpenHistory(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	s := &Server{}
	s.System = &system.Service{History: h}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, m := range []struct {
		hours    int
		cpu, ram *float64
	}{
		{0, new(10.0), new(100.0)},
		{1, nil, new(200.0)},
		{2, nil, nil}, // Nur Netzwerk
		{24, new(90.0), nil},
		{7 * 24, new(50.0), new(300.0)},
		{30 * 24, new(99.0), new(999.0)},
	} {
		if err := h.Record(t.Context(), now.Add(-time.Duration(m.hours)*time.Hour), []system.Measurement{
			{Source: "app:demo", Name: "Demo", CPU: m.cpu, RAM: m.ram, Rx: new(1.0)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	out, err := s.compareUsage(t.Context(), now)
	if err != nil || len(out.Items) != 1 || len(out.Items[0].Windows) != 3 {
		t.Fatalf("Vergleich = %+v, %v", out, err)
	}
	for i, want := range []struct {
		days, samples              int
		cpu, ram, cpuPeak, ramPeak float64
	}{{1, 2, 10, 150, 10, 200}, {7, 3, 50, 150, 90, 200}, {30, 4, 50, 200, 90, 300}} {
		w := out.Items[0].Windows[i]
		if w.CPUAvg == nil || w.RAMAvg == nil || w.CPUPeak == nil || w.RAMPeak == nil {
			t.Fatalf("Messwerte fehlen: %+v", w)
		}
		if w.Days != want.days || w.Samples != want.samples || *w.CPUAvg != want.cpu || *w.RAMAvg != want.ram || *w.CPUPeak != want.cpuPeak || *w.RAMPeak != want.ramPeak {
			t.Errorf("%d Tage: %d Messungen, CPU %g/%g, RAM %g/%g", w.Days, w.Samples, *w.CPUAvg, *w.CPUPeak, *w.RAMAvg, *w.RAMPeak)
		}
	}
}

// 50 Quellen über 30 Tage, ohne HTTP-Cache. Beide Messdichten vergleichen.
func BenchmarkUsageCompare(b *testing.B) {
	b.Run("daily", func(b *testing.B) { benchmarkUsageCompare(b, 24*time.Hour) })
	b.Run("5min", func(b *testing.B) { benchmarkUsageCompare(b, 5*time.Minute) })
}

func benchmarkUsageCompare(b *testing.B, interval time.Duration) {
	h, err := system.OpenHistory(b.Context(), b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer h.Close()
	s := &Server{}
	s.System = &system.Service{History: h}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	values := make([]system.Measurement, 50)
	for i := range values {
		id := fmt.Sprintf("app:%02d", i)
		values[i] = system.Measurement{Source: id, Name: id, CPU: new(42.0), RAM: new(1024.0)}
	}
	for age := 30*24*time.Hour - interval; age >= 0; age -= interval {
		if err := h.Record(b.Context(), now.Add(-age), values); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		if out, err := s.compareUsage(b.Context(), now); err != nil || len(out.Items) != len(values) {
			b.Fatalf("Quellen: %d, %v", len(out.Items), err)
		}
	}
}

func TestUsageCompareSelection(t *testing.T) {
	h, err := system.OpenHistory(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	s := &Server{}
	s.System = &system.Service{History: h}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	values := []system.Measurement{{Source: "host", Name: "Z", Rx: new(1.0)}}
	for i := range usageSources {
		id := fmt.Sprintf("app:%03d", i)
		values = append(values, system.Measurement{Source: id, Name: id, CPU: new(float64(i))})
	}
	if err := h.Record(t.Context(), now.Add(-24*time.Hour), values); err != nil {
		t.Fatal(err)
	}
	if err := h.Record(t.Context(), now, []system.Measurement{
		{Source: "app:099", Name: "A", RAM: new(123.0)},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.compareUsage(t.Context(), now)
	if err != nil || len(got.Items) != usageSources || !got.Limited {
		t.Fatalf("Anzahl %d, begrenzt %v, Fehler %v", len(got.Items), got.Limited, err)
	}
	host, app, last := got.Items[0], got.Items[1], got.Items[usageSources-1]
	if host.ID != "host" || host.Windows[2].Samples != 0 || host.Windows[2].CPUAvg != nil {
		t.Fatalf("Nur Netzwerk: %+v", host)
	}
	if app.ID != "app:099" || app.Name != "A" || last.ID != "app:097" || last.Windows[0].Samples != 0 {
		t.Fatalf("Auswahl: %+v ... %+v", app, last)
	}
	day, week := app.Windows[0], app.Windows[1]
	if day.CPUAvg != nil || day.Samples != 1 || week.Samples != 2 || week.CPUAvg == nil || *week.CPUAvg != 99 || week.RAMAvg == nil || *week.RAMAvg != 123 {
		t.Fatalf("Zeitfenster: %+v", app.Windows)
	}
}
