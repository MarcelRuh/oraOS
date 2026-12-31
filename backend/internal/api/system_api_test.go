package api

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestUpdateCheckRateLimitAPI(t *testing.T) {
	e := newEnv(t)
	e.setup()
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "90")
		http.Error(w, "untrusted upstream response", http.StatusTooManyRequests)
	}))
	defer github.Close()
	e.srv.Updater.API = github.URL
	const endpoint = "/api/v1/system/update"
	var started struct{ State string }
	e.call("POST", endpoint, map[string]string{"action": "check"}, http.StatusAccepted, &started)
	if started.State != "checking" {
		t.Fatalf("Suchstart: %+v", started)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var got struct {
			State, FailurePhase, CheckError, Message string
			RetryAt                                  time.Time
			RepairAvailable                          bool
		}
		e.call("GET", endpoint, nil, http.StatusOK, &got)
		if got.State == "checking" && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if got.State != "failed" || got.FailurePhase != "check" || got.CheckError != "rate_limit" ||
			!got.RetryAt.After(time.Now()) || got.RepairAvailable || got.Message == "" || strings.Contains(got.Message, "untrusted") {
			t.Fatalf("Suchdiagnose: %+v", got)
		}
		break
	}
}

func TestSystemPackagesDev(t *testing.T) {
	e := newEnv(t)
	e.setup()
	const path = "/api/v1/system/packages"
	var status struct {
		State    string
		Packages []any
	}
	e.call("GET", path, nil, http.StatusOK, &status)
	if status.State != "disabled" || status.Packages == nil {
		t.Fatalf("Status: %+v", status)
	}
	for _, action := range []string{"install", "check"} {
		e.fail("POST", path, map[string]string{"action": action}, http.StatusForbidden, "dev_mode")
	}
}

func TestSystemAPI(t *testing.T) {
	e := newEnv(t)
	e.fail("GET", "/api/v1/system/info", nil, http.StatusUnauthorized, "unauthorized")
	e.setup()

	var info struct {
		Hostname string   `json:"hostname"`
		Version  string   `json:"version"`
		DevMode  bool     `json:"devMode"`
		URLs     []string `json:"urls"`
	}
	e.call("GET", "/api/v1/system/info", nil, http.StatusOK, &info)
	if info.Version != "0.1.0-test" || !info.DevMode || info.Hostname == "" {
		t.Fatalf("info = %+v", info)
	}
	var stats map[string]any
	e.call("GET", "/api/v1/system/stats", nil, http.StatusOK, &stats)
	for _, k := range []string{"at", "cpuPercent", "memTotalBytes", "net", "temps", "load"} {
		if _, ok := stats[k]; !ok {
			t.Errorf("stats ohne %q: %v", k, stats)
		}
	}
	var tz struct {
		Timezones []string `json:"timezones"`
	}
	e.call("GET", "/api/v1/system/timezones", nil, http.StatusOK, &tz)
	if len(tz.Timezones) == 0 {
		t.Fatal("keine Zeitzonen")
	}
	e.call("PUT", "/api/v1/system/settings", map[string]any{"hostname": "keller-nas", "wizardDone": true}, http.StatusOK, &info)
	if info.Hostname != "keller-nas" {
		t.Fatalf("Name nicht geändert: %+v", info)
	}
	e.fail("PUT", "/api/v1/system/settings", map[string]any{"hostname": "Böse Name"}, http.StatusBadRequest, "invalid_hostname")
	e.fail("PUT", "/api/v1/system/settings", map[string]any{"hostname": "x"}, http.StatusForbidden, codeCSRF, noCSRF)
	e.fail("POST", "/api/v1/system/power", map[string]string{"action": "halt"}, http.StatusBadRequest, "invalid_action")

	// Updates gibt es im Entwicklungsmodus nicht.
	var us struct {
		Current string `json:"current"`
		State   string `json:"state"`
	}
	e.call("GET", "/api/v1/system/update", nil, http.StatusOK, &us)
	if us.State != "idle" || us.Current == "" {
		t.Fatalf("update = %+v", us)
	}
	e.fail("POST", "/api/v1/system/update", map[string]string{"action": "install"}, http.StatusForbidden, "dev_mode")

	// Sicherung herunterladen …
	e.fail("POST", "/api/v1/system/backup", map[string]string{"passphrase": "kurz"}, http.StatusBadRequest, "weak_passphrase")
	res := e.req("POST", "/api/v1/system/backup", map[string]string{"passphrase": "lange-geheime-phrase"})
	backup, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || len(backup) < 100 {
		t.Fatalf("Sicherung: %d %q", res.StatusCode, backup)
	}
	if cd := res.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, ".oraosbak") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	if res.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("Content-Type = %q", res.Header.Get("Content-Type"))
	}

	// … und wiederherstellen (multipart).
	restore := func(pass string, data []byte, opts ...opt) *http.Response {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		if pass != "" {
			_ = mw.WriteField("passphrase", pass)
		}
		if data != nil {
			fw, _ := mw.CreateFormFile("file", "sicherung.oraosbak")
			_, _ = fw.Write(data)
		}
		_ = mw.Close()
		opts = append([]opt{hdr("Content-Type", mw.FormDataContentType())}, opts...)
		return e.req("POST", "/api/v1/system/restore", buf.String(), opts...)
	}
	if r := restore("falsche-phrase-123", backup); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("falsches Passwort: %d", r.StatusCode)
	}
	if r := restore("lange-geheime-phrase", nil); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("ohne Datei: %d", r.StatusCode)
	}
	e.fail("POST", "/api/v1/system/restore", `{"passphrase":"x"}`, http.StatusUnsupportedMediaType, codeUnsupportedType,
		hdr("Content-Type", "application/json"))
	r := restore("lange-geheime-phrase", backup)
	raw, _ := io.ReadAll(r.Body)
	if r.StatusCode != http.StatusAccepted || !strings.Contains(string(raw), `"hostname":"keller-nas"`) {
		t.Fatalf("Wiederherstellen: %d %s", r.StatusCode, raw)
	}
	// Zu große Datei: abgewiesen, bevor sie gelesen wird.
	big := bytes.Repeat([]byte{1}, int(maxRestoreBody)+1)
	if r := restore("lange-geheime-phrase", big); r.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("zu groß: %d", r.StatusCode)
	}
}

