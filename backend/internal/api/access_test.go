package api

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"oraos/internal/auth"
	"oraos/internal/store"
)

// Neue Routen sind standardmäßig administrativ. Ausnahmen bleiben hier
// unabhängig von der Registrierung sichtbar. newEnv verwendet ein Testsystem.
func TestRouteAccess(t *testing.T) {
	public := []string{
		"GET /health", "GET /version", "GET /openapi.yaml", "GET /auth/csrf",
		"GET /setup", "POST /setup", "POST /auth/login", "POST /auth/passkeys/login/begin",
		"POST /auth/passkeys/login/finish", "POST /system/network/confirm",
		"POST /public/share", "POST /public/share/download",
	}
	member := []string{
		"GET /auth/passkeys", "POST /auth/passkeys/register/begin", "POST /auth/passkeys/register/finish",
		"POST /auth/passkeys/remove", "GET /auth/sessions", "DELETE /auth/sessions/{id}",
		"GET /auth/session", "POST /auth/logout", "PUT /auth/password", "GET /shares", "GET /ws",
		"GET /system/info", "GET /system/stats", "GET /system/timezones", "GET /system/update",
		"GET /home/order", "PUT /home/order", "GET /home/links", "PUT /home/links",
		"GET /home/preferences", "PUT /home/preferences",
		"GET /home/workspaces", "POST /home/workspaces", "PUT /home/workspaces/{id}",
		"DELETE /home/workspaces/{id}", "POST /home/workspaces/{id}/activate",
		"GET /home/layout", "PUT /home/layout", "GET /home/dock", "PUT /home/dock", "DELETE /home/dock",
		"GET /home/icons", "PUT /home/icons", "POST /home/icons/fetch", "GET /home/folders", "PUT /home/folders",
	}
	e := newEnv(t)
	e.setup()
	ctx := t.Context()
	user, err := e.st.CreateUser(ctx, "gast", "x", store.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := auth.RandomToken()
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := auth.TokenHash(tok)
	csrf, err := auth.RandomToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateSession(ctx, hash, user, csrf, "127.0.0.1", "test", 3600, 86400); err != nil {
		t.Fatal(err)
	}
	routes := e.srv.Routes()
	// Alle Testfälle mit demselben Konto prüfen, ohne das Zeitlimit zu erreichen.
	e.srv.writeLimit = newLimiter(len(routes)+1, time.Minute, e.srv.Now)
	handler := e.srv.Handler()
	param := regexp.MustCompile(`\{[^}]+\}`)
	protected, admin, writes := 0, 0, 0
	for _, route := range routes {
		key := strings.Replace(route, " /api/v1/", " /", 1)
		if slices.Contains(public, key) {
			continue
		}
		protected++
		method, path, _ := strings.Cut(route, " ")
		path = param.ReplaceAllString(path, "1")
		t.Run(route, func(t *testing.T) {
			check := func(login, token bool, status int, code string) {
				t.Helper()
				r := httptest.NewRequest(method, path, nil)
				if login {
					r.AddCookie(&http.Cookie{Name: "oraos_session", Value: tok})
				}
				if token {
					r.Header.Set("X-CSRF-Token", csrf)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, r)
				assertJSONError(t, rec.Result(), status, code)
			}
			check(false, false, http.StatusUnauthorized, auth.CodeUnauthorized)
			if method != "GET" && method != "HEAD" {
				writes++
				check(true, false, http.StatusForbidden, codeCSRF)
			}
			if !slices.Contains(member, key) {
				admin++
				check(true, true, http.StatusForbidden, codeForbidden)
			}
		})
	}
	if len(routes)-protected != len(public) || protected-admin != len(member) {
		t.Fatal("Ausnahmen mit den registrierten Routen abgleichen")
	}
	t.Logf("%d Routen mit Anmeldung, %d Admin-Routen, %d Schreibzugriffe mit CSRF", protected, admin, writes)
}
