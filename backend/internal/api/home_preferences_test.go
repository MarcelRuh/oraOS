package api

import (
	"oraos/internal/apps"
	"oraos/internal/storage"
	"oraos/internal/store"
	"oraos/internal/system"
	"testing"
)

func TestHomePreferences(t *testing.T) {
	e := newEnv(t)
	const path = "/api/v1/home/preferences"
	e.call("GET", path, nil, 401, nil)
	e.setup()
	var result struct {
		homePreferences
		Configured bool `json:"configured"`
	}
	e.call("GET", path, nil, 200, &result)
	if result.Configured || *result.Count != 3 || result.Sort != "name:asc" || result.Favorites == nil {
		t.Fatal(result)
	}
	input := map[string]any{"count": 0, "favorites": []string{"radarr"}, "stats": true, "hideStopped": true, "sort": "memoryBytes:desc"}
	e.call("PUT", path, input, 403, nil, noCSRF)
	e.call("PUT", path, input, 204, nil)
	for key, value := range map[string]any{"count": 4, "sort": "bad", "stats": nil, "favorites": []string{"a", "a"}, "hideStopped": nil} {
		old := input[key]
		input[key] = value
		e.call("PUT", path, input, 400, nil)
		input[key] = old
	}
	e.call("GET", path, nil, 200, &result)
	if !result.Configured || *result.Count != 0 || result.Sort != "memoryBytes:desc" || len(result.Favorites) != 1 || !*result.Stats || !*result.HideStopped {
		t.Fatal(result)
	}
}

func TestNewAppRoutes(t *testing.T) {
	e := newEnv(t)
	const pi = "/api/v1/system/pi"
	const metrics = "/api/v1/apps/demo/metrics"
	e.call("GET", pi, nil, 401, nil)
	e.call("GET", metrics, nil, 401, nil)
	e.setup()
	dir := t.TempDir()
	e.srv.System = &system.Service{ProcRoot: dir, SysRoot: dir}
	e.srv.Apps = &apps.Service{Store: e.st, Run: e.fs, Storage: &storage.Service{Store: e.st, Run: e.fs}, Dir: dir, SystemDir: t.TempDir()}
	var status system.PiStatus
	e.call("GET", pi, nil, 200, &status)
	if status.Pi {
		t.Fatal(status)
	}
	e.call("GET", metrics, nil, 404, nil)
	if _, err := e.st.CreateApp(t.Context(), store.App{ID: "demo", Name: "Demo", State: apps.StateStopped, Pool: apps.SystemDisk, Ports: map[string]int{}, Settings: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	e.call("GET", metrics, nil, 200, &out)
	if len(out) != 1 || out["samples"] != float64(0) {
		t.Fatal(out)
	}
	for _, suffix := range []string{"cancel", "retry"} {
		path := "/api/v1/jobs/example/" + suffix
		e.call("POST", path, struct{}{}, 403, nil, noCSRF)
		e.call("POST", path, struct{}{}, 409, nil)
	}
}
