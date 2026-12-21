package installer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testCode = "ABCD-2345"

// testClock ist eine verstellbare Uhr für den Login-Limiter.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type serverEnv struct {
	in     *Installer
	ds     *DevSystem
	clock  *testClock
	local  http.Handler
	remote http.Handler
}

func newServerEnv(t *testing.T, code string) *serverEnv {
	t.Helper()
	in, ds := newDev(t)
	clock := &testClock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	ui := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<!doctype html><title>oraOS</title>"))
	})
	srv := NewServer(ServerConfig{Installer: in, Code: code, UI: ui, Now: clock.Now})
	return &serverEnv{in: in, ds: ds, clock: clock, local: srv.Local(), remote: srv.Remote()}
}

type reqOpt func(*http.Request)

func withCookie(c *http.Cookie) reqOpt {
	return func(r *http.Request) {
		if c != nil {
			r.AddCookie(c)
		}
	}
}

func withHeader(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }

func fromAddr(addr string) reqOpt { return func(r *http.Request) { r.RemoteAddr = addr } }

func withHost(host string) reqOpt { return func(r *http.Request) { r.Host = host } }

// do schickt eine Anfrage; body != "" wird als JSON gesendet.
func do(h http.Handler, method, path, body string, opts ...reqOpt) *httptest.ResponseRecorder {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	r.Host = "192.0.2.10"
	r.RemoteAddr = "192.0.2.50:40000"
	for _, o := range opts {
		o(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func local(h http.Handler, method, path, body string, opts ...reqOpt) *httptest.ResponseRecorder {
	return do(h, method, path, body, append([]reqOpt{withHost("127.0.0.1:8090"), fromAddr("127.0.0.1:51000")}, opts...)...)
}

type apiError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Field   string `json:"field"`
	} `json:"error"`
}

func errCode(t *testing.T, w *httptest.ResponseRecorder) apiError {
	t.Helper()
	var e apiError
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("keine Fehlerantwort (%d): %s", w.Code, w.Body.String())
	}
	return e
}

func expect(t *testing.T, w *httptest.ResponseRecorder, status int, code string) apiError {
	t.Helper()
	if w.Code != status {
		t.Fatalf("Status %d, erwartet %d: %s", w.Code, status, w.Body.String())
	}
	if code == "" {
		return apiError{}
	}
	e := errCode(t, w)
	if e.Error.Code != code {
		t.Fatalf("Fehlercode %q, erwartet %q: %s", e.Error.Code, code, w.Body.String())
	}
	return e
}

func sessionFrom(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Errorf("Cookie-Attribute: %+v", c)
			}
			return c
		}
	}
	t.Fatalf("kein Sitzungs-Cookie: %v", w.Result().Cookies())
	return nil
}

func login(t *testing.T, e *serverEnv) *http.Cookie {
	t.Helper()
	w := do(e.remote, "POST", "/api/install/login", `{"code":"abcd 2345"}`)
	expect(t, w, http.StatusOK, "")
	return sessionFrom(t, w)
}

