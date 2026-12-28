package api

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"oraos/internal/apps"
	"oraos/internal/files"
	"oraos/internal/storage"
	"oraos/internal/store"
)

func resourcesEnv(t *testing.T) *env {
	t.Helper()
	return newEnv(t)
}

func TestResourcesNeedAdmin(t *testing.T) {
	e := resourcesEnv(t)
	for _, p := range []string{"saver", "capacity", "peers", "autostart", "storage", "search?q=test"} {
		e.call("GET", "/api/v1/resources/"+p, nil, 401, nil)
	}
	e.call("GET", "/api/v1/apps/demo/move", nil, 401, nil)
	e.call("POST", "/api/v1/apps/demo/move", map[string]any{"pool": ""}, 401, nil)
	e.setup()
	e.srv.Apps, e.srv.Files = nil, nil
	for _, p := range []string{"autostart", "storage", "search?q=test"} {
		e.call("GET", "/api/v1/resources/"+p, nil, 503, nil)
	}
}

func TestResourcesSaver(t *testing.T) {
	e := resourcesEnv(t)
	e.setup()
	const p = "/api/v1/resources/saver"
	e.fail("PUT", p, map[string]any{"enabled": true}, 400, "missing_field")
	in := map[string]any{"enabled": true, "loadPercent": 90, "temperature": 70, "memoryMiB": 128}
	var out map[string]any
	e.call("PUT", p, in, 200, &out)
	// Zurück auf Aus, sonst wirkt der Sparmodus in den nächsten Tests nach.
	t.Cleanup(func() {
		in["enabled"] = false
		e.call("PUT", p, in, 200, nil)
	})
	e.call("GET", p, nil, 200, &out)
	if out["enabled"] != true || out["loadPercent"] != 90.0 || out["temperature"] != 70.0 || out["memoryMiB"] != 128.0 {
		t.Fatalf("Sparmodus = %v", out)
	}
	in["loadPercent"] = 5
	if code := e.req("PUT", p, in).StatusCode; code != 400 {
		t.Fatalf("Last 5 %% = %d, erwartet 400", code)
	}
	in["loadPercent"] = 90
	e.call("GET", "/api/v1/resources/capacity", nil, 200, &out)
	if out["level"] == "" || out["level"] == nil {
		t.Fatalf("Kapazität = %v", out)
	}
}

func TestResourcesApps(t *testing.T) {
	e := resourcesEnv(t)
	e.setup()
	e.srv.Apps = &apps.Service{Store: e.st, Run: e.fs, Storage: &storage.Service{Store: e.st, Run: e.fs}, Dir: t.TempDir()}
	for _, id := range []string{"db", "web"} {
		if _, err := e.st.CreateApp(context.Background(), store.App{ID: id, Name: id, State: apps.StateStopped,
			Ports: map[string]int{}, Settings: map[string]string{}}); err != nil {
			t.Fatal(err)
		}
	}
	const p = "/api/v1/resources/autostart"
	e.fail("PUT", p, map[string]any{"enabled": true}, 400, "missing_field")
	e.fail("PUT", p, map[string]any{"enabled": true, "delaySeconds": 999, "order": []string{}}, 400, "invalid_delay")
	var out struct {
		Enabled bool
		Apps    []struct {
			ID           string
			Dependencies []string
		}
	}
	e.call("PUT", p, map[string]any{"enabled": true, "delaySeconds": 3, "order": []string{"web", "db"}}, 200, &out)
	if !out.Enabled || len(out.Apps) != 2 || out.Apps[0].ID != "web" {
		t.Fatalf("Reihenfolge = %+v", out)
	}
	// Eine Voraussetzung startet zuerst, auch wenn sie weiter hinten steht.
	in := map[string]any{"enabled": true, "delaySeconds": 3, "order": []string{"web", "db"}, "dependencies": map[string]any{"web": []string{"db"}}}
	e.call("PUT", p, in, 200, &out)
	if out.Apps[0].ID != "db" || len(out.Apps[1].Dependencies) != 1 || out.Apps[1].Dependencies[0] != "db" {
		t.Fatalf("Abhängigkeit = %+v", out)
	}
	in["dependencies"] = map[string]any{"web": []string{"db"}, "db": []string{"web"}}
	e.fail("PUT", p, in, 400, "dependency_cycle")
	e.call("GET", "/api/v1/resources/storage", nil, 200, nil)
	e.fail("POST", "/api/v1/apps/db/move", map[string]any{}, 400, "missing_field")
	e.call("GET", "/api/v1/apps/nope/move", nil, 404, nil)
}

func TestFileSearch(t *testing.T) {
	e := resourcesEnv(t)
	e.setup()
	dir, outside := t.TempDir(), t.TempDir()
	write := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "tief", "unten", "Rechnung Mai.pdf"))
	write(filepath.Join(dir, "rechnung.txt"))
	write(filepath.Join(dir, files.TrashDir, "rechnung-alt.txt"))
	write(filepath.Join(outside, "rechnung-geheim.txt"))
	for link, to := range map[string]string{"raus": outside, "kreis": dir} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	e.srv.Files = &files.Service{SystemRoot: dir, Store: e.st}
	const p = "/api/v1/resources/search?q="
	var out fileSearch
	e.call("GET", p+"RECHNUNG", nil, 200, &out)
	var got []string
	for _, h := range out.Items {
		got = append(got, h.Path)
	}
	if want := []string{"/DATA/rechnung.txt", "/DATA/tief/unten/Rechnung Mai.pdf"}; !slices.Equal(got, want) || out.Truncated {
		t.Fatalf("Treffer = %v (gekürzt %v), erwartet %v", got, out.Truncated, want)
	}
	out = fileSearch{}
	e.call("GET", p+"mai+rech", nil, 200, &out)
	if len(out.Items) != 1 {
		t.Fatalf("zwei Wörter = %+v", out.Items)
	}
	e.fail("GET", p+"a", nil, 400, "invalid_query")

	for i := range searchHits + 5 {
		write(filepath.Join(dir, "viele", "bild-"+string(rune('a'+i%26))+string(rune('a'+i/26))+".jpg"))
	}
	out = fileSearch{}
	e.call("GET", p+"bild", nil, 200, &out)
	if len(out.Items) != searchHits || !out.Truncated {
		t.Fatalf("Grenze = %d (gekürzt %v)", len(out.Items), out.Truncated)
	}
}

func TestHomeLayoutNewWidgets(t *testing.T) {
	l := homeLayout{Widgets: []homeWidget{{ID: "transfers", Position: "left"}, {ID: "backup", Position: "right"}, {ID: "capacity", Position: "hidden"}}}
	if !l.valid() {
		t.Fatal("neue Karten müssen speicherbar sein")
	}
}
