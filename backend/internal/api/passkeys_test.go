package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"oraos/internal/store"
)

func TestPasskeyEndpoints(t *testing.T) {
	e := newEnv(t)
	const path = "/api/v1/auth/passkeys"
	local := hdr("Origin", e.ts.URL)
	empty := map[string]any{}
	e.call("GET", path, nil, 401, nil)
	e.call("POST", path+"/login/begin", empty, 403, nil, local)
	pre := hdr("X-CSRF-Token", e.preToken())
	e.call("POST", path+"/login/begin", empty, 400, nil, pre, hdr("Origin", e.ts.URL))
	e.ts.URL = strings.Replace(e.ts.URL, "127.0.0.1", "localhost", 1)
	local = hdr("Origin", e.ts.URL)
	pre = hdr("X-CSRF-Token", e.preToken())
	var login struct {
		ID        string
		PublicKey struct{ RPID, UserVerification, Challenge string }
	}
	e.call("POST", path+"/login/begin", empty, 200, &login, pre, local)
	if login.ID == "" || login.PublicKey.RPID != "localhost" || login.PublicKey.UserVerification != "required" || login.PublicKey.Challenge == "" {
		t.Fatalf("Anmeldung: %+v", login)
	}
	e.call("POST", path+"/login/finish", map[string]any{"id": login.ID, "credential": empty, "remember": false}, 401, nil, pre, local)
	e.setup()
	e.call("GET", path, nil, 200, nil)
	add := map[string]string{"password": "falsch", "name": "Gerät"}
	e.call("POST", path+"/register/begin", add, 403, nil, local)
	add["password"] = testPassword
	var reg struct {
		ID        string
		PublicKey struct {
			AuthenticatorSelection struct{ ResidentKey, UserVerification string }
		}
	}
	e.call("POST", path+"/register/begin", add, 200, &reg, local)
	sel := reg.PublicKey.AuthenticatorSelection
	if reg.ID == "" || sel.ResidentKey != "required" || sel.UserVerification != "required" {
		t.Fatalf("Registrierung: %+v", reg)
	}
	e.call("POST", path+"/register/finish", map[string]any{"id": reg.ID, "credential": empty}, 400, nil, local)
	if keys, err := e.st.Passkeys(t.Context(), 1); err != nil || len(keys) != 0 {
		t.Fatal("ungültige Registrierung gespeichert")
	}
}

func TestPasskeyLimits(t *testing.T) {
	now := time.Now()
	s := New(Deps{Now: func() time.Time { return now }})
	send := func(ip string, uid int64, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "https://nas.local", nil)
		r.RemoteAddr = "[" + ip + "]:1234"
		s.sendChallenge(w, r, passkeyFlow{uid: uid}, nil)
		if w.Code != want {
			t.Fatalf("Adresse %s, Konto %d: %d statt %d", ip, uid, w.Code, want)
		}
	}
	for range 16 {
		send("2001:db8::1", 0, 200)
	}
	send("2001:db8::2", 0, 429)
	send("2001:db8::2", 2, 200)
	send("2001:db8:0:1::1", 0, 200)
	now = now.Add(2 * time.Minute)
	send("2001:db8::2", 0, 200)
}

func TestPasskeyChallenge(t *testing.T) {
	now := time.Now()
	s := New(Deps{Now: func() time.Time { return now }})
	sess := store.Session{UserID: 2, ID: 5}
	origin := "https://nas.local"
	for _, tc := range []string{"gültig", "abgelaufen", "andere Sitzung", "Anmeldung statt Registrierung", "anderes Token", "anderer Ursprung"} {
		t.Run(tc, func(t *testing.T) {
			f := passkeyFlow{origin: origin, csrf: "token", uid: 2, sid: 5, expires: now.Add(time.Minute)}
			r := httptest.NewRequest("POST", origin, nil)
			r.Header.Set("X-CSRF-Token", "token")
			r.Header.Set("Origin", origin)
			switch tc {
			case "abgelaufen":
				f.expires = now
			case "andere Sitzung":
				f.sid++
			case "Anmeldung statt Registrierung":
				f.uid = 0
				f.sid = 0
			case "anderes Token":
				f.csrf = "anders"
			case "anderer Ursprung":
				f.origin = origin + ":8443"
			}
			s.passkeys.pending = map[string]passkeyFlow{"id": f}
			if _, ok := s.takeChallenge(r, "id", sess); ok != (tc == "gültig") {
				t.Fatalf("angenommen: %v", ok)
			}
			if _, ok := s.takeChallenge(r, "id", sess); ok {
				t.Fatal("Antwort erneut angenommen")
			}
		})
	}
}
