package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(New(Deps{Log: log}).Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestHealth(t *testing.T) {
	ts := newTestServer(t)
	res, err := http.Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("Status = %d, erwartet 200", res.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "ok" {
		t.Errorf("status = %v, erwartet ok", body["status"])
	}
}

func TestVersion(t *testing.T) {
	ts := newTestServer(t)
	res, err := http.Get(ts.URL + "/api/v1/version")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body map[string]string
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["version"] == "" || body["goVersion"] == "" {
		t.Errorf("Versionsangaben fehlen: %v", body)
	}
}

func TestUnknownRouteReturnsJSONError(t *testing.T) {
	ts := newTestServer(t)
	res, err := http.Get(ts.URL + "/api/v1/gibt-es-nicht")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	assertJSONError(t, res, http.StatusNotFound, "not_found")
}

func TestWrongMethodReturnsJSONError(t *testing.T) {
	ts := newTestServer(t)
	res, err := http.Post(ts.URL+"/api/v1/health", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	assertJSONError(t, res, http.StatusMethodNotAllowed, "method_not_allowed")
	if allow := res.Header.Get("Allow"); !strings.Contains(allow, "GET") {
		t.Errorf("Allow-Header = %q, erwartet GET", allow)
	}
}

func TestSecurityHeaders(t *testing.T) {
	ts := newTestServer(t)
	res, err := http.Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	for _, h := range []string{"X-Content-Type-Options", "X-Frame-Options", "Content-Security-Policy", "Referrer-Policy",
		"Cross-Origin-Opener-Policy", "Cross-Origin-Resource-Policy", "Permissions-Policy"} {
		if res.Header.Get(h) == "" {
			t.Errorf("Header %s fehlt", h)
		}
	}
	if got := res.Header.Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
		t.Errorf("Cross-Origin-Resource-Policy = %q", got)
	}
	// Jede Sperre muss mit leerer Freigabeliste gesetzt sein.
	pp := map[string]bool{}
	for _, d := range strings.Split(res.Header.Get("Permissions-Policy"), ",") {
		pp[strings.TrimSpace(d)] = true
	}
	for _, f := range []string{"camera", "microphone", "geolocation", "payment", "usb", "serial",
		"bluetooth", "hid", "midi", "magnetometer", "gyroscope", "accelerometer"} {
		if !pp[f+"=()"] {
			t.Errorf("Permissions-Policy ohne %s=(): %q", f, res.Header.Get("Permissions-Policy"))
		}
	}
	csp := res.Header.Get("Content-Security-Policy")
	for _, want := range []string{"object-src 'none'", "frame-ancestors 'none'", "script-src 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP ohne %s: %q", want, csp)
		}
	}
}

func TestPanicIsRecovered(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(Deps{Log: log})
	s.mux.HandleFunc("GET /api/v1/test-panic", func(http.ResponseWriter, *http.Request) { panic("absichtlich") })

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/test-panic", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("Status = %d, erwartet 500", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"internal"`) {
		t.Errorf("Körper = %s, erwartet Fehlercode internal", rec.Body.String())
	}
}

// Hat der Handler schon gesendet, darf kein JSON-Fehler angehängt werden –
// die Verbindung wird abgebrochen und der Client sieht einen Fehler.
func TestPanicAfterWriteAbortsResponse(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(Deps{Log: log})
	s.mux.HandleFunc("GET /api/v1/test-panic-late", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("teil-1;"))
		_ = http.NewResponseController(w).Flush()
		panic("absichtlich nach dem Senden")
	})
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	res, err := ts.Client().Get(ts.URL + "/api/v1/test-panic-late")
	if err != nil {
		return // Verbindung abgebrochen, bevor etwas ankam: ebenfalls korrekt
	}
	defer res.Body.Close()
	body, readErr := io.ReadAll(res.Body)
	if readErr == nil {
		t.Errorf("Antwort wurde vollständig gelesen (%q), erwartet abgebrochene Übertragung", body)
	}
	if strings.Contains(string(body), "internal") {
		t.Errorf("JSON-Fehler wurde an eine begonnene Antwort angehängt: %q", body)
	}
}

// Eine 1xx-Zwischenantwort (103 Early Hints) beginnt die eigentliche Antwort
// noch nicht: Nach einer Panic muss weiterhin ein sauberer 500-JSON-Fehler
// kommen, kein Verbindungsabbruch.
func TestPanicAfterEarlyHintsStillReturnsJSON(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := New(Deps{Log: log})
	s.mux.HandleFunc("GET /api/v1/test-panic-hints", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Link", "</app.css>; rel=preload; as=style")
		w.WriteHeader(http.StatusEarlyHints)
		panic("absichtlich nach 103")
	})
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	res, err := ts.Client().Get(ts.URL + "/api/v1/test-panic-hints")
	if err != nil {
		t.Fatalf("Anfrage fehlgeschlagen (Verbindung abgebrochen?): %v", err)
	}
	defer res.Body.Close()
	assertJSONError(t, res, http.StatusInternalServerError, "internal")
}

func assertJSONError(t *testing.T, res *http.Response, wantStatus int, wantCode string) {
	t.Helper()
	if res.StatusCode != wantStatus {
		t.Fatalf("Status = %d, erwartet %d", res.StatusCode, wantStatus)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, erwartet JSON", ct)
	}
	var body ErrorBody
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("kein gültiges JSON: %v", err)
	}
	if body.Error.Code != wantCode {
		t.Errorf("code = %q, erwartet %q", body.Error.Code, wantCode)
	}
	if body.Error.Message == "" {
		t.Error("message ist leer")
	}
}
