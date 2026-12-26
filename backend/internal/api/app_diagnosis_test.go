package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/apps"
	"oraos/internal/storage"
	"oraos/internal/store"
)

func TestInstallIssueInJobAPI(t *testing.T) {
	e := newEnv(t)
	e.setup()
	root := filepath.Join(t.TempDir(), "private-value")
	if err := os.MkdirAll(filepath.Join(root, "radarr"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "radarr", "movies"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	e.srv.Apps = &apps.Service{Store: e.st, Run: e.fs, Storage: &storage.Service{Store: e.st, Run: e.fs}, Dir: filepath.Join(t.TempDir(), "apps"), SystemDir: root}
	var accepted struct {
		JobID string `json:"jobId"`
	}
	e.call("POST", "/api/v1/apps", apps.InstallInput{CatalogID: "radarr", Pool: apps.SystemDisk}, 202, &accepted)
	j := e.waitJob(accepted.JobID)
	if err := e.srv.Apps.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	var result struct {
		AppID string        `json:"appId"`
		Issue apps.AppIssue `json:"issue"`
	}
	if j.State != store.JobFailed || json.Unmarshal(j.Result, &result) != nil || result.AppID != "radarr" || result.Issue.Code != "not_directory" || strings.Contains(j.Error+string(j.Result), "private-value") {
		t.Fatalf("unexpected job: %s %s %s", j.State, j.Error, j.Result)
	}
	e.call("GET", "/api/v1/apps/radarr", nil, 404, nil)
	var list struct{ Jobs []jobDTO }
	e.call("GET", "/api/v1/jobs", nil, 200, &list)
	if len(list.Jobs) != 1 || string(list.Jobs[0].Result) != string(j.Result) {
		t.Fatal("job history lost the diagnosis")
	}
}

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
