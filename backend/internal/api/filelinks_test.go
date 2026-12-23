package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/files"
)

const sharePassword = "ein langes Passwort"

type linkCreated struct {
	Link  files.Link `json:"link"`
	Token string     `json:"token"`
}

func shareEnv(t *testing.T) (*env, string) {
	t.Helper()
	e := newEnv(t)
	root := t.TempDir()
	e.srv.Files = &files.Service{SystemRoot: root, Store: e.st}
	if err := os.WriteFile(filepath.Join(root, "Bericht ü.html"), []byte("<script>alert(1)</script>"), 0o600); err != nil {
		t.Fatal(err)
	}
	return e, root
}

func (e *env) link(password string) linkCreated {
	e.t.Helper()
	var out linkCreated
	e.call("POST", "/api/v1/files/links", map[string]any{
		"path": "/DATA/Bericht ü.html", "password": password, "expiresAt": time.Now().Add(time.Hour),
	}, 201, &out)
	return out
}

// guest schickt eine Anfrage ohne Cookies, wie jemand ohne Konto.
func (e *env) guest(path, contentType, body string) (*http.Response, string) {
	e.t.Helper()
	res, err := http.Post(e.ts.URL+path, contentType, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return res, string(b)
}

func (e *env) shareInfo(token, password string) (*http.Response, string) {
	e.t.Helper()
	b, _ := json.Marshal(map[string]string{"token": token, "password": password})
	return e.guest("/api/v1/public/share", "application/json", string(b))
}

func (e *env) shareDownload(token, password string) (*http.Response, string) {
	e.t.Helper()
	return e.guest("/api/v1/public/share/download", "application/x-www-form-urlencoded", url.Values{"token": {token}, "password": {password}}.Encode())
}

func TestShareLink(t *testing.T) {
	e, _ := shareEnv(t)
	const links = "/api/v1/files/links"
	e.call("GET", links, nil, 401, nil)
	e.call("POST", links, map[string]any{}, 401, nil)
	e.setup()
	e.call("POST", links, map[string]any{}, 403, nil, noCSRF)
	e.fail("POST", links, map[string]any{"path": "/DATA/Bericht ü.html", "expiresAt": time.Now().Add(-time.Hour)}, 400, "link_expiry")
	l := e.link(sharePassword)

	var list struct{ Items []map[string]any }
	e.call("GET", links, nil, 200, &list)
	if b, _ := json.Marshal(list); len(list.Items) != 1 || bytes.Contains(b, []byte(l.Token)) {
		t.Fatalf("Liste: %s", b)
	}
	for _, tc := range []struct {
		name, token, password string
		status                int
		want                  string
	}{
		{"unbekannt", "x", "", 404, "link_not_found"},
		{"ohne Passwort", l.Token, "", 403, "link_password_required"},
		{"falsches Passwort", l.Token, "falsch", 403, "link_password_wrong"},
		{"richtig", l.Token, sharePassword, 200, "Bericht ü.html"},
	} {
		if res, body := e.shareInfo(tc.token, tc.password); res.StatusCode != tc.status || !strings.Contains(body, tc.want) {
			t.Errorf("%s: %d %s", tc.name, res.StatusCode, body)
		}
		if tc.status == 200 {
			continue
		}
		if res, body := e.shareDownload(tc.token, tc.password); res.StatusCode != tc.status || !strings.Contains(body, tc.want) {
			t.Errorf("Download %s: %d %s", tc.name, res.StatusCode, body)
		}
	}

	res, body := e.shareDownload(l.Token, sharePassword)
	h := res.Header
	if res.StatusCode != 200 || body != "<script>alert(1)</script>" || res.ContentLength != int64(len(body)) {
		t.Fatalf("Download: %d %q", res.StatusCode, body)
	}
	if h.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "no-store" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("Kopfzeilen: %v", h)
	}
	if res, _ := e.guest("/api/v1/public/share/download?token="+l.Token+"&password="+url.QueryEscape(sharePassword), "application/x-www-form-urlencoded", ""); res.StatusCode != 404 {
		t.Errorf("Kennung aus der Adresse angenommen: %d", res.StatusCode)
	}

	e.call("DELETE", links+"/"+l.Link.ID, nil, 403, nil, noCSRF)
	e.call("DELETE", links+"/"+l.Link.ID, nil, 204, nil)
	if res, body := e.shareDownload(l.Token, sharePassword); res.StatusCode != 404 {
		t.Errorf("nach dem Widerruf: %d %s", res.StatusCode, body)
	}
}

func TestSharePage(t *testing.T) {
	e, _ := shareEnv(t)
	res, err := http.Get(e.ts.URL + "/share")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	policy := res.Header.Get("Content-Security-Policy")
	if res.StatusCode != 200 || !bytes.Contains(b, []byte("<script>"+shareScript+"</script>")) || bytes.Contains(b, []byte("{{")) {
		t.Errorf("Seite: %d", res.StatusCode)
	}
	if !strings.Contains(policy, inlineHash(shareScript)) || strings.Contains(policy, "unsafe") || !strings.Contains(policy, "default-src 'none'") {
		t.Errorf("CSP: %s", policy)
	}
}

