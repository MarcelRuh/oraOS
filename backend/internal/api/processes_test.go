package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/system"
)

func TestProcesses(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "42")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]string{
		"stat":    "42 (postgres) S 1 1 1 0 -1 0 0 0 0 0 5 5 0 0 20 0 1 0 99 0 0 0\n",
		"io":      "read_bytes: 10\nwrite_bytes: 20\n",
		"cmdline": "postgres\x00--password=GEHEIM\x00",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name string
		sys  *system.Service
		code int
		want string
	}{
		{"Liste", &system.Service{ProcRoot: root}, http.StatusOK,
			`{"items":[{"pid":42,"name":"postgres","state":"sleeping","readBytes":10,"writeBytes":20}]}`},
		{"Keine Prozesse", &system.Service{ProcRoot: t.TempDir()}, http.StatusOK, `{"items":[]}`},
		{"Nicht lesbar", &system.Service{ProcRoot: filepath.Join(root, "fehlt")}, http.StatusServiceUnavailable, `"processes_unavailable"`},
		{"Kein Systemdienst", nil, http.StatusServiceUnavailable, `"unavailable"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.srv.System = tt.sys
			w := httptest.NewRecorder()
			e.srv.handleProcesses(w, httptest.NewRequest("GET", "/api/v1/system/processes", nil))
			got := strings.TrimSpace(w.Body.String())
			if w.Code != tt.code || !strings.Contains(got, tt.want) || (tt.code == http.StatusOK && got != tt.want) {
				t.Fatalf("Antwort %d %s, erwartet %d %s", w.Code, got, tt.code, tt.want)
			}
		})
	}
}
