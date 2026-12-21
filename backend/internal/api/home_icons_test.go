package api

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
)

func TestHomeIcons(t *testing.T) {
	e := newEnv(t)
	e.fail("GET", "/api/v1/home/icons", nil, http.StatusUnauthorized, "unauthorized")
	e.setup()

	var got struct {
		Icons map[string]string `json:"icons"`
	}
	e.call("GET", "/api/v1/home/icons", nil, http.StatusOK, &got)
	if got.Icons == nil || len(got.Icons) != 0 {
		t.Fatalf("Standard = %#v, erwartet leere Zuordnung", got.Icons)
	}

	png := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000IHDR"))
	webp := "data:image/webp;base64," + base64.StdEncoding.EncodeToString([]byte("RIFF\x10\x00\x00\x00WEBPVP8 "))
	e.call("PUT", "/api/v1/home/icons", map[string]string{"key": "app:jellyfin", "image": png}, http.StatusOK, &got)
	e.call("PUT", "/api/v1/home/icons", map[string]string{"key": "link:a-1", "image": webp}, http.StatusOK, &got)
	e.call("GET", "/api/v1/home/icons", nil, http.StatusOK, &got)
	if len(got.Icons) != 2 || got.Icons["app:jellyfin"] != png || got.Icons["link:a-1"] != webp {
		t.Fatalf("gespeichert = %v", got.Icons)
	}

	svg := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte("<svg onload=alert(1)/>"))
	fake := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("<svg/>"))
	huge := "data:image/png;base64," + base64.StdEncoding.EncodeToString(append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 41<<10)...))
	bad := []map[string]string{
		{"key": "app:jellyfin", "image": svg},
		{"key": "app:jellyfin", "image": fake},
		{"key": "app:jellyfin", "image": "https://example.org/x.png"},
		{"key": "app:jellyfin", "image": "data:image/png;base64,!!!"},
		{"key": "sys:/files", "image": png},
		{"key": "app:a b", "image": png},
		{"key": "link:" + strings.Repeat("x", 65), "image": png},
	}
	for _, b := range bad {
		e.fail("PUT", "/api/v1/home/icons", b, http.StatusBadRequest, codeBadRequest)
	}
	e.fail("PUT", "/api/v1/home/icons", map[string]string{"key": "app:x1", "image": huge}, http.StatusBadRequest, codeBadRequest)
	e.fail("PUT", "/api/v1/home/icons", map[string]string{"key": "app:x1", "image": png}, http.StatusForbidden, codeCSRF, noCSRF)

	// Leeres Bild entfernt den Eintrag.
	e.call("PUT", "/api/v1/home/icons", map[string]string{"key": "app:jellyfin", "image": ""}, http.StatusOK, nil)
	got.Icons = nil
	e.call("GET", "/api/v1/home/icons", nil, http.StatusOK, &got)
	if len(got.Icons) != 1 || got.Icons["link:a-1"] != webp {
		t.Fatalf("nach Entfernen = %v", got.Icons)
	}
}