func startBody(t *testing.T, e *serverEnv) string {
	t.Helper()
	b, err := json.Marshal(validSettings(t, e.in))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRemoteRequiresLogin(t *testing.T) {
	e := newServerEnv(t, testCode)

	w := do(e.remote, "GET", "/api/install/info", "")
	expect(t, w, http.StatusOK, "")
	var info InfoResponse
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Local || info.Authenticated || !info.RemoteEnabled || info.Product != "oraOS" || info.MinPassword == 0 {
		t.Errorf("info: %+v", info)
	}
	if w.Header().Get("X-Frame-Options") != "DENY" || w.Header().Get("Content-Security-Policy") == "" ||
		w.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" || w.Header().Get("Permissions-Policy") == "" {
		t.Errorf("Sicherheits-Header fehlen: %v", w.Header())
	}
	pp := map[string]bool{}
	for _, d := range strings.Split(w.Header().Get("Permissions-Policy"), ",") {
		pp[strings.TrimSpace(d)] = true
	}
	for _, f := range []string{"camera", "microphone", "geolocation", "payment", "usb", "serial"} {
		if !pp[f+"=()"] {
			t.Errorf("Permissions-Policy ohne %s=(): %q", f, w.Header().Get("Permissions-Policy"))
		}
	}
	for _, d := range []string{"object-src 'none'", "frame-ancestors 'none'", "script-src 'self'"} {
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), d) {
			t.Errorf("CSP ohne %s: %q", d, w.Header().Get("Content-Security-Policy"))
		}
	}

	for _, p := range []string{"/api/install/disks", "/api/install/status", "/api/install/log"} {
		expect(t, do(e.remote, "GET", p, ""), http.StatusUnauthorized, "unauthenticated")
	}
	expect(t, do(e.remote, "POST", "/api/install/start", startBody(t, e)), http.StatusUnauthorized, "unauthenticated")
	expect(t, do(e.remote, "POST", "/api/install/power", `{"action":"reboot"}`), http.StatusUnauthorized, "unauthenticated")
	// Ausgedachte Sitzungen gelten nicht.
	fake := &http.Cookie{Name: sessionCookie, Value: strings.Repeat("A", 43)}
	expect(t, do(e.remote, "GET", "/api/install/disks", "", withCookie(fake)), http.StatusUnauthorized, "unauthenticated")

	// Die Oberfläche selbst ist ohne Anmeldung erreichbar.
	if w := do(e.remote, "GET", "/", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "oraOS") {
		t.Errorf("UI: %d %s", w.Code, w.Body.String())
	}
	expect(t, do(e.remote, "GET", "/api/gibts-nicht", ""), http.StatusNotFound, "not_found")
}

func TestRemoteLoginFlow(t *testing.T) {
	e := newServerEnv(t, testCode)
	expect(t, do(e.remote, "POST", "/api/install/login", `{"code":"ABCD-9999"}`), http.StatusUnauthorized, "bad_code")
	expect(t, do(e.remote, "POST", "/api/install/login", `{"code":""}`), http.StatusUnauthorized, "bad_code")

	c := login(t, e)
	w := do(e.remote, "GET", "/api/install/info", "", withCookie(c))
	var info InfoResponse
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil || !info.Authenticated {
		t.Fatalf("info nach Login: %s", w.Body.String())
	}
	w = do(e.remote, "GET", "/api/install/disks", "", withCookie(c))
	expect(t, w, http.StatusOK, "")
	var list DiskList
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Disks) == 0 {
		t.Fatalf("disks: %s", w.Body.String())
	}

	// Installation über die Schnittstelle.
	w = do(e.remote, "POST", "/api/install/start", startBody(t, e), withCookie(c), withHeader("Origin", "http://192.0.2.10"))
	expect(t, w, http.StatusAccepted, "")
	st := waitPhase(t, e.in)
	if st.Phase != PhaseDone {
		t.Fatalf("Phase %s: %s", st.Phase, st.Error)
	}
	w = do(e.remote, "GET", "/api/install/status", "", withCookie(c))
	var got Status
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Phase != PhaseDone || got.Percent != 100 {
		t.Fatalf("status: %s", w.Body.String())
	}
	w = do(e.remote, "GET", "/api/install/log?since=0", "", withCookie(c))
	var logs LogResponse
	if err := json.Unmarshal(w.Body.Bytes(), &logs); err != nil {
		t.Fatalf("log: %s", w.Body.String())
	}
	if len(logs.Entries) == 0 {
		t.Fatalf("log leer: %s", w.Body.String())
	}
	expect(t, do(e.remote, "GET", "/api/install/log?since=abc", "", withCookie(c)), http.StatusBadRequest, "")
	expect(t, do(e.remote, "POST", "/api/install/start", startBody(t, e), withCookie(c)), http.StatusConflict, "done")

	// Abmelden beendet die Sitzung.
	expect(t, do(e.remote, "POST", "/api/install/logout", "", withCookie(c)), http.StatusOK, "")
	expect(t, do(e.remote, "GET", "/api/install/status", "", withCookie(c)), http.StatusUnauthorized, "unauthenticated")
}

