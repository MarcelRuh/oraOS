package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	apispec "oraos/api"
	"oraos/internal/auth"
	"oraos/internal/events"
	"oraos/internal/fakesys"
	"oraos/internal/plans"
	"oraos/internal/smart"
	"oraos/internal/store"
	"oraos/internal/system"
)

// Die Tests hier laufen gegen den vollständigen HTTP-Stack (Middleware,
// Sitzungen, CSRF, Rate-Limits) mit echter SQLite-Datenbank. Nur die
// Systembefehle sind simuliert (internal/fakesys).
//
// Hinweis: Anmeldung und Einrichtung nutzen die echten Argon2id-Parameter
// (64 MiB) – deshalb so wenige Logins wie möglich.

const testPassword = "Korrekt-Pferd-Batterie-9"

type env struct {
	t   *testing.T
	st  *store.Store
	fs  *fakesys.System
	srv *Server
	ts  *httptest.Server
	c   *http.Client // mit Cookie-Speicher

	mu   sync.Mutex
	code string // aktueller Einrichtungs-Code

	csrf string // CSRF-Token der aktuellen Sitzung

	hub *events.Hub
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	st, err := store.Open(ctx, dataDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	e := &env{t: t, st: st, fs: fakesys.New()}
	scanner := e.fs.Scanner(false)
	svc := &plans.Service{Store: st, Disks: scanner, Run: e.fs, MountpointBusy: e.fs.MountpointBusy}
	am := auth.New(st, nil, 2)
	am.OnSetupCode = func(code string, _ time.Time) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.code = code
	}
	if err := am.EnsureSetupCode(ctx, true); err != nil {
		t.Fatal(err)
	}
	e.hub = events.New()
	sys := &system.Service{Store: st, Run: e.fs, Dev: true, Version: "0.1.0-test",
		PowerDelay: time.Millisecond, Events: e.hub}
	e.srv = New(Deps{
		Store: st, Auth: am, Plans: svc, Disks: scanner,
		SMART: smart.NewService(e.fs, 0, 0), Run: e.fs, Spec: apispec.Spec,
		System: sys, Sampler: system.NewSampler(sys), Updater: system.NewUpdater(sys, t.TempDir()),
		Backups: &system.Backups{S: sys, DataDir: dataDir}, Hub: e.hub,
	})
	e.ts = httptest.NewServer(e.srv.Handler())
	t.Cleanup(e.ts.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	e.c = &http.Client{Jar: jar, Timeout: 30 * time.Second}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := svc.Wait(ctx); err != nil {
			t.Errorf("Aufträge laufen noch: %v", err)
		}
		if _, err := st.VerifyAudit(context.Background()); err != nil {
			t.Errorf("Audit-Kette kaputt: %v", err)
		}
	})
	return e
}

// opt verändert eine Anfrage vor dem Senden.
type opt func(*http.Request)

func hdr(k, v string) opt { return func(r *http.Request) { r.Header.Set(k, v) } }

// noCSRF entfernt das automatisch gesetzte CSRF-Token.
func noCSRF(r *http.Request) { r.Header.Del("X-CSRF-Token") }

