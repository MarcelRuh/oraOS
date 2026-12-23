// Package gateway stellt nur ausdrücklich gewählte Ziele auf einem separaten
// TLS-Port bereit. Bei unbekannten Namen gibt es keinen Standarddienst.
package gateway

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
	"oraos/internal/apps"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/tlsutil"
)

const defaultPort = 9443

var label = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func domain(name string) bool {
	labels := strings.Split(name, ".")
	if len(name) > 253 || len(labels) < 2 || net.ParseIP(name) != nil {
		return false
	}
	for _, part := range labels {
		if !label.MatchString(part) {
			return false
		}
	}
	tld := labels[len(labels)-1]
	return tld[0] >= 'a' && tld[0] <= 'z' && tld != "localhost"
}

// Input wird niemals an die Oberfläche zurückgesendet.
type Input struct {
	Host       string `json:"host"`
	App        string `json:"app"` // leer für die explizit gewählte oraOS-Oberfläche
	Port       int    `json:"port"`
	AppPort    int    `json:"appPort"`
	Mode       string `json:"mode"`
	Cert       string `json:"cert"`
	Key        string `json:"key"`
	Accept     bool   `json:"accept"`
	AllowAdmin bool   `json:"allowAdmin"`
	Replace    bool   `json:"replace"`
}
type Target struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Port    int    `json:"port"`
	Created int64  `json:"-"`
}
type Route struct {
	Host      string     `json:"host"`
	App       string     `json:"app"`
	AppPort   int        `json:"appPort,omitempty"`
	Mode      string     `json:"mode"`
	Expires   *time.Time `json:"expires,omitempty"`
	Available bool       `json:"available"`
}
type View struct {
	Port    int      `json:"port"`
	Running bool     `json:"running"`
	Routes  []Route  `json:"routes"`
	Targets []Target `json:"targets"`
}
type mapping struct {
	Host, App, Mode string
	Created         int64
	Backend         int
	Cert, Key       string
	pair            *tls.Certificate
	active          context.Context
	cancel          context.CancelFunc
}
type settings struct {
	Port   int
	Routes map[string]mapping
}

type Service struct {
	dir, bind string
	list      func(context.Context) ([]Target, error)
	owner     func(context.Context, int) string
	httpPorts func(store.App) []int
	current   func(context.Context, string) (store.App, error)
	admin     http.Handler
	manager   *autocert.Manager
	transport *http.Transport
	mu        sync.RWMutex
	cfg       settings
	server    *http.Server
	listener  net.Listener
	expires   map[string]time.Time
}

func New(dir, bind string, a *apps.Service, st *store.Store) *Service {
	s := &Service{dir: dir, bind: bind, current: st.AppByID, expires: map[string]time.Time{}, cfg: settings{defaultPort, map[string]mapping{}}}
	s.transport = &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, ResponseHeaderTimeout: 2 * time.Minute, IdleConnTimeout: 60 * time.Second}
	s.owner = a.PortOwner
	s.httpPorts = a.HTTPPorts
	s.list = func(ctx context.Context) ([]Target, error) {
		all, err := st.ListApps(ctx)
		if err != nil {
			return nil, err
		}
		out := []Target{}
		for _, app := range all {
			for _, port := range s.httpPorts(app) {
				if port < 1 || port > 65535 {
					continue
				}
				out = append(out, Target{app.ID, app.Name, port, app.CreatedAt})
			}
		}
		return out, nil
	}
	s.manager = &autocert.Manager{Prompt: autocert.AcceptTOS, Cache: autocert.DirCache(filepath.Join(dir, "acme")), HostPolicy: func(_ context.Context, host string) error {
		if s.lookup(host).Mode != "acme" {
			return errors.New("Domain nicht freigegeben")
		}
		return nil
	}}
	return s
}

func (s *Service) lookup(host string) mapping {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Routes[host]
}

