package gateway

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"oraos/internal/apps"
	"oraos/internal/store"
	"oraos/internal/tlsutil"
)

func testGateway(t *testing.T, dir string) *Service {
	t.Helper()
	s := New(dir, "127.0.0.1", &apps.Service{}, &store.Store{})
	s.owner = func(context.Context, int) string { return "" }
	s.list = func(context.Context) ([]Target, error) { return []Target{}, nil }
	if err := s.Start(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "Verwaltung") })); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func port(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func client(t *testing.T, s *Service, host string) *http.Client {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(s.lookup(host).Cert)) {
		t.Fatal("Zertifikat fehlt")
	}
	c := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: host}}}
	t.Cleanup(c.CloseIdleConnections)
	return c
}

func request(t *testing.T, c *http.Client, port int, host string, code int) string {
	t.Helper()
	req, err := http.NewRequest("GET", fmt.Sprintf("https://127.0.0.1:%d/test?a=1", port), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	req.Header.Set("Cookie", "__Host-oraos_session=geheim; app=ok")
	req.Header.Set("X-Forwarded-For", "unbekannt")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != code {
		t.Fatalf("Status %d, %s: %v", resp.StatusCode, data, err)
	}
	if strings.Contains(resp.Header.Get("Set-Cookie"), "oraos_session") {
		t.Fatal("Sitzungs-Cookie der Verwaltung")
	}
	return string(data)
}

func TestHTTPSProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "app=ok" || r.Header.Get("X-Forwarded-For") != "127.0.0.1" || r.Header.Get("X-Forwarded-Proto") != "https" {
			t.Error("Falsche Header")
		}
		w.Header().Add("Set-Cookie", "__Host-oraos_session=bad")
		fmt.Fprint(w, r.Host+r.URL.RequestURI())
	}))
	defer upstream.Close()
	backend := upstream.Listener.Addr().(*net.TCPAddr).Port
	ctx := t.Context()
	s := testGateway(t, t.TempDir())
	var changed, moved atomic.Bool
	s.list = func(context.Context) ([]Target, error) {
		return []Target{{"test", "Test", 5432, 123}, {"test", "Test", backend, 123}}, nil
	}
	s.current = func(context.Context, string) (store.App, error) {
		a := store.App{ID: "test", Custom: true, CreatedAt: 123, State: apps.StateRunning, Ports: map[string]int{"db": 5432, "web": backend}}
		if moved.Load() {
			a.Ports["web"] = backend + 1
		}
		if changed.Load() {
			a.CreatedAt = 124
		}
		return a, nil
	}
	input := Input{Host: "app.example.org", App: "test", Mode: "local", Port: port(t)}
	for _, bad := range []int{0, 1} {
		input.AppPort = bad
		if err := s.Change(t.Context(), "save", input); err == nil {
			t.Fatalf("Falscher Zielport %d akzeptiert", bad)
		}
	}
	input.AppPort = backend
	if err := s.Change(ctx, "save", input); err != nil {
		t.Fatal(err)
	}
	c := client(t, s, input.Host)
	if got := request(t, c, input.Port, input.Host, 200); got != "app.example.org/test?a=1" {
		t.Fatal(got)
	}
	request(t, c, input.Port, "nicht-freigegeben.example.org", 421)
	moved.Store(true)
	request(t, c, input.Port, input.Host, 503)
	moved.Store(false)
	changed.Store(true)
	request(t, c, input.Port, input.Host, 503)
	if err := s.Change(ctx, "remove", input); err != nil {
		t.Fatal(err)
	}
	if view, err := s.View(ctx); err != nil || view.Running || len(view.Routes) != 0 {
		t.Fatal("Listener nicht beendet")
	}
}

func TestCertificateAndReload(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s := testGateway(t, dir)
	host := "nas.home.arpa"
	cert, key, err := tlsutil.Generate([]string{host}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	in := Input{Host: host, AllowAdmin: true, Mode: "import", Cert: string(cert), Key: string(key), Port: port(t)}
	if err = s.Change(ctx, "save", in); err != nil {
		t.Fatal(err)
	}
	if err = s.Change(ctx, "save", in); err == nil {
		t.Fatal("ohne Bestätigung ersetzt")
	}
	in.Replace = true
	in.Key = "falsch"
	if err = s.Change(ctx, "save", in); err == nil {
		t.Fatal("Schlüssel ungeprüft")
	}
	b, err := os.Stat(filepath.Join(dir, "domains.json"))
	if err != nil || b.Mode().Perm() != 0600 {
		t.Fatal("Schlüsselrechte")
	}
	s.Close()
	s = testGateway(t, dir)
	v, err := s.View(ctx)
	if err != nil || !v.Running || len(v.Routes) != 1 || v.Routes[0].Expires == nil {
		t.Fatalf("%v %v", v, err)
	}
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), "PRIVATE") {
		t.Fatal("Schlüssel sichtbar")
	}
	c := client(t, s, host)
	if got := request(t, c, in.Port, in.Host, 200); got != "Verwaltung" {
		t.Fatal(got)
	}
	if _, err = s.certificate(&tls.ClientHelloInfo{ServerName: "unknown.example.org"}); err == nil {
		t.Fatal("Unbekannter Host")
	}
}

