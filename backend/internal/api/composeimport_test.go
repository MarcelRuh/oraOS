package api

import "testing"

func TestComposeImportAccess(t *testing.T) {
	e := newEnv(t)
	paths := []string{"/api/v1/app-backups/import/preview", "/api/v1/app-backups/import"}
	for _, p := range paths {
		e.call("POST", p, nil, 401, nil)
	}
	e.setup()
	for _, p := range paths {
		e.call("POST", p, map[string]any{}, 403, nil, noCSRF)
	}
}