func TestRemoteLoginRateLimit(t *testing.T) {
	e := newServerEnv(t, testCode)
	for i := range 5 {
		expect(t, do(e.remote, "POST", "/api/install/login", `{"code":"falsch"}`), http.StatusUnauthorized, "bad_code")
		_ = i
	}
	w := do(e.remote, "POST", "/api/install/login", `{"code":"`+testCode+`"}`)
	expect(t, w, http.StatusTooManyRequests, "")
	if w.Header().Get("Retry-After") == "" {
		t.Error("Retry-After fehlt")
	}
	// Eine andere Adresse ist nicht betroffen.
	expect(t, do(e.remote, "POST", "/api/install/login", `{"code":"`+testCode+`"}`, fromAddr("192.0.2.51:40000")), http.StatusOK, "")
	// Nach einer Minute geht es wieder.
	e.clock.Add(61 * time.Second)
	expect(t, do(e.remote, "POST", "/api/install/login", `{"code":"`+testCode+`"}`), http.StatusOK, "")
}

func TestRemoteDisabledWithoutCode(t *testing.T) {
	e := newServerEnv(t, "")
	expect(t, do(e.remote, "POST", "/api/install/login", `{"code":""}`), http.StatusForbidden, "remote_disabled")
	var info InfoResponse
	if err := json.Unmarshal(do(e.remote, "GET", "/api/install/info", "").Body.Bytes(), &info); err != nil || info.RemoteEnabled {
		t.Errorf("info: %+v %v", info, err)
	}
}

func TestRequestChecks(t *testing.T) {
	e := newServerEnv(t, testCode)
	c := login(t, e)
	expect(t, do(e.remote, "POST", "/api/install/start", startBody(t, e), withCookie(c), withHeader("Origin", "https://evil.example")),
		http.StatusForbidden, "csrf_failed")
	expect(t, do(e.remote, "POST", "/api/install/start", startBody(t, e), withCookie(c), withHeader("Sec-Fetch-Site", "cross-site")),
		http.StatusForbidden, "csrf_failed")
	expect(t, do(e.remote, "POST", "/api/install/start", startBody(t, e), withCookie(c), withHeader("Content-Type", "text/plain")),
		http.StatusUnsupportedMediaType, "")
	expect(t, do(e.remote, "POST", "/api/install/start", `{"disk":"x","extra":1}`, withCookie(c)), http.StatusBadRequest, "bad_request")
	expect(t, do(e.remote, "POST", "/api/install/start", `{"disk":"x"} {}`, withCookie(c)), http.StatusBadRequest, "bad_request")
	big := `{"disk":"` + strings.Repeat("x", 70<<10) + `"}`
	if w := do(e.remote, "POST", "/api/install/start", big, withCookie(c)); w.Code < 400 || w.Code >= 500 {
		t.Errorf("zu große Anfrage: %d", w.Code)
	}

	s := validSettings(t, e.in)
	s.Confirm = "falsch"
	b, _ := json.Marshal(s)
	fe := expect(t, do(e.remote, "POST", "/api/install/start", string(b), withCookie(c)), http.StatusBadRequest, "invalid")
	if fe.Error.Field != "confirm" || fe.Error.Message == "" {
		t.Errorf("Feldfehler: %+v", fe)
	}
	expect(t, do(e.remote, "POST", "/api/install/power", `{"action":"format"}`, withCookie(c)), http.StatusBadRequest, "bad_action")
	if st := e.in.Status(); st.Phase != PhaseIdle {
		t.Errorf("Phase: %s", st.Phase)
	}
}

