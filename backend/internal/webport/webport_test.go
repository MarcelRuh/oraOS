package webport

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/tlsutil"
)

var admin = plans.Actor{UserID: 1, UserName: "admin", Admin: true}

// freePort sucht einen freien Port auf 127.0.0.1.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func newManager(t *testing.T, st *store.Store) (*Manager, Ports) {
	t.Helper()
	cert, err := tlsutil.Ensure(t.TempDir(), []string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1")}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "oraOS")
		}),
		TLSConfig: tlsutil.Config(cert),
	}
	redirect := &http.Server{}
	def := Ports{HTTPS: freePort(t), HTTP: freePort(t)}
	m := &Manager{
		Host: "127.0.0.1", TLS: true, Defaults: def, Store: st,
		Server: srv, Redirect: redirect, Grace: 50 * time.Millisecond,
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		_ = redirect.Shutdown(ctx)
	})
	return m, def
}

var client = &http.Client{
	Timeout:   2 * time.Second,
	Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func get(url string) (*http.Response, error) {
	resp, err := client.Get(url)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	return resp, err
}

func httpsURL(port int) string { return "https://127.0.0.1:" + strconv.Itoa(port) + "/x?y=1" }

func code(err error) string {
	var e *svc.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestStartApplyAndRetire(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m, def := newManager(t, st)
	var changes []Ports
	m.OnChange = func(p Ports) { changes = append(changes, p) }
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if resp, err := get(httpsURL(def.HTTPS)); err != nil || resp.StatusCode != 200 {
		t.Fatalf("Start: %v %v", resp, err)
	}
	resp, err := get("http://127.0.0.1:" + strconv.Itoa(def.HTTP) + "/x?y=1")
	if err != nil || resp.StatusCode != http.StatusPermanentRedirect || resp.Header.Get("Location") != httpsURL(def.HTTPS) {
		t.Fatalf("Umleitung: %v %v", resp, err)
	}

	m.OnChange = nil
	want := Ports{HTTPS: freePort(t), HTTP: freePort(t)}
	v, err := m.Apply(ctx, admin, want)
	if err != nil {
		t.Fatal(err)
	}
	if v.Ports != want || !v.RedirectActive || m.HTTPSPort() != want.HTTPS {
		t.Fatalf("View %+v", v)
	}
	if resp, err := get(httpsURL(want.HTTPS)); err != nil || resp.StatusCode != 200 {
		t.Fatalf("neuer Port: %v %v", resp, err)
	}
	// Die Umleitung zeigt sofort auf den neuen Port.
	resp, err = get("http://127.0.0.1:" + strconv.Itoa(want.HTTP) + "/x?y=1")
	if err != nil || resp.Header.Get("Location") != httpsURL(want.HTTPS) {
		t.Fatalf("neue Umleitung: %v %v", resp, err)
	}
	// Die alten Ports schließen nach der Schonfrist.
	time.Sleep(300 * time.Millisecond)
	if _, err := get(httpsURL(def.HTTPS)); err == nil {
		t.Error("alter Port antwortet noch")
	}
	if _, err := get("http://127.0.0.1:" + strconv.Itoa(def.HTTP) + "/"); err == nil {
		t.Error("alte Umleitung antwortet noch")
	}
	// Gespeichert: ein neuer Manager startet mit den neuen Ports.
	if v, ok, _ := st.Setting(ctx, SettingKey); !ok || v == "" {
		t.Fatal("nicht gespeichert")
	}
	m2 := &Manager{Host: "127.0.0.1", TLS: true, Defaults: def, Store: st}
	if p, ok := m2.stored(ctx); !ok || p != want {
		t.Errorf("gespeichert %+v %v", p, ok)
	}
	// Umleitung ausschalten.
	v, err = m.Apply(ctx, admin, Ports{HTTPS: want.HTTPS})
	if err != nil || v.RedirectActive || v.HTTP != 0 {
		t.Fatalf("ohne Umleitung: %+v %v", v, err)
	}
}

func TestStartFallsBackToDefaults(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m, def := newManager(t, st)
	// Gespeicherter Port ist von einem anderen Programm belegt.
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	bp := busy.Addr().(*net.TCPAddr).Port
	if err := st.SetSetting(ctx, SettingKey, `{"https":`+strconv.Itoa(bp)+`,"http":0}`); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if m.Current() != def {
		t.Errorf("Current %+v, erwartet %+v", m.Current(), def)
	}
}

func TestApplyRejects(t *testing.T) {
	ctx := context.Background()
	m, def := newManager(t, nil)
	m.InUse = func(_ context.Context, port int) string {
		if port == 8081 {
			return "Nginx Proxy Manager"
		}
		return ""
	}
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	bp := busy.Addr().(*net.TCPAddr).Port

	cases := []struct {
		name  string
		actor plans.Actor
		p     Ports
		code  string
	}{
		{"kein Admin", plans.Actor{UserID: 2}, Ports{HTTPS: 8443}, "forbidden"},
		{"Port 0", admin, Ports{HTTPS: 0}, "invalid_port"},
		{"zu groß", admin, Ports{HTTPS: 70000}, "invalid_port"},
		{"gleich", admin, Ports{HTTPS: 8443, HTTP: 8443}, "invalid_port"},
		{"SSH", admin, Ports{HTTPS: 22}, "port_reserved"},
		{"Samba", admin, Ports{HTTPS: 8443, HTTP: 445}, "port_reserved"},
		{"App", admin, Ports{HTTPS: 8081}, "port_in_use"},
		{"belegt", admin, Ports{HTTPS: bp}, "port_in_use"},
		{"Tausch", admin, Ports{HTTPS: def.HTTP, HTTP: def.HTTPS}, "port_in_use"},
	}
	for _, c := range cases {
		if _, err := m.Apply(ctx, c.actor, c.p); code(err) != c.code {
			t.Errorf("%s: %v, erwartet %s", c.name, err, c.code)
		}
	}
	if m.Current() != def {
		t.Errorf("Ports geändert: %+v", m.Current())
	}
	if resp, err := get(httpsURL(def.HTTPS)); err != nil || resp.StatusCode != 200 {
		t.Fatalf("Oberfläche nicht mehr erreichbar: %v %v", resp, err)
	}

	m.Locked = true
	if _, err := m.Apply(ctx, admin, Ports{HTTPS: 8443}); code(err) != "ports_locked" {
		t.Errorf("gesperrt: %v", err)
	}
}

func TestNoTLSNoRedirect(t *testing.T) {
	m := &Manager{TLS: false}
	if err := m.check(Ports{HTTPS: 8080, HTTP: 80}); code(err) != "invalid_port" {
		t.Errorf("Umleitung ohne TLS: %v", err)
	}
	if err := m.check(Ports{HTTPS: 8080}); err != nil {
		t.Error(err)
	}
}

func TestRedirectHandler(t *testing.T) {
	port := 443
	h := RedirectHandler(func() int { return port })
	for _, c := range []struct{ host, want string }{
		{"nas.local", "https://nas.local/a?b=1"},
		{"nas.local:80", "https://nas.local/a?b=1"},
		{"[fe80::1]:80", "https://[fe80::1]/a?b=1"},
	} {
		r, _ := http.NewRequest("GET", "http://"+c.host+"/a?b=1", nil)
		r.Host = c.host
		w := &recorder{h: http.Header{}}
		h.ServeHTTP(w, r)
		if got := w.h.Get("Location"); got != c.want {
			t.Errorf("%s: %q, erwartet %q", c.host, got, c.want)
		}
	}
	port = 8443
	r, _ := http.NewRequest("GET", "http://nas.local/", nil)
	w := &recorder{h: http.Header{}}
	h.ServeHTTP(w, r)
	if got := w.h.Get("Location"); got != "https://nas.local:8443/" {
		t.Errorf("Port: %q", got)
	}
	r.Host = "evil.com@x"
	w = &recorder{h: http.Header{}}
	h.ServeHTTP(w, r)
	if w.code != http.StatusBadRequest {
		t.Errorf("unsicherer Host: %d", w.code)
	}
}

type recorder struct {
	h    http.Header
	code int
}

func (r *recorder) Header() http.Header         { return r.h }
func (r *recorder) Write(b []byte) (int, error) { return len(b), nil }
func (r *recorder) WriteHeader(c int)           { r.code = c }
