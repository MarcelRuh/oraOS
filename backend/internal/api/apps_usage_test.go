package api

import (
	"context"
	"net/http"
	"testing"

	"oraos/internal/apps"
	"oraos/internal/storage"
	"oraos/internal/store"
)

func TestAppsUsageAccess(t *testing.T) {
	e := newEnv(t)
	const path = "/api/v1/apps/metrics/usage"
	e.call("GET", path, nil, 401, nil)
	e.setup()
	e.srv.Apps = nil
	e.call("GET", path, nil, 503, nil)
	e.srv.Apps = &apps.Service{Store: e.st, Run: e.fs, Storage: &storage.Service{Store: e.st, Run: e.fs}, Dir: t.TempDir()}
	var out map[string][]map[string]any
	e.call("GET", path, nil, 200, &out)
	if items, ok := out["items"]; !ok || items == nil || len(items) != 0 {
		t.Fatalf("ohne Apps = %v, erwartet leere Liste", out)
	}
	// „metrics“ in der Adresse darf keine App mit dieser ID verdecken.
	if _, err := e.st.CreateApp(context.Background(), store.App{ID: "metrics", Name: "Metrics", State: apps.StateStopped,
		Ports: map[string]int{}, Settings: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	e.call("GET", path, nil, 200, &out)
	if items := out["items"]; len(items) != 1 || len(items[0]) != 3 || items[0]["id"] != "metrics" ||
		items[0]["name"] != "Metrics" || items[0]["state"] != "stopped" {
		t.Fatalf("Verbrauch = %v", out)
	}
	e.call("GET", "/api/v1/apps/metrics", nil, http.StatusOK, nil)
}