func TestWebSocket(t *testing.T) {
	e := newEnv(t)
	u, _ := url.Parse(e.ts.URL)
	wsURL := "ws://" + u.Host + "/api/v1/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Ohne Anmeldung: abgelehnt.
	if _, res, err := websocket.Dial(ctx, wsURL, nil); err == nil || res == nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ohne Anmeldung: %v %v", err, res)
	}
	e.setup()
	cookies := e.c.Jar.Cookies(u)
	h := http.Header{}
	for _, c := range cookies {
		h.Add("Cookie", c.Name+"="+c.Value)
	}
	// Fremde Seite: abgelehnt.
	bad := h.Clone()
	bad.Set("Origin", "https://boese.example")
	if _, res, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: bad}); err == nil || res == nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("fremde Seite: %v %v", err, res)
	}
	bad = h.Clone()
	bad.Set("Sec-Fetch-Site", "cross-site")
	if _, res, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: bad}); err == nil || res == nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site: %v %v", err, res)
	}

	good := h.Clone()
	good.Set("Origin", e.ts.URL)
	c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: good})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	var m struct {
		Type string         `json:"type"`
		Data map[string]any `json:"data"`
	}
	if err := wsjson.Read(ctx, c, &m); err != nil || m.Type != "stats" {
		t.Fatalf("erste Nachricht: %v %+v", err, m)
	}
	// Warten, bis das Abo steht, dann ein Ereignis schicken.
	deadline := time.Now().Add(5 * time.Second)
	for e.hub.Count() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	e.hub.Publish("job", map[string]string{"id": "j1"})
	if err := wsjson.Read(ctx, c, &m); err != nil || m.Type != "job" || m.Data["id"] != "j1" {
		t.Fatalf("Ereignis: %v %+v", err, m)
	}
	e.call("POST", "/api/v1/auth/logout", nil, http.StatusNoContent, nil)
	e.hub.Publish("backups", map[string]string{"app": "music"})
	if err := wsjson.Read(ctx, c, &m); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("Verwaltungsmeldung nach Abmeldung oder falscher Abschluss: %v %+v", err, m)
	}
}

func TestWebFallback(t *testing.T) {
	srv := New(Deps{Web: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>oraOS</html>"))
	})})
	h := srv.Handler()
	do := func(method, p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, p, nil))
		return rec
	}
	if rec := do("GET", "/apps"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "oraOS") {
		t.Fatalf("SPA: %d %q", rec.Code, rec.Body.String())
	}
	if rec := do("GET", "/api/v1/gibtsnicht"); rec.Code != 404 || !strings.Contains(rec.Body.String(), `"not_found"`) {
		t.Fatalf("API-404: %d %q", rec.Code, rec.Body.String())
	}
	if rec := do("GET", "/api/v1/health"); rec.Code != 200 {
		t.Fatalf("health: %d", rec.Code)
	}
}

