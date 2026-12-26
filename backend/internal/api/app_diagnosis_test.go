package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"oraos/internal/apps"
	"oraos/internal/storage"
	"oraos/internal/store"
)

func TestAppDiagnosisAccess(t *testing.T) {
	e := newEnv(t)
	const path = "/api/v1/apps/example/diagnosis"
	e.call("GET", path, nil, 401, nil)
	e.setup()
	e.srv.Apps = nil
	e.call("GET", path, nil, 503, nil)
	e.srv.Apps = &apps.Service{Store: e.st, Run: e.fs, Storage: &storage.Service{Store: e.st, Run: e.fs}, Dir: t.TempDir()}
	e.call("GET", path, nil, 404, nil)
	if _, err := e.st.CreateApp(context.Background(), store.App{ID: "example", Name: "Demo", Custom: true, State: apps.StateError, Message: "secret-password"}); err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	e.call("GET", path, nil, 200, &out)
	data, _ := json.Marshal(out)
	if out["code"] != "missing_files" || strings.Contains(string(data), "secret-password") {
		t.Fatalf("diagnosis: %s", data)
	}
	for _, k := range []string{"title", "titleEn", "detail", "detailEn", "hint", "hintEn"} {
		if v, _ := out[k].(string); v == "" {
			t.Errorf("missing %s", k)
		}
	}
}