func (s *Service) certificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	host := strings.ToLower(hello.ServerName)
	m := s.lookup(host)
	switch m.Mode {
	case "acme":
		cert, err := s.manager.GetCertificate(hello)
		if err == nil && !slices.Contains(hello.SupportedProtos, acme.ALPNProto) && len(cert.Certificate) > 0 {
			if leaf, err := x509.ParseCertificate(cert.Certificate[0]); err == nil {
				s.mu.Lock()
				s.expires[host] = leaf.NotAfter
				s.mu.Unlock()
			}
		}
		return cert, err
	case "import", "local":
		if m.pair != nil && time.Now().Before(m.pair.Leaf.NotAfter) {
			return m.pair, nil
		}
	}
	return nil, errors.New("Kein Zertifikat für diese Domain")
}

func (m *mapping) parse() error {
	if m.Mode == "acme" {
		return nil
	}
	cert, err := tls.X509KeyPair([]byte(m.Cert), []byte(m.Key))
	if err != nil || len(cert.Certificate) == 0 {
		return svc.Bad("certificate", "Zertifikat und privater Schlüssel müssen zusammenpassen (PEM).")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil || leaf.VerifyHostname(m.Host) != nil || time.Now().Before(leaf.NotBefore) || !time.Now().Before(leaf.NotAfter) {
		return svc.Bad("certificate", "Das Zertifikat ist abgelaufen, noch nicht gültig oder für eine andere Domain ausgestellt.")
	}
	if len(leaf.ExtKeyUsage) > 0 && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageAny) {
		return svc.Bad("certificate", "Das Zertifikat ist für Server nicht zugelassen.")
	}
	cert.Leaf = leaf
	m.pair = &cert
	return nil
}

func (s *Service) available(ctx context.Context, m mapping) bool {
	if m.App == "" {
		return true
	}
	a, err := s.current(ctx, m.App)
	if err != nil || a.ID != m.App || a.CreatedAt != m.Created || a.State != apps.StateRunning || m.Backend < 1 {
		return false
	}
	return slices.Contains(s.httpPorts(a), m.Backend)
}

func (s *Service) View(ctx context.Context) (View, error) {
	s.mu.RLock()
	v := View{Port: s.cfg.Port, Running: s.server != nil, Routes: []Route{}, Targets: []Target{}}
	maps := s.cfg.Routes
	for _, m := range maps {
		r := Route{Host: m.Host, App: m.App, AppPort: m.Backend, Mode: m.Mode}
		if m.pair != nil {
			r.Expires = &m.pair.Leaf.NotAfter
		} else if expires, ok := s.expires[m.Host]; ok && m.Mode == "acme" {
			r.Expires = &expires
		}
		v.Routes = append(v.Routes, r)
	}
	s.mu.RUnlock()
	slices.SortFunc(v.Routes, func(a, b Route) int { return strings.Compare(a.Host, b.Host) })
	for i, r := range v.Routes {
		v.Routes[i].Available = s.available(ctx, maps[r.Host])
	}
	targets, err := s.list(ctx)
	if err == nil {
		v.Targets = targets
	}
	return v, nil
}

