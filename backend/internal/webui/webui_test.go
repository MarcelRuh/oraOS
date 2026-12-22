package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	files := fstest.MapFS{
		"index.html":         {Data: []byte("<html>app</html>")},
		"assets/app-1a2b.js": {Data: []byte("console.log(1)")},
		"favicon.png":        {Data: []byte("\x89PNG\r\n\x1a\n")},
		"app.webmanifest":    {Data: []byte("{}")},
		"sw.js":              {Data: []byte("// worker")},
		".gitkeep":           {Data: nil},
	}
	h := Handler(files)
	get := func(method, p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, p, nil))
		return rec
	}
	for _, p := range []string{"/", "/index.html", "/apps", "/storage/pools/tank"} {
		rec := get("GET", p)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "app") || rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %d %q %q", p, rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
		}
	}
	if rec := get("GET", "/assets/app-1a2b.js"); rec.Code != 200 || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("asset: %d %v", rec.Code, rec.Header())
	}
	for _, tc := range []struct{ path, mime string }{
		{"/app.webmanifest", "application/manifest+json"},
		{"/sw.js", "javascript"},
	} {
		rec := get("GET", tc.path)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), tc.mime) || rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %d %v", tc.path, rec.Code, rec.Header())
		}
	}
	if rec := get("GET", "/favicon.png"); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("favicon: %d %v", rec.Code, rec.Header())
	}
	for _, p := range []string{"/assets/alt-9999.js", "/.gitkeep", "/../../etc/passwd.txt"} {
		if rec := get("GET", p); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	if rec := get("POST", "/"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", rec.Code)
	}
	// Ohne Build: Hinweisseite.
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "make web") {
		t.Errorf("Platzhalter: %d %q", rec.Code, rec.Body.String())
	}
	if _, err := FS().Open(".gitkeep"); err != nil {
		t.Errorf("eingebettet: %v", err)
	}
}
