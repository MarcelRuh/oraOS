package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"oraos/internal/apps"
	"oraos/internal/auth"
	"oraos/internal/fakesys"
	"oraos/internal/files"
	"oraos/internal/storage"
	"oraos/internal/store"
	"oraos/internal/vms"
)

func TestDockerAPI(t *testing.T) {
	e := newEnv(t)
	e.srv.Apps = &apps.Service{Store: e.st, Run: e.fs, Storage: &storage.Service{Store: e.st, Run: e.fs}, Dir: t.TempDir()}
	e.srv.VMs = vms.New(e.fs, e.st, &files.Service{SystemRoot: t.TempDir()}, true)
	const base = "/api/v1/docker"
	id := fakesys.DockerID("test-webserver")
	logs := base + "/containers/" + id + "/logs"
	routes := []struct{ method, path string }{
		{"GET", base}, {"POST", base + "/preview"}, {"POST", base + "/action"}, {"GET", logs},
		{"PUT", "/api/v1/apps/x/limits"}, {"PUT", "/api/v1/apps/x/health"}, {"PUT", "/api/v1/vms/0123456789abcdef/limits"},
	}
	for _, r := range routes {
		e.call(r.method, r.path, nil, 401, nil)
	}
	e.setup()
	for _, r := range routes {
		if r.method != "GET" {
			e.call(r.method, r.path, map[string]any{}, 403, nil, noCSRF)
		}
	}

	var v apps.DockerOverview
	e.call("GET", base, nil, 200, &v)
	if len(v.Containers) != 1 || v.Containers[0].ID != id || len(v.Volumes) != 2 {
		t.Fatalf("Übersicht = %+v", v)
	}
	e.call("POST", base+"/action", map[string]string{"kind": "container", "id": id, "action": "start"}, 204, nil)
	e.fail("POST", base+"/preview", map[string]string{"kind": "container", "id": id}, 409, "docker_state")
	e.fail("POST", base+"/action", map[string]string{"kind": "container", "id": id, "action": "prune"}, 400, "docker_action")

	vol := map[string]string{"kind": "volume", "id": "alte-daten", "action": "remove"}
	e.fail("POST", base+"/action", vol, 409, "docker_preview")
	var p apps.DockerPreview
	e.call("POST", base+"/preview", vol, 200, &p)
	vol["token"], vol["confirm"] = p.Token, p.Confirm
	e.call("POST", base+"/action", vol, 204, nil)
	e.fail("POST", base+"/preview", vol, 404, "not_found")

	var out struct{ Lines []string }
	e.call("GET", logs+"?lines=5", nil, 200, &out)
	if len(out.Lines) != 1 || !strings.Contains(out.Lines[0], "Container gestartet") {
		t.Fatalf("Protokoll = %v", out.Lines)
	}
	e.call("GET", logs+"?lines=1001", nil, 400, nil)

	e.fail("PUT", "/api/v1/apps/x/limits", map[string]any{"cpuLimit": 50, "memoryMiB": 0, "cpuPriority": ""}, 404, "app_not_found")
	e.fail("PUT", "/api/v1/apps/x/health", map[string]any{"enabled": true}, 404, "app_not_found")
	// Im Entwicklungsmodus gibt es keine echten VMs; die Route selbst ist da.
	e.fail("PUT", "/api/v1/vms/0123456789abcdef/limits", map[string]any{"cpuLimit": 50, "cpuPriority": ""}, 503, "vm_unavailable")

	// Normale Benutzer sehen und ändern nichts, auch mit gültiger Sitzung.
	u, err := e.st.CreateUser(context.Background(), "gast", "x", store.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	tok, _ := auth.RandomToken()
	csrf, _ := auth.RandomToken()
	h, _ := auth.TokenHash(tok)
	if _, err := e.st.CreateSession(context.Background(), h, u, csrf, "127.0.0.1", "test", 3600, 86400); err != nil {
		t.Fatal(err)
	}
	for _, r := range routes {
		req, _ := http.NewRequest(r.method, e.ts.URL+r.path, strings.NewReader("{}"))
		req.AddCookie(&http.Cookie{Name: "oraos_session", Value: tok})
		req.Header.Set("X-CSRF-Token", csrf)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s als Benutzer: %d", r.method, r.path, res.StatusCode)
		}
	}
}