// req sendet eine Anfrage. body: nil, string (roh, ohne Content-Type) oder
// ein Wert, der als JSON gesendet wird. Verändernde Anfragen bekommen das
// CSRF-Token der aktuellen Sitzung.
func (e *env) req(method, path string, body any, opts ...opt) *http.Response {
	e.t.Helper()
	var rd io.Reader
	ctype := ""
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
		ctype = "application/json"
	default:
		buf, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(buf)
		ctype = "application/json"
	}
	r, err := http.NewRequest(method, e.ts.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	if !safeMethod(method) && e.csrf != "" {
		r.Header.Set("X-CSRF-Token", e.csrf)
	}
	for _, o := range opts {
		o(r)
	}
	res, err := e.c.Do(r)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	e.t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

// call sendet eine Anfrage, erwartet den Status und liest die Antwort nach out.
func (e *env) call(method, path string, body any, want int, out any, opts ...opt) *http.Response {
	e.t.Helper()
	res := e.req(method, path, body, opts...)
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	if res.StatusCode != want {
		e.t.Fatalf("%s %s: Status %d, erwartet %d – %s", method, path, res.StatusCode, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			e.t.Fatalf("%s %s: Antwort nicht lesbar: %v – %s", method, path, err, raw)
		}
	}
	return res
}

// fail erwartet eine Fehlerantwort mit Status und Code.
func (e *env) fail(method, path string, body any, wantStatus int, wantCode string, opts ...opt) *http.Response {
	e.t.Helper()
	res := e.req(method, path, body, opts...)
	raw, _ := io.ReadAll(res.Body)
	var eb ErrorBody
	if err := json.Unmarshal(raw, &eb); err != nil {
		e.t.Fatalf("%s %s: kein JSON-Fehler: %s", method, path, raw)
	}
	if res.StatusCode != wantStatus || eb.Error.Code != wantCode {
		e.t.Fatalf("%s %s: %d/%q, erwartet %d/%q – %s", method, path,
			res.StatusCode, eb.Error.Code, wantStatus, wantCode, raw)
	}
	if eb.Error.Message == "" {
		e.t.Errorf("%s %s: Fehlermeldung fehlt", method, path)
	}
	return res
}

// preToken holt das Vor-Anmelde-CSRF-Token (setzt das Cookie im Jar).
func (e *env) preToken() string {
	e.t.Helper()
	var out struct {
		CSRFToken string `json:"csrfToken"`
	}
	e.call("GET", "/api/v1/auth/csrf", nil, http.StatusOK, &out)
	if !validToken(out.CSRFToken) {
		e.t.Fatalf("ungültiges Token %q", out.CSRFToken)
	}
	return out.CSRFToken
}

// setup legt das erste Admin-Konto an; danach ist der Client angemeldet.
func (e *env) setup() sessionDTO {
	e.t.Helper()
	e.mu.Lock()
	code := e.code
	e.mu.Unlock()
	if code == "" {
		e.t.Fatal("kein Einrichtungs-Code angezeigt")
	}
	tok := e.preToken()
	var sess sessionDTO
	e.call("POST", "/api/v1/setup",
		map[string]string{"code": code, "name": "admin", "password": testPassword},
		http.StatusCreated, &sess, hdr("X-CSRF-Token", tok))
	if sess.CSRFToken == "" || sess.User.Role != store.RoleAdmin {
		e.t.Fatalf("Sitzung nach Einrichtung: %+v", sess)
	}
	e.csrf = sess.CSRFToken
	return sess
}

func (e *env) disk(kernel string) string {
	e.t.Helper()
	d := e.fs.Disk(kernel)
	if d == nil {
		e.t.Fatalf("Platte %s fehlt im Testsystem", kernel)
	}
	return d.ByID()
}

func (e *env) waitJob(id string) jobDTO {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var j jobDTO
		e.call("GET", "/api/v1/jobs/"+id, nil, http.StatusOK, &j)
		if j.State == store.JobDone || j.State == store.JobFailed {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatalf("Auftrag %s wurde nicht fertig", id)
	return jobDTO{}
}

// TestPoolCreateEndToEnd ist das Ziel von Phase 1: Ersteinrichtung,
// Platten ansehen, Pool planen (Trockenlauf), bestätigen, anlegen.
func TestPoolCreateEndToEnd(t *testing.T) {
	e := newEnv(t)

	var need map[string]bool
	e.call("GET", "/api/v1/setup", nil, http.StatusOK, &need)
	if !need["needed"] {
		t.Fatal("Einrichtung sollte ausstehen")
	}
	// Ohne Konto keine Platten.
	e.fail("GET", "/api/v1/disks", nil, http.StatusUnauthorized, auth.CodeUnauthorized)

	e.setup()
	e.call("GET", "/api/v1/setup", nil, http.StatusOK, &need)
	if need["needed"] {
		t.Fatal("Einrichtung sollte abgeschlossen sein")
	}
	var sess sessionDTO
	e.call("GET", "/api/v1/auth/session", nil, http.StatusOK, &sess)
	if sess.User.Name != "admin" || sess.CSRFToken != e.csrf {
		t.Fatalf("Sitzung: %+v", sess)
	}

	// Inventur: Systemplatte gesperrt (Regel 1), Platte mit Daten markiert (Regel 5).
	var inv struct {
		Disks []struct {
			ByID    string `json:"byId"`
			DevPath string `json:"devPath"`
			Serial  string `json:"serial"`
			Role    string `json:"role"`
			HasData bool   `json:"hasData"`
		} `json:"disks"`
		FailClosed bool `json:"failClosed"`
	}
	e.call("GET", "/api/v1/disks", nil, http.StatusOK, &inv)
	if inv.FailClosed || len(inv.Disks) != 5 {
		t.Fatalf("Inventur: %+v", inv)
	}
	roles := map[string]string{}
	data := map[string]bool{}
	for _, d := range inv.Disks {
		roles[d.DevPath] = d.Role
		data[d.DevPath] = d.HasData
		if !strings.HasPrefix(d.ByID, "/dev/disk/by-id/") {
			t.Errorf("%s ohne by-id-Pfad: %q", d.DevPath, d.ByID)
		}
	}
	if roles["/dev/sda"] != "system" || roles["/dev/sdb"] != "available" || !data["/dev/sdd"] || data["/dev/sdb"] {
		t.Fatalf("Rollen %v, Daten %v", roles, data)
	}

	sdb, sdc := e.disk("/dev/sdb"), e.disk("/dev/sdc")

	// Aufteilungen (verändert nichts).
	var lc struct {
		Options     []struct{ Kind string } `json:"options"`
		Recommended *struct {
			Kind      string `json:"kind"`
			DiskCount int    `json:"diskCount"`
		} `json:"recommended"`
	}
	e.call("POST", "/api/v1/pools/layouts", map[string]any{"disks": []string{sdb, sdc}}, http.StatusOK, &lc)
	if lc.Recommended == nil || lc.Recommended.Kind != "mirror" || lc.Recommended.DiskCount != 2 {
		t.Fatalf("Empfehlung: %+v", lc)
	}

	// Die Systemplatte kommt nie in einen Plan (Regel 1).
	e.fail("POST", "/api/v1/plans", map[string]any{"action": plans.ActionPoolCreate,
		"pool": map[string]any{"name": "tank", "disks": []string{sdb, e.disk("/dev/sda")}}},
		http.StatusConflict, plans.CodeDiskNotAvailable)
	// Nur by-id-Pfade (Regel 3).
	e.fail("POST", "/api/v1/plans", map[string]any{"action": plans.ActionPoolCreate,
		"pool": map[string]any{"name": "tank", "disks": []string{"/dev/sdb", "/dev/sdc"}}},
		http.StatusBadRequest, plans.CodeInvalidDisk)

	// Trockenlauf.
	var pv plans.Preview
	res := e.call("POST", "/api/v1/plans", map[string]any{"action": plans.ActionPoolCreate,
		"pool": map[string]any{"name": "tank", "disks": []string{sdb, sdc}}}, http.StatusCreated, &pv)
	if loc := res.Header.Get("Location"); loc != "/api/v1/plans/"+pv.ID {
		t.Errorf("Location %q", loc)
	}
	if pv.State != store.PlanReady || pv.ConfirmText != "tank" || pv.ConfirmKind != "pool" || len(pv.Commands) == 0 {
		t.Fatalf("Vorschau: %+v", pv)
	}
	if !slices.ContainsFunc(pv.Commands, func(c []string) bool { return len(c) > 1 && path.Base(c[0]) == "zpool" && c[1] == "create" }) {
		t.Fatalf("Vorschau ohne zpool create: %v", pv.Commands)
	}
	if d := e.fs.Destructive(); len(d) != 0 {
		t.Fatalf("Trockenlauf hat etwas verändert: %v", d)
	}
	var got plans.Preview
	e.call("GET", "/api/v1/plans/"+pv.ID, nil, http.StatusOK, &got)
	if got.ID != pv.ID || got.State != store.PlanReady {
		t.Fatalf("Plan: %+v", got)
	}

	// Falsche Bestätigung (Regel 2): abgelehnt, Plan bleibt bereit.
	e.fail("POST", "/api/v1/plans/"+pv.ID+"/execute", map[string]string{"confirm": "Tank"},
		http.StatusBadRequest, plans.CodeConfirmMismatch)
	if d := e.fs.Destructive(); len(d) != 0 {
		t.Fatalf("Falsche Bestätigung hat etwas verändert: %v", d)
	}

	// Ausführen.
	var ex executeResponse
	res = e.call("POST", "/api/v1/plans/"+pv.ID+"/execute", map[string]string{"confirm": "tank"},
		http.StatusAccepted, &ex)
	if ex.JobID == "" || res.Header.Get("Location") != "/api/v1/jobs/"+ex.JobID {
		t.Fatalf("Antwort %+v, Location %q", ex, res.Header.Get("Location"))
	}
	j := e.waitJob(ex.JobID)
	if j.State != store.JobDone || j.Progress != 1 || j.PlanID != pv.ID {
		t.Fatalf("Auftrag: %+v", j)
	}
	if p := e.fs.Pools(); !slices.Equal(p, []string{"tank"}) {
		t.Fatalf("Pools im System: %v", p)
	}
	if d := e.fs.Destructive(); len(d) != 1 || !strings.HasPrefix(d[0], "zpool create") {
		t.Fatalf("verändernde Befehle: %v", d)
	}
	for _, c := range e.fs.Destructive() {
		if strings.Contains(c, " /dev/sd") {
			t.Errorf("Befehl nutzt Kernel-Namen statt by-id (Regel 3): %s", c)
		}
	}

	// Ein Plan läuft nur einmal.
	e.fail("POST", "/api/v1/plans/"+pv.ID+"/execute", map[string]string{"confirm": "tank"},
		http.StatusConflict, plans.CodePlanNotReady)

	var pools poolsResponse
	e.call("GET", "/api/v1/pools", nil, http.StatusOK, &pools)
	if !pools.ZFSAvailable || len(pools.Pools) != 1 || pools.Pools[0].Name != "tank" || len(pools.Pools[0].Vdevs) == 0 {
		t.Fatalf("Pools: %+v", pools)
	}

	// Gleicher Name noch einmal: vergeben.
	e.fail("POST", "/api/v1/plans", map[string]any{"action": plans.ActionPoolCreate,
		"pool": map[string]any{"name": "tank", "disks": []string{e.disk("/dev/sde")}}},
		http.StatusConflict, plans.CodePoolNameTaken)

	var jobs struct {
		Jobs []jobDTO `json:"jobs"`
	}
	e.call("GET", "/api/v1/jobs", nil, http.StatusOK, &jobs)
	if len(jobs.Jobs) != 1 || jobs.Jobs[0].ID != ex.JobID {
		t.Fatalf("Aufträge: %+v", jobs)
	}

	// Audit: jeder Schritt protokolliert, Kette intakt.
	var audit struct {
		Entries []auditDTO `json:"entries"`
	}
	e.call("GET", "/api/v1/audit", nil, http.StatusOK, &audit)
	var events []string
	for i := len(audit.Entries) - 1; i >= 0; i-- {
		if a := audit.Entries[i]; a.PlanID == pv.ID {
			events = append(events, a.Event)
			if a.UserName != "admin" || a.Hash == "" {
				t.Errorf("Audit-Eintrag: %+v", a)
			}
		}
	}
	for _, ev := range []string{"planned", "rejected", "started", "command", "done"} {
		if !slices.Contains(events, ev) {
			t.Errorf("Audit-Ereignis %q fehlt: %v", ev, events)
		}
	}
	var ver struct {
		OK      bool `json:"ok"`
		Entries int  `json:"entries"`
	}
	e.call("GET", "/api/v1/audit/verify", nil, http.StatusOK, &ver)
	if !ver.OK || ver.Entries < len(events) {
		t.Fatalf("Prüfung: %+v", ver)
	}

	// Abmelden, danach erneut anmelden.
	e.call("POST", "/api/v1/auth/logout", nil, http.StatusNoContent, nil)
	e.fail("GET", "/api/v1/auth/session", nil, http.StatusUnauthorized, auth.CodeUnauthorized)
	e.csrf = ""
	tok := e.preToken()
	e.fail("POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": "falsch-falsch-falsch"},
		http.StatusUnauthorized, auth.CodeLoginFailed, hdr("X-CSRF-Token", tok))
	tok = e.preToken()
	e.call("POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": testPassword},
		http.StatusOK, &sess, hdr("X-CSRF-Token", tok))
	e.csrf = sess.CSRFToken
	e.call("GET", "/api/v1/auth/session", nil, http.StatusOK, nil)
}

