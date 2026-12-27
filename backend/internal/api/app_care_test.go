package api

import (
	"oraos/internal/apps"
	"oraos/internal/storage"
	"oraos/internal/store"
	"testing"
)

func TestCareAccess(t *testing.T) {
	e := newEnv(t)
	const prefix = "/api/v1/apps/"
	e.call("GET", prefix+"maintenance/cleanup", nil, 401, nil)
	e.setup()
	e.srv.Apps = &apps.Service{Store: e.st, Run: e.fs, Storage: &storage.Service{Store: e.st, Run: e.fs}, Dir: t.TempDir(), SystemDir: t.TempDir()}
	var res apps.PreflightResult
	e.call("POST", prefix+"preflight", map[string]string{"catalogId": "radarr", "pool": "@system"}, 200, &res)
	if res.Warnings == nil || res.FreeBytes == nil {
		t.Fatal(res)
	}
	e.call("POST", prefix+"custom/preflight", map[string]string{"name": "cleanup", "compose": "services:\n  web:\n    image: nginx:latest\n", "pool": "@system"}, 200, nil)
	e.call("PUT", prefix+"maintenance/cleanup", map[string]bool{}, 400, nil)
	e.call("PUT", prefix+"maintenance/cleanup", map[string]bool{"enabled": true}, 204, nil)
	var opt map[string]bool
	e.call("GET", prefix+"maintenance/cleanup", nil, 200, &opt)
	if !opt["enabled"] {
		t.Fatal(opt)
	}
	if _, err := e.st.CreateApp(t.Context(), store.App{ID: "cleanup", Custom: true, Name: "cleanup", State: apps.StateStopped, Ports: map[string]int{}, Settings: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	e.call("PUT", prefix+"cleanup/care", map[string]int{"cpu": 15}, 400, nil)
	e.call("PUT", prefix+"cleanup/care", apps.Care{Time: "08:00", Days: []int{1}, CPU: 40}, 204, nil)
	var app apps.App
	e.call("GET", prefix+"cleanup", nil, 200, &app)
	if app.Care.Time != "08:00" || app.Care.CPU != 40 {
		t.Fatal(app.Care)
	}
}