func (s *Service) Start(admin http.Handler) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.admin = admin
	b, err := os.ReadFile(filepath.Join(s.dir, "domains.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var cfg settings
	if err = json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	if cfg.Port < 1024 || cfg.Port > 65535 {
		return errors.New("Ungültiger Proxy-Port")
	}
	for host, m := range cfg.Routes {
		if host != m.Host || !domain(host) {
			return errors.New("Ungültiger Domainname")
		}
		// Abgelaufene Zertifikate dürfen andere Domains nicht abschalten.
		_ = m.parse()
		m.active, m.cancel = context.WithCancel(context.Background())
		cfg.Routes[host] = m
	}
	s.cfg = cfg
	if len(cfg.Routes) == 0 {
		return nil
	}
	return s.listen(cfg.Port)
}

func (s *Service) listen(port int) error {
	ln, err := net.Listen("tcp", net.JoinHostPort(s.bind, strconv.Itoa(port)))
	if err != nil {
		return svc.Conflict("gateway_port", "Der HTTPS-Port ist belegt oder nicht verfügbar.")
	}
	config := s.manager.TLSConfig()
	config.GetCertificate = s.certificate
	config.MinVersion = tls.VersionTLS12
	srv := &http.Server{Handler: s, TLSConfig: config, ReadTimeout: 5 * time.Minute, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 64 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	s.server = srv
	s.listener = ln
	go func() {
		_ = srv.ServeTLS(ln, "", "")
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.server == srv {
			s.server = nil
			s.listener = nil
		}
	}()
	return nil
}

// Den Port synchron freigeben. ServeTLS hat den Listener unmittelbar
// nach dem Start unter Umständen noch nicht am HTTP-Server registriert.
func (s *Service) detach() *http.Server {
	previous := s.server
	_ = s.listener.Close()
	s.server = nil
	s.listener = nil
	return previous
}

func (s *Service) stop() {
	if s.server != nil {
		_ = s.detach().Close()
	}
	s.transport.CloseIdleConnections()
}
func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.cfg.Routes {
		m.cancel()
	}
	s.stop()
}

func (s *Service) save(cfg settings) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, ".new-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(s.dir, "domains.json"))
}

func (s *Service) Change(ctx context.Context, action string, i Input) error {
	host := strings.ToLower(strings.TrimSpace(i.Host))
	if !domain(host) {
		return svc.Bad("domain", "Gib eine vollständige Domain ohne Protokoll, Port oder Pfad ein.")
	}
	m := mapping{Host: host, App: i.App, Mode: i.Mode}
	if action == "save" {
		if i.Port < 1024 || i.Port > 65535 {
			return svc.Bad("gateway_port", "Wähle einen Port von 1024 bis 65535.")
		}
		if i.App == "" && !i.AllowAdmin {
			return svc.Bad("gateway_admin", "Bestätige die Freigabe der oraOS-Verwaltung.")
		}
		if s.owner(ctx, i.Port) != "" {
			return svc.Conflict("gateway_port", "Der HTTPS-Port ist bereits für eine App reserviert.")
		}
		if i.App != "" {
			targets, err := s.list(ctx)
			if err != nil {
				return err
			}
			for _, target := range targets {
				if target.ID == i.App && target.Port == i.AppPort {
					m.Backend = target.Port
					m.Created = target.Created
					break
				}
			}
			if m.Backend < 1 || m.Backend == i.Port {
				return svc.Bad("gateway_app", "Wähle eine installierte HTTP-App mit einem eigenen Port.")
			}
		}
		switch i.Mode {
		case "local":
			cert, key, err := tlsutil.Generate([]string{host}, nil, time.Now())
			if err != nil {
				return err
			}
			m.Cert, m.Key = string(cert), string(key)
		case "import":
			m.Cert, m.Key = i.Cert, i.Key
		case "acme":
			if !i.Accept || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".lan") || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".home.arpa") {
				return svc.Bad("acme", "Für Let's Encrypt sind eine öffentliche Domain und die Zustimmung zu den Bedingungen nötig.")
			}
		default:
			return svc.Bad("gateway_mode", "Wähle eine Zertifikatsart.")
		}
		if err := m.parse(); err != nil {
			return err
		}
	} else if action != "remove" {
		return svc.Bad("gateway_action", "Unbekannte Aktion.")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.admin == nil {
		return svc.Conflict("gateway_start", "Die Domainverwaltung startet noch.")
	}
	next := settings{Port: s.cfg.Port, Routes: make(map[string]mapping, len(s.cfg.Routes)+1)}
	for h, r := range s.cfg.Routes {
		next.Routes[h] = r
	}
	old, exists := next.Routes[host]
	if action == "remove" {
		if !exists {
			return svc.NotFound("domain_missing", "Diese Domain gibt es nicht mehr.")
		}
		delete(next.Routes, host)
	} else {
		if exists != i.Replace {
			return svc.Conflict("domain_changed", "Die Domain wurde bereits geändert. Aktualisiere die Übersicht.")
		}
		if i.Port != next.Port && s.server != nil {
			return svc.Conflict("gateway_port", "Alle Domains verwenden denselben HTTPS-Port.")
		}
		next.Port = i.Port
		next.Routes[host] = m
	}
	started := false
	if action == "save" && s.server == nil {
		if err := s.listen(next.Port); err != nil {
			return err
		}
		started = true
	}
	if err := s.save(next); err != nil {
		if started {
			s.stop()
		}
		return err
	}
	// Erst nach dauerhaftem Speichern auch laufende Proxy-Verbindungen
	// (z.B. WebSockets) der entfernten oder geänderten Domain beenden.
	if exists {
		old.cancel()
	}
	if action == "save" {
		m.active, m.cancel = context.WithCancel(context.Background())
		next.Routes[host] = m
	}
	s.cfg = next
	delete(s.expires, host)
	s.transport.CloseIdleConnections()
	if len(next.Routes) == 0 && s.server != nil {
		// Auch die letzte Domain kann über ihre eigene Adresse gelöscht werden.
		// Die Antwort noch ausliefern, bevor die Verbindung endet.
		previous := s.detach()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if previous.Shutdown(ctx) != nil {
				_ = previous.Close()
			}
		}()
	}
	return nil
}