// TestSecurityChecks: CSRF, Herkunft, Formate, Rechte, Grenzen.
func TestSecurityChecks(t *testing.T) {
	e := newEnv(t)
	e.setup()
	sdb, sdc := e.disk("/dev/sdb"), e.disk("/dev/sdc")
	plan := map[string]any{"action": plans.ActionPoolCreate,
		"pool": map[string]any{"name": "tank", "disks": []string{sdb, sdc}}}

	t.Run("CSRF", func(t *testing.T) {
		e.t = t
		e.fail("POST", "/api/v1/plans", plan, http.StatusForbidden, codeCSRF, noCSRF)
		e.fail("POST", "/api/v1/plans", plan, http.StatusForbidden, codeCSRF, hdr("X-CSRF-Token", "falsch"))
		e.fail("POST", "/api/v1/auth/logout", nil, http.StatusForbidden, codeCSRF, noCSRF)
	})
	t.Run("Herkunft", func(t *testing.T) {
		e.t = t
		e.fail("POST", "/api/v1/plans", plan, http.StatusForbidden, codeCSRF, hdr("Origin", "http://boese.example"))
		e.fail("POST", "/api/v1/plans", plan, http.StatusForbidden, codeCSRF, hdr("Sec-Fetch-Site", "cross-site"))
		e.fail("POST", "/api/v1/plans", plan, http.StatusForbidden, codeCSRF, hdr("Sec-Fetch-Site", "same-site"))
		// Eigene Herkunft ist erlaubt.
		e.call("POST", "/api/v1/plans", plan, http.StatusCreated, nil,
			hdr("Origin", e.ts.URL), hdr("Sec-Fetch-Site", "same-origin"))
	})
	t.Run("Format", func(t *testing.T) {
		e.t = t
		e.fail("POST", "/api/v1/plans", `{"action":"pool.create"}`, http.StatusUnsupportedMediaType, codeUnsupportedType)
		e.fail("POST", "/api/v1/plans", `{"action":"pool.create"}`, http.StatusUnsupportedMediaType, codeUnsupportedType,
			hdr("Content-Type", "text/plain"))
		e.fail("POST", "/api/v1/plans", map[string]any{"action": plans.ActionPoolCreate, "boese": true},
			http.StatusBadRequest, codeBadRequest)
		e.fail("POST", "/api/v1/plans", []byte(`{"action":"pool.create"}{}`), http.StatusBadRequest, codeBadRequest)
		e.fail("POST", "/api/v1/plans", []byte(`{`), http.StatusBadRequest, codeBadRequest)
		e.fail("POST", "/api/v1/plans", map[string]any{"action": "disk.wipe"}, http.StatusBadRequest, "unknown_action")
		e.fail("POST", "/api/v1/plans", map[string]any{"action": plans.ActionPoolCreate}, http.StatusBadRequest, codeBadRequest)
		big := []byte(`{"action":"` + strings.Repeat("x", maxBody) + `"}`)
		e.fail("POST", "/api/v1/plans", big, http.StatusRequestEntityTooLarge, codeTooLarge)
	})
	t.Run("Poolname", func(t *testing.T) {
		e.t = t
		for _, name := range []string{"", "Tank", "mirror", "a b", "../x", "c0t0d0"} {
			e.fail("POST", "/api/v1/plans", map[string]any{"action": plans.ActionPoolCreate,
				"pool": map[string]any{"name": name, "disks": []string{sdb}}},
				http.StatusBadRequest, plans.CodeInvalidPoolName)
		}
	})
	t.Run("Unbekannt", func(t *testing.T) {
		e.t = t
		e.fail("GET", "/api/v1/plans/gibtsnicht", nil, http.StatusNotFound, plans.CodePlanNotFound)
		e.fail("DELETE", "/api/v1/plans/gibtsnicht", nil, http.StatusNotFound, plans.CodePlanNotFound)
		e.fail("GET", "/api/v1/jobs/gibtsnicht", nil, http.StatusNotFound, "job_not_found")
		e.fail("GET", "/api/v1/jobs?limit=999", nil, http.StatusBadRequest, codeBadRequest)
		e.fail("GET", "/api/v1/audit?limit=-1", nil, http.StatusBadRequest, codeBadRequest)
		e.fail("GET", "/api/v1/gibtsnicht", nil, http.StatusNotFound, "not_found")
		e.fail("DELETE", "/api/v1/disks", nil, http.StatusMethodNotAllowed, "method_not_allowed")
	})
	t.Run("Plan verwerfen", func(t *testing.T) {
		e.t = t
		var pv plans.Preview
		e.call("POST", "/api/v1/plans", plan, http.StatusCreated, &pv)
		e.call("DELETE", "/api/v1/plans/"+pv.ID, nil, http.StatusNoContent, nil)
		e.fail("POST", "/api/v1/plans/"+pv.ID+"/execute", map[string]string{"confirm": "tank"},
			http.StatusConflict, plans.CodePlanNotReady)
		if d := e.fs.Destructive(); len(d) != 0 {
			t.Fatalf("verworfener Plan hat etwas verändert: %v", d)
		}
	})
	t.Run("SMART", func(t *testing.T) {
		e.t = t
		e.fail("GET", "/api/v1/disks/a%20b/smart", nil, http.StatusBadRequest, "invalid_disk")
		e.fail("GET", "/api/v1/disks/..%2Fsda/smart", nil, http.StatusBadRequest, "invalid_disk")
		e.fail("GET", "/api/v1/disks/ata-GIBT_ES_NICHT/smart", nil, http.StatusNotFound, "disk_unknown")
		var rep map[string]any
		name := strings.TrimPrefix(sdb, "/dev/disk/by-id/")
		e.call("GET", "/api/v1/disks/"+name+"/smart", nil, http.StatusOK, &rep)
		if rep["serial"] != "WD-BBB222" {
			t.Fatalf("SMART: %v", rep)
		}
	})
	t.Run("Spezifikation", func(t *testing.T) {
		e.t = t
		res := e.req("GET", "/api/v1/openapi.yaml", nil)
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/yaml") ||
			!bytes.Equal(body, apispec.Spec) {
			t.Fatalf("Status %d, Content-Type %q, %d Byte", res.StatusCode, res.Header.Get("Content-Type"), len(body))
		}
	})
	t.Run("Einrichtung nur einmal", func(t *testing.T) {
		e.t = t
		e.fail("POST", "/api/v1/setup", map[string]string{"code": "X", "name": "zweiter", "password": testPassword},
			http.StatusForbidden, codeCSRF)
		tok := e.preToken()
		e.fail("POST", "/api/v1/setup", map[string]string{"code": "X", "name": "zweiter", "password": testPassword},
			http.StatusConflict, auth.CodeSetupDone, hdr("X-CSRF-Token", tok))
	})
	t.Run("Ohne Sitzung", func(t *testing.T) {
		e.t = t
		anon := &http.Client{Timeout: 10 * time.Second}
		for _, p := range []string{"/api/v1/disks", "/api/v1/pools", "/api/v1/audit", "/api/v1/system/processes", "/api/v1/auth/session"} {
			res, err := anon.Get(e.ts.URL + p)
			if err != nil {
				t.Fatal(err)
			}
			assertJSONError(t, res, http.StatusUnauthorized, auth.CodeUnauthorized)
		}
		r, _ := http.NewRequest("GET", e.ts.URL+"/api/v1/disks", nil)
		r.AddCookie(&http.Cookie{Name: "oraos_session", Value: "kaputt"})
		res, err := anon.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		assertJSONError(t, res, http.StatusUnauthorized, auth.CodeUnauthorized)
	})
	t.Run("Kein Admin", func(t *testing.T) {
		e.t = t
		ctx := context.Background()
		u, err := e.st.CreateUser(ctx, "gast", "x", store.RoleUser)
		if err != nil {
			t.Fatal(err)
		}
		tok, err := auth.RandomToken()
		if err != nil {
			t.Fatal(err)
		}
		h, _ := auth.TokenHash(tok)
		csrf, _ := auth.RandomToken()
		if _, err := e.st.CreateSession(ctx, h, u, csrf, "127.0.0.1", "test", 3600, 86400); err != nil {
			t.Fatal(err)
		}
		do := func(method, path, body string) *http.Response {
			r, _ := http.NewRequest(method, e.ts.URL+path, strings.NewReader(body))
			r.AddCookie(&http.Cookie{Name: "oraos_session", Value: tok})
			r.Header.Set("X-CSRF-Token", csrf)
			if body != "" {
				r.Header.Set("Content-Type", "application/json")
			}
			res, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			return res
		}
		res := do("GET", "/api/v1/auth/session", "")
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("eigene Sitzung: %d", res.StatusCode)
		}
		// Die persönliche Startseite darf ein Benutzer ändern, die des Admins bleibt unberührt.
		res = do("PUT", "/api/v1/home/layout", `{"widgets":[{"id":"network","position":"full"}]}`)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("eigene Startseite: %d", res.StatusCode)
		}
		res = do("PUT", "/api/v1/home/preferences", `{"count":5,"hideStopped":true,"favorites":["radarr"],"stats":true,"sort":"name:asc"}`)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("persönliche Auswahl: %d", res.StatusCode)
		}
		var prefs homePreferences
		e.call("GET", "/api/v1/home/preferences", nil, http.StatusOK, &prefs)
		if *prefs.Count != 3 || len(prefs.Favorites) != 0 {
			t.Fatal("Einstellungen eines anderen Kontos übernommen")
		}
		var layout homeLayout
		e.call("GET", "/api/v1/home/layout", nil, http.StatusOK, &layout)
		if len(layout.Widgets) != 0 {
			t.Fatalf("fremde Startseite übernommen: %+v", layout)
		}
		for _, c := range []struct{ m, p, b string }{
			{"GET", "/api/v1/disks", ""},
			{"GET", "/api/v1/audit", ""},
			{"GET", "/api/v1/terminal", ""},
			{"GET", "/api/v1/terminal/status", ""},
			{"GET", "/api/v1/apps/metrics/usage", ""},
			{"GET", "/api/v1/apps/example/metrics", ""},
			{"GET", "/api/v1/system/pi", ""},
			{"POST", "/api/v1/jobs/demo/cancel", "{}"},
			{"POST", "/api/v1/jobs/demo/retry", "{}"},
			{"GET", "/api/v1/apps/example/diagnosis", ""},
			{"GET", "/api/v1/lxc/usage", ""},
			{"GET", "/api/v1/system/processes", ""},
			{"GET", "/api/v1/system/energy", ""},
			{"GET", "/api/v1/system/history?days=1", ""},
			{"GET", "/api/v1/system/power/history?days=1", ""},
			{"POST", "/api/v1/system/energy", `{"action":"schedule","time":"19:45","confirm":true}`},
			{"POST", "/api/v1/system/repair", `{"service":"docker","confirm":"docker"}`},
			{"GET", "/api/v1/vms", ""},
			{"GET", "/api/v1/vms/0123456789abcdef/console", ""},
			{"POST", "/api/v1/vms", "{}"},
			{"PUT", "/api/v1/vms/0123456789abcdef", "{}"},
			{"GET", "/api/v1/vms/0123456789abcdef/snapshots", ""},
			{"POST", "/api/v1/vms/0123456789abcdef/snapshots", "{}"},
			{"POST", "/api/v1/vms/0123456789abcdef/preview", "{}"},
			{"POST", "/api/v1/vms/0123456789abcdef/action", "{}"},
			{"POST", "/api/v1/plans", `{"action":"pool.create","pool":{"name":"gast","disks":[]}}`},
		} {
			assertJSONError(t, do(c.m, c.p, c.b), http.StatusForbidden, codeForbidden)
		}
	})
	if d := e.fs.Destructive(); len(d) != 0 {
		t.Fatalf("Sicherheitstests haben etwas verändert: %v", d)
	}
}

// TestLoginRateLimit: Anmelde-Endpunkte sind je IP begrenzt – auch
// Anfragen, die schon an der CSRF-Prüfung scheitern, zählen.
func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	body := map[string]string{"name": "admin", "password": testPassword}
	for i := range 10 {
		res := e.req("POST", "/api/v1/auth/login", body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("Anfrage %d: Status %d, erwartet 403", i+1, res.StatusCode)
		}
	}
	res := e.fail("POST", "/api/v1/auth/login", body, http.StatusTooManyRequests, codeRateLimited)
	if res.Header.Get("Retry-After") == "" {
		t.Fatal("Retry-After fehlt")
	}
	// Auch die Einrichtung teilt sich das Limit.
	e.fail("POST", "/api/v1/setup", map[string]string{"code": "X", "name": "a", "password": testPassword},
		http.StatusTooManyRequests, codeRateLimited)
}