func TestShareRateLimit(t *testing.T) {
	now := time.Now()
	clock := func() time.Time { return now }
	t.Run("je Link", func(t *testing.T) {
		e, _ := shareEnv(t)
		e.setup()
		l := e.link(sharePassword)
		e.srv.sharing = newSharing(clock)
		e.srv.sharing.requests = newLimiter(1000, time.Minute, clock)
		for i := range 21 {
			want := 403
			if i == 20 {
				want = 429
			}
			if res, body := e.shareInfo(l.Token, "falsch"); res.StatusCode != want {
				t.Fatalf("Versuch %d: %d %s", i, res.StatusCode, body)
			}
		}
	})
	t.Run("je IP", func(t *testing.T) {
		e, _ := shareEnv(t)
		e.srv.sharing = newSharing(clock)
		for i := range 31 {
			want := 404
			if i == 30 {
				want = 429
			}
			if res, _ := e.shareInfo("x", ""); res.StatusCode != want {
				t.Fatalf("Versuch %d: %d", i, res.StatusCode)
			}
		}
	})
	t.Run("gleichzeitig", func(t *testing.T) {
		s := newSharing(clock)
		for i := range maxShared {
			if ip := string(rune('a' + i/maxSharedIP)); !s.begin(ip) {
				t.Fatalf("Platz %d fehlt", i)
			}
			if i == maxSharedIP-1 && s.begin("a") {
				t.Fatal("eine Adresse belegt zu viele Plätze")
			}
		}
		if s.begin("neu") {
			t.Fatal("mehr Downloads als erlaubt")
		}
		s.end("a")
		if !s.begin("neu") {
			t.Fatal("Platz wurde nicht frei")
		}
	})
}

type hookWriter struct {
	*httptest.ResponseRecorder
	hook func()
}

func (w hookWriter) Write(b []byte) (int, error) {
	w.hook()
	return w.ResponseRecorder.Write(b)
}

func TestShareRevokedWhileDownloading(t *testing.T) {
	e, root := shareEnv(t)
	e.setup()
	if err := os.WriteFile(filepath.Join(root, "Bericht ü.html"), make([]byte, 3*sharedChunk), 0o600); err != nil {
		t.Fatal(err)
	}
	l := e.link("")
	f, err := e.srv.Files.OpenLink(t.Context(), l.Token, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	e.srv.sharing.recheck = 0
	w := hookWriter{httptest.NewRecorder(), sync.OnceFunc(func() {
		e.call("DELETE", "/api/v1/files/links/"+l.Link.ID, nil, 204, nil)
	})}
	if err := e.srv.sendShared(t.Context(), w, f); !errors.Is(err, errRevoked) {
		t.Fatalf("Download lief weiter: %v", err)
	}
	if n := w.Body.Len(); n == 0 || n > sharedChunk {
		t.Errorf("%d Bytes nach dem Widerruf", n)
	}
}

func TestFilePreviewAPI(t *testing.T) {
	e, root := shareEnv(t)
	for name, text := range map[string]string{"a.txt": "Hallo", "bild.png": "png", "bild.svg": "<svg/>"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"preview", "media", "versions", "versions/download"} {
		e.call("GET", "/api/v1/files/"+p+"?path=/DATA/a.txt&version=x", nil, 401, nil)
	}
	e.setup()
	var p files.Preview
	e.call("GET", "/api/v1/files/preview?path=/DATA/a.txt", nil, 200, &p)
	if p.Kind != "text" || p.Text != "Hallo" {
		t.Errorf("Vorschau: %+v", p)
	}
	res := e.req("GET", "/api/v1/files/media?path=/DATA/bild.png", nil)
	defer res.Body.Close()
	if h := res.Header; res.StatusCode != 200 || h.Get("Content-Type") != "image/png" || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Cache-Control") != "no-store" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("Bild: %d %v", res.StatusCode, h)
	}
	for _, name := range []string{"bild.svg", "Bericht%20%C3%BC.html"} {
		e.fail("GET", "/api/v1/files/media?path=/DATA/"+name, nil, 400, "no_preview")
	}
	var v files.VersionList
	e.call("GET", "/api/v1/files/versions?path=/DATA/a.txt", nil, 200, &v)
	if v.Items == nil || len(v.Items) != 0 || v.Reason == "" {
		t.Errorf("Verlauf: %+v", v)
	}
	e.call("GET", "/api/v1/files/versions/download?path=/DATA/a.txt&version=x", nil, 404, nil)
	e.call("POST", "/api/v1/files/versions/restore", map[string]string{"path": "/DATA/a.txt", "version": "x"}, 403, nil, noCSRF)
	e.call("POST", "/api/v1/files/versions/restore", map[string]string{"path": "/DATA/a.txt", "version": "x"}, 404, nil)
}