func TestChecks(t *testing.T) {
	ctx := t.Context()
	s := testGateway(t, t.TempDir())
	for _, h := range []string{"127.0.0.1", "*.example.org", "a..com", "https://nas.de", "a.test:8080", "../host", "localhost"} {
		if domain(h) {
			t.Fatal(h)
		}
	}
	cert, key, err := tlsutil.Generate([]string{"nas.example.org"}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p := port(t)
	for _, in := range []Input{
		{Host: "app.example.org", Mode: "local", Port: p},
		{Host: "app.example.org", AllowAdmin: true, Mode: "import", Cert: string(cert), Key: string(key), Port: p},
		{Host: "app.example.org", AllowAdmin: true, Mode: "acme", Port: p},
		{Host: "app.example.org", Mode: "local", Port: 443},
		{Host: "app.example.org", Mode: "local", App: "http://localhost", Port: p},
	} {
		if s.Change(ctx, "save", in) == nil {
			t.Fatal(in.Mode)
		}
	}
	if err := s.Change(ctx, "save", Input{Host: "app.example.org", AllowAdmin: true, Mode: "acme", Accept: true, Port: p}); err != nil {
		t.Fatal(err)
	}
	if s.manager.HostPolicy(ctx, "app.example.org") != nil || s.manager.HostPolicy(ctx, "other.example.org") == nil {
		t.Fatal("ACME-Hostliste")
	}
	if err := s.Change(ctx, "remove", Input{Host: "app.example.org"}); err != nil {
		t.Fatal(err)
	}
	if s.manager.HostPolicy(ctx, "app.example.org") == nil {
		t.Fatal("Alte Domain aktiv")
	}
}

func TestRemoveStopsActiveProxy(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-time.After(5 * time.Second):
		}
	}))
	defer upstream.Close()
	backend := upstream.Listener.Addr().(*net.TCPAddr).Port
	s := testGateway(t, t.TempDir())
	s.list = func(context.Context) ([]Target, error) { return []Target{{"chat", "Chat", backend, 123}}, nil }
	s.current = func(context.Context, string) (store.App, error) {
		return store.App{ID: "chat", CreatedAt: 123, Custom: true, State: apps.StateRunning, Ports: map[string]int{"web": backend}}, nil
	}
	in := Input{Host: "chat.example.org", App: "chat", AppPort: backend, Mode: "local", Port: port(t)}
	if err := s.Change(t.Context(), "save", in); err != nil {
		t.Fatal(err)
	}
	// Der Listener bleibt wegen der zweiten Domain in Betrieb.
	if err := s.Change(t.Context(), "save", Input{Host: "nas.home.arpa", Mode: "local", AllowAdmin: true, Port: in.Port}); err != nil {
		t.Fatal(err)
	}
	c := client(t, s, in.Host)
	req, err := http.NewRequestWithContext(t.Context(), "GET", fmt.Sprintf("https://127.0.0.1:%d/", in.Port), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = in.Host
	go func() {
		if res, err := c.Do(req); err == nil {
			res.Body.Close()
		}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("Upstream nicht erreicht")
	}
	if err = s.Change(t.Context(), "remove", in); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Gelöschte Route blieb aktiv")
	}
}

type uploadRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (r *uploadRecorder) SetReadDeadline(deadline time.Time) error {
	r.deadline = deadline
	return nil
}
func TestProxyRefreshesUploadDeadline(t *testing.T) {
	r := &uploadRecorder{ResponseRecorder: httptest.NewRecorder()}
	b := &uploadBody{ReadCloser: io.NopCloser(strings.NewReader("ab")), controller: http.NewResponseController(r), last: time.Now().Add(-time.Minute)}
	defer b.Close()
	var one [1]byte
	if _, err := b.Read(one[:]); err != nil || r.deadline.Before(time.Now().Add(4*time.Minute)) {
		t.Fatalf("Lesefrist: %v (%v)", r.deadline, err)
	}
	first := r.deadline
	if _, err := b.Read(one[:]); err != nil || !r.deadline.Equal(first) {
		t.Fatalf("Frist unnötig neu gesetzt: %v (%v)", r.deadline, err)
	}
}

func TestImmediateReuseAfterRemoval(t *testing.T) {
	s := testGateway(t, t.TempDir())
	in := Input{Host: "nas.home.arpa", Mode: "local", AllowAdmin: true, Port: port(t)}
	for range 4 {
		if err := s.Change(t.Context(), "save", in); err != nil {
			t.Fatal(err)
		}
		if err := s.Change(t.Context(), "remove", in); err != nil {
			t.Fatal(err)
		}
	}
}
