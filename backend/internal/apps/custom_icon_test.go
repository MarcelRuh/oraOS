package apps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIconURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"services:\n  a:\n    image: x\nx-casaos:\n  icon: https://cdn.example.org/a.png\n", "https://cdn.example.org/a.png"},
		{"x-oraos:\n  icon: https://o.example.org/o.svg\nx-casaos:\n  icon: https://c.example.org/c.png\nservices: {}\n", "https://o.example.org/o.svg"},
		{"services:\n  b:\n    image: x\n    x-casaos:\n      icon: https://b.example.org/b.png\n  a:\n    image: y\n", "https://b.example.org/b.png"},
		{"x-casaos:\n  icon: http://unsicher.example.org/a.png\n", ""},
		{"x-casaos:\n  icon: https://nutzer:pw@example.org/a.png\n", ""},
		{"x-casaos:\n  icon: file:///etc/passwd\n", ""},
		{"services: {}\n", ""},
		{"::: kaputt", ""},
	}
	for _, c := range cases {
		if got := IconURL([]byte(c.in)); got != c.want {
			t.Errorf("IconURL(%q) = %q, erwartet %q", c.in, got, c.want)
		}
	}
}

func TestIconExt(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	cases := map[string]string{
		string(png):                                        "png",
		"\xff\xd8\xff\xe0\x00\x10JFIF":                     "jpg",
		"GIF89a\x01\x00":                                   "gif",
		"RIFF\x00\x00\x00\x00WEBPVP8 ":                     "webp",
		"<svg xmlns=\"http://www.w3.org/2000/svg\"/>":      "svg",
		"<?xml version=\"1.0\"?>\n<svg xmlns=\"x\"></svg>": "svg",
		"<html><body>kein Bild</body></html>":              "",
		"<?xml version=\"1.0\"?><rss></rss>":               "",
		"\x00\x01binär":                                    "",
	}
	for in, want := range cases {
		if got := iconExt([]byte(in)); got != want {
			t.Errorf("iconExt(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

func TestPublicOnly(t *testing.T) {
	for _, a := range []string{"127.0.0.1:443", "10.1.2.3:443", "192.168.178.1:443", "172.16.0.1:443", "169.254.169.254:80", "[::1]:443", "[fd00::1]:443", "100.64.1.1:443", "0.0.0.0:443",
		"0.1.2.3:443", "198.18.0.1:443", "192.0.2.1:443", "240.0.0.1:443", "[::ffff:10.0.0.1]:443",
		"[64:ff9b::a00:1]:443", "[2001:db8::1]:443", "[2002:7f00:1::1]:443"} {
		if publicOnly("tcp", a, nil) == nil {
			t.Errorf("%s wurde erlaubt", a)
		}
	}
	for _, a := range []string{"1.1.1.1:443", "[2606:4700::1111]:443"} {
		if err := publicOnly("tcp", a, nil); err != nil {
			t.Errorf("%s abgelehnt: %v", a, err)
		}
	}
}

func TestCustomAppIcon(t *testing.T) {
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><rect width="1" height="1"/></svg>`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/icon.svg":
			w.Header().Set("Content-Type", "text/plain") // zählt nicht – der Inhalt entscheidet
			_, _ = w.Write([]byte(svg))
		case "/seite":
			_, _ = w.Write([]byte("<html>keine Grafik</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	e := newEnv(t)
	e.s.IconClient = srv.Client()
	ctx := context.Background()
	compose := func(path string) string {
		return "services:\n  web:\n    image: nginx:alpine\nx-casaos:\n  icon: " + srv.URL + path + "\n"
	}

	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "bild", Compose: compose("/icon.svg"), Pool: "tank"}))
	if a := e.app(t, "bild"); !a.HasIcon {
		t.Fatalf("App ohne Bild: %+v", a)
	}
	data, ct, err := e.s.AppIcon(ctx, "bild")
	if err != nil || ct != "image/svg+xml" || string(data) != svg {
		t.Fatalf("AppIcon = %q, %q, %v", data, ct, err)
	}

	// Keine Grafik oder Fehler beim Laden: Die App läuft trotzdem, nur ohne Bild.
	for name, path := range map[string]string{"html": "/seite", "fehlt": "/nichts.png"} {
		e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: name, Compose: compose(path), Pool: "tank"}))
		a := e.app(t, name)
		if a.HasIcon || a.State != StateRunning {
			t.Errorf("%s: %+v", name, a)
		}
		if _, _, err := e.s.AppIcon(ctx, name); err == nil || !strings.Contains(err.Error(), "kein eigenes Bild") {
			t.Errorf("%s: AppIcon err = %v", name, err)
		}
	}
	if _, _, err := e.s.AppIcon(ctx, "gibtsnicht"); err == nil {
		t.Error("AppIcon für unbekannte App ohne Fehler")
	}

	// Ohne IconClient erreicht der Standard-Client den lokalen Testserver nicht.
	e.s.IconClient = nil
	if err := e.s.storeIcon(ctx, "bild", srv.URL+"/icon.svg"); err == nil || !strings.Contains(err.Error(), "nicht öffentlich") {
		t.Errorf("lokale Adresse geladen: %v", err)
	}
}
