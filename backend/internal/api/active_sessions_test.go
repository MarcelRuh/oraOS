package api

import (
	"net/http"
	"net/http/cookiejar"
	"oraos/internal/auth"
	"oraos/internal/store"
	"testing"
)

func TestRevokeMySession(t *testing.T) {
	e := newEnv(t)
	e.setup()
	const path = "/api/v1/auth/sessions"
	first := e.c.Jar
	e.c.Jar, _ = cookiejar.New(nil)
	e.csrf = ""
	e.fail("GET", path, nil, 401, auth.CodeUnauthorized)
	var sess sessionDTO
	tok := e.preToken()
	e.call("POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": testPassword}, 200, &sess, hdr("X-CSRF-Token", tok))
	e.csrf = sess.CSRFToken
	var res struct {
		Sessions []store.ActiveSession `json:"sessions"`
	}
	e.call("GET", path, nil, 200, &res)
	if len(res.Sessions) != 2 {
		t.Fatal(len(res.Sessions))
	}
	for _, a := range res.Sessions {
		url := path + "/" + a.ID
		if a.Current {
			e.fail("DELETE", url, nil, 404, codeNotFound)
			continue
		}
		e.fail("DELETE", url, nil, http.StatusForbidden, codeCSRF, noCSRF)
		e.call("DELETE", url, nil, 204, nil)
	}
	e.call("GET", path, nil, 200, &res)
	if len(res.Sessions) != 1 || !res.Sessions[0].Current {
		t.Fatal("wrong session revoked")
	}
	e.c.Jar = first
	e.fail("GET", "/api/v1/auth/session", nil, 401, auth.CodeUnauthorized)
}

func TestExpiredReadDoesNotClearNewCookie(t *testing.T) {
	e := newEnv(t)
	res := e.fail("GET", "/api/v1/auth/session", nil, http.StatusUnauthorized, auth.CodeUnauthorized, func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "oraos_session", Value: "expired"})
	})
	if len(res.Cookies()) != 0 {
		t.Fatal("eine verspätete 401-Antwort darf kein Cookie überschreiben")
	}
}