func TestHomeOrder(t *testing.T) {
	e := newEnv(t)
	e.fail("GET", "/api/v1/home/order", nil, http.StatusUnauthorized, "unauthorized")
	e.setup()

	var got struct {
		Order []string `json:"order"`
	}
	e.call("GET", "/api/v1/home/order", nil, http.StatusOK, &got)
	if got.Order == nil || len(got.Order) != 0 {
		t.Fatalf("Standard = %#v, erwartet leere Liste", got.Order)
	}
	want := []string{"app:jellyfin", "sys:/files", "sys:/storage"}
	e.call("PUT", "/api/v1/home/order", map[string]any{"order": want}, http.StatusOK, nil)
	e.call("GET", "/api/v1/home/order", nil, http.StatusOK, &got)
	if strings.Join(got.Order, ",") != strings.Join(want, ",") {
		t.Fatalf("gespeichert = %v, erwartet %v", got.Order, want)
	}

	e.fail("PUT", "/api/v1/home/order", map[string]any{"order": []string{"a", "a"}}, http.StatusBadRequest, codeBadRequest)
	e.fail("PUT", "/api/v1/home/order", map[string]any{"order": []string{""}}, http.StatusBadRequest, codeBadRequest)
	e.fail("PUT", "/api/v1/home/order", map[string]any{"order": []string{strings.Repeat("x", 201)}}, http.StatusBadRequest, codeBadRequest)
	big := make([]string, 501)
	for i := range big {
		big[i] = "app:" + strings.Repeat("y", 1) + string(rune('a'+i%26)) + strings.Repeat("z", i/26)
	}
	e.fail("PUT", "/api/v1/home/order", map[string]any{"order": big}, http.StatusBadRequest, codeBadRequest)
	e.fail("PUT", "/api/v1/home/order", map[string]any{"order": want}, http.StatusForbidden, codeCSRF, noCSRF)

	// Zurücksetzen.
	e.call("PUT", "/api/v1/home/order", map[string]any{"order": []string{}}, http.StatusOK, nil)
	e.call("GET", "/api/v1/home/order", nil, http.StatusOK, &got)
	if len(got.Order) != 0 {
		t.Fatalf("nach Zurücksetzen = %v", got.Order)
	}
}

func TestHomeLinks(t *testing.T) {
	e := newEnv(t)
	e.fail("GET", "/api/v1/home/links", nil, http.StatusUnauthorized, "unauthorized")
	e.setup()

	var got struct {
		Links []map[string]string `json:"links"`
	}
	e.call("GET", "/api/v1/home/links", nil, http.StatusOK, &got)
	if got.Links == nil || len(got.Links) != 0 {
		t.Fatalf("Standard = %#v, erwartet leere Liste", got.Links)
	}
	want := []map[string]string{
		{"id": "a1", "name": " Router ", "url": "http://192.168.1.1"},
		{"id": "b-2", "name": "Wiki", "url": "https://example.org/wiki?x=1"},
	}
	e.call("PUT", "/api/v1/home/links", map[string]any{"links": want}, http.StatusOK, nil)
	e.call("GET", "/api/v1/home/links", nil, http.StatusOK, &got)
	if len(got.Links) != 2 || got.Links[0]["name"] != "Router" || got.Links[1]["url"] != "https://example.org/wiki?x=1" {
		t.Fatalf("gespeichert = %v", got.Links)
	}

	bad := []map[string]string{
		{"id": "a", "name": "X", "url": "javascript:alert(1)"},
		{"id": "a", "name": "X", "url": "file:///etc/passwd"},
		{"id": "a", "name": "X", "url": "example.org"},
		{"id": "a", "name": "X", "url": "https://user:pw@example.org"},
		{"id": "a", "name": "", "url": "https://example.org"},
		{"id": "a b", "name": "X", "url": "https://example.org"},
		{"id": "a", "name": strings.Repeat("n", 61), "url": "https://example.org"},
	}
	for _, b := range bad {
		e.fail("PUT", "/api/v1/home/links", map[string]any{"links": []map[string]string{b}}, http.StatusBadRequest, codeBadRequest)
	}
	dup := []map[string]string{want[0], want[0]}
	e.fail("PUT", "/api/v1/home/links", map[string]any{"links": dup}, http.StatusBadRequest, codeBadRequest)
	e.fail("PUT", "/api/v1/home/links", map[string]any{"links": want}, http.StatusForbidden, codeCSRF, noCSRF)

	e.call("PUT", "/api/v1/home/links", map[string]any{"links": []any{}}, http.StatusOK, nil)
	e.call("GET", "/api/v1/home/links", nil, http.StatusOK, &got)
	if len(got.Links) != 0 {
		t.Fatalf("nach Leeren = %v", got.Links)
	}
}