func TestLocalOnlyLoopback(t *testing.T) {
	e := newServerEnv(t, testCode)
	// Lokal ohne Anmeldung.
	w := local(e.local, "GET", "/api/install/info", "")
	expect(t, w, http.StatusOK, "")
	var info InfoResponse
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil || !info.Local || !info.Authenticated {
		t.Fatalf("info: %s", w.Body.String())
	}
	expect(t, local(e.local, "GET", "/api/install/disks", ""), http.StatusOK, "")
	expect(t, local(e.local, "GET", "/api/install/disks", "", withHost("localhost:8090"), fromAddr("[::1]:5000")), http.StatusOK, "")
	// Kein Login-Endpunkt lokal.
	expect(t, local(e.local, "POST", "/api/install/login", `{"code":"`+testCode+`"}`), http.StatusNotFound, "not_found")

	// DNS-Rebinding und fremde Absender.
	expect(t, local(e.local, "GET", "/api/install/disks", "", withHost("evil.example:8090")), http.StatusForbidden, "forbidden_host")
	expect(t, local(e.local, "GET", "/api/install/disks", "", fromAddr("192.0.2.50:40000")), http.StatusForbidden, "forbidden_host")
	expect(t, local(e.local, "GET", "/", "", withHost("192.0.2.10")), http.StatusForbidden, "forbidden_host")

	// Neustart lokal.
	w = local(e.local, "POST", "/api/install/power", `{"action":"poweroff"}`, withHeader("Origin", "http://127.0.0.1:8090"))
	expect(t, w, http.StatusAccepted, "")
	deadline := time.Now().Add(5 * time.Second)
	for e.ds.Fake().Power() != "poweroff" {
		if time.Now().After(deadline) {
			t.Fatalf("nicht ausgeschaltet: %q", e.ds.Fake().Power())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLocalAccessInfo(t *testing.T) {
	in, _ := newDev(t)
	access := func() Access {
		return Access{URLs: []string{"https://192.0.2.10"}, Fingerprint: "AA:BB"}
	}
	srv := NewServer(ServerConfig{Installer: in, Code: "abcd 2345", Access: access})

	var info InfoResponse
	w := local(srv.Local(), http.MethodGet, "/api/install/info", "")
	expect(t, w, http.StatusOK, "")
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Access == nil || info.Access.Code != "ABCD-2345" ||
		len(info.Access.URLs) != 1 || info.Access.Fingerprint != "AA:BB" {
		t.Fatalf("lokale Info: %+v", info.Access)
	}

	// Im Netzwerk gibt es den Code nie – auch nicht nach der Anmeldung.
	remote := srv.Remote()
	w = do(remote, http.MethodPost, "/api/install/login", `{"code":"abcd 2345"}`)
	expect(t, w, http.StatusOK, "")
	cookie := sessionFrom(t, w)
	for _, c := range []*http.Cookie{nil, cookie} {
		w := do(remote, http.MethodGet, "/api/install/info", "", withCookie(c))
		if strings.Contains(w.Body.String(), "ABCD") || strings.Contains(w.Body.String(), `"access"`) {
			t.Fatalf("Fernzugriff verrät den Code: %s", w.Body.String())
		}
	}

	// Ohne Zugangscode zeigt auch der Kiosk nichts an.
	srv = NewServer(ServerConfig{Installer: in, Access: access})
	w = local(srv.Local(), http.MethodGet, "/api/install/info", "")
	if strings.Contains(w.Body.String(), `"access"`) {
		t.Fatalf("ohne Code: %s", w.Body.String())
	}

	for in, want := range map[string]string{"ABCD2345": "ABCD-2345", "ABC": "ABC", "ABCDEFGHJK": "ABCD-EFGH-JK", "": ""} {
		if got := FormatCode(in); got != want {
			t.Errorf("FormatCode(%q) = %q, erwartet %q", in, got, want)
		}
	}
}