// Lange Uploads bleiben möglich, solange regelmäßig Daten eintreffen.
type uploadBody struct {
	io.ReadCloser
	controller *http.ResponseController
	last       time.Time
}

func (b *uploadBody) Read(p []byte) (int, error) {
	if now := time.Now(); now.Sub(b.last) >= 10*time.Second {
		_ = b.controller.SetReadDeadline(now.Add(5 * time.Minute))
		b.last = now
	}
	return b.ReadCloser.Read(p)
}

func ownCookie(name string) bool {
	name = strings.TrimPrefix(name, "__Host-")
	return name == "oraos_session" || name == "oraos_prelogin"
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := strings.ToLower(r.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	m := s.lookup(host)
	if r.TLS == nil || m.Host == "" || !strings.EqualFold(host, r.TLS.ServerName) || r.Method == http.MethodConnect {
		http.Error(w, "Domain nicht freigegeben", http.StatusMisdirectedRequest)
		return
	}
	if m.App == "" {
		if s.admin == nil {
			http.Error(w, "Verwaltung noch nicht bereit", http.StatusServiceUnavailable)
			return
		}
		s.admin.ServeHTTP(w, r)
		return
	}
	if !s.available(r.Context(), m) {
		http.Error(w, "App nicht verfügbar", http.StatusServiceUnavailable)
		return
	}
	target := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(m.Backend))}
	proxy := httputil.ReverseProxy{Transport: s.transport, Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(target)
		p.Out.Host = p.In.Host
		p.Out.Header.Del("X-Real-IP")
		p.Out.Header.Del("Cookie")
		for _, cookie := range p.In.Cookies() {
			if !ownCookie(cookie.Name) {
				p.Out.AddCookie(cookie)
			}
		}
		p.SetXForwarded()
	}, ModifyResponse: func(res *http.Response) error {
		cookies := res.Header.Values("Set-Cookie")
		res.Header.Del("Set-Cookie")
		for _, raw := range cookies {
			if cookie, err := http.ParseSetCookie(raw); err == nil && !ownCookie(cookie.Name) {
				res.Header.Add("Set-Cookie", raw)
			}
		}
		return nil
	}, ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(w, "App nicht erreichbar", http.StatusBadGateway)
	}}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(m.active, cancel)
	defer stop()
	if m.active.Err() != nil {
		http.Error(w, "Domain nicht mehr freigegeben", http.StatusMisdirectedRequest)
		return
	}
	request := r.WithContext(ctx)
	if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
		request.Body = &uploadBody{ReadCloser: r.Body, controller: http.NewResponseController(w)}
	}
	proxy.ServeHTTP(w, request)
}