func TestHomeDock(t *testing.T) {
	e := newEnv(t)
	e.fail("GET", "/api/v1/home/dock", nil, http.StatusUnauthorized, "unauthorized")
	e.setup()

	var got struct {
		Custom bool     `json:"custom"`
		Keys   []string `json:"keys"`
	}
	e.call("GET", "/api/v1/home/dock", nil, http.StatusOK, &got)
	if got.Custom || got.Keys == nil || len(got.Keys) != 0 {
		t.Fatalf("Standard = %#v", got)
	}
	// Leere Liste ist etwas anderes als der Standard.
	e.call("PUT", "/api/v1/home/dock", map[string]any{"keys": []string{}}, http.StatusOK, nil)
	e.call("GET", "/api/v1/home/dock", nil, http.StatusOK, &got)
	if !got.Custom || len(got.Keys) != 0 {
		t.Fatalf("leeres Dock = %#v", got)
	}
	want := []string{"sys:/files", "app:jellyfin"}
	e.call("PUT", "/api/v1/home/dock", map[string]any{"keys": want}, http.StatusOK, nil)
	e.call("GET", "/api/v1/home/dock", nil, http.StatusOK, &got)
	if !got.Custom || strings.Join(got.Keys, ",") != strings.Join(want, ",") {
		t.Fatalf("gespeichert = %#v", got)
	}
	e.fail("PUT", "/api/v1/home/dock", map[string]any{"keys": []string{"a", "a"}}, http.StatusBadRequest, codeBadRequest)
	big := make([]string, 61)
	for i := range big {
		big[i] = "app:" + string(rune(0x41+i%26)) + strings.Repeat("z", i/26)
	}
	e.fail("PUT", "/api/v1/home/dock", map[string]any{"keys": big}, http.StatusBadRequest, codeBadRequest)
	e.fail("PUT", "/api/v1/home/dock", map[string]any{"keys": want}, http.StatusForbidden, codeCSRF, noCSRF)
	e.fail("DELETE", "/api/v1/home/dock", nil, http.StatusForbidden, codeCSRF, noCSRF)

	e.call("DELETE", "/api/v1/home/dock", nil, http.StatusOK, nil)
	e.call("GET", "/api/v1/home/dock", nil, http.StatusOK, &got)
	if got.Custom || len(got.Keys) != 0 {
		t.Fatalf("nach Zurücksetzen = %#v", got)
	}
}

func TestHomeFolders(t *testing.T) {
	e := newEnv(t)
	e.fail("GET", "/api/v1/home/folders", nil, http.StatusUnauthorized, "unauthorized")
	e.setup()

	type folder struct {
		ID    string   `json:"id"`
		Name  string   `json:"name"`
		Items []string `json:"items"`
	}
	var got struct {
		Folders []folder `json:"folders"`
	}
	e.call("GET", "/api/v1/home/folders", nil, http.StatusOK, &got)
	if got.Folders == nil || len(got.Folders) != 0 {
		t.Fatalf("Standard = %#v", got.Folders)
	}
	want := []folder{{ID: "f1", Name: "  Medien ", Items: []string{"app:jellyfin", "link:x"}}, {ID: "f2", Name: "Leer", Items: nil}}
	e.call("PUT", "/api/v1/home/folders", map[string]any{"folders": want}, http.StatusOK, nil)
	e.call("GET", "/api/v1/home/folders", nil, http.StatusOK, &got)
	if len(got.Folders) != 2 || got.Folders[0].Name != "Medien" || len(got.Folders[0].Items) != 2 || got.Folders[1].Items == nil {
		t.Fatalf("gespeichert = %#v", got.Folders)
	}
	bad := [][]folder{
		{{ID: "f1", Name: "A", Items: []string{"app:a"}}, {ID: "f2", Name: "B", Items: []string{"app:a"}}}, // doppelt
		{{ID: "f1", Name: "A"}, {ID: "f1", Name: "B"}},                                                     // ID doppelt
		{{ID: "f/1", Name: "A"}},                                   // ID ungültig
		{{ID: "f1", Name: ""}},                                     // Name fehlt
		{{ID: "f1", Name: strings.Repeat("n", 41)}},                // Name zu lang
		{{ID: "f1", Name: "A", Items: []string{"folder:f2"}}},      // verschachtelt
		{{ID: "f1", Name: "A", Items: []string{"app:a", "app:a"}}}, // doppelt im Ordner
	}
	for _, b := range bad {
		e.fail("PUT", "/api/v1/home/folders", map[string]any{"folders": b}, http.StatusBadRequest, codeBadRequest)
	}
	e.fail("PUT", "/api/v1/home/folders", map[string]any{"folders": want}, http.StatusForbidden, codeCSRF, noCSRF)
}
