package api

import (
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
