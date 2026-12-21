// Package webport verwaltet die Ports der Weboberfläche: HTTPS (Standard 443)
// und die Umleitung von http:// (Standard 80). Beide lassen sich in der
// Oberfläche ändern – etwa damit ein Reverse-Proxy wie Nginx Proxy Manager
// 80 und 443 bekommt. orad wechselt dabei ohne Neustart: Erst wenn die neuen
// Ports offen sind und die Einstellung gespeichert ist, schließt er die alten.
//
// Reihenfolge: Startkonfiguration (Standard, /etc/default/orad, Flags) →
// gespeicherte Einstellung. Steht ORAD_LISTEN oder ORAD_REDIRECT ausdrücklich
// in /etc/default/orad (oder als Flag), gilt nur das – die Oberfläche zeigt die
// Ports dann gesperrt an. So bleibt immer ein Weg zurück, falls die Oberfläche
// nicht mehr erreichbar ist.
package webport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

// SettingKey ist der Schlüssel der gespeicherten Ports in der Datenbank.
const SettingKey = "web.ports"

// Ports der Weboberfläche. HTTP 0 heißt: keine Umleitung von http://.
type Ports struct {
	HTTPS int `json:"https"`
	HTTP  int `json:"http"`
}

// View ist die Antwort von GET/PUT /system/webports.
type View struct {
	Ports
	// TLS meldet, ob die Oberfläche über HTTPS läuft (sonst gibt es keine Umleitung).
	TLS bool `json:"tls"`
	// Locked: die Ports stehen in /etc/default/orad und sind hier nicht änderbar.
	Locked bool `json:"locked"`
	// Defaults sind die Ports aus der Startkonfiguration.
	Defaults Ports `json:"defaults"`
	// RedirectActive meldet, ob die Umleitung gerade wirklich läuft.
	RedirectActive bool `json:"redirectActive"`
}

// Ports, die das System für sich braucht (SSH, rpcbind, Samba, DNS).
var systemPorts = map[int]string{22: "SSH", 53: "DNS", 111: "rpcbind", 139: "Samba", 445: "Samba"}

// Manager öffnet die Listener der Weboberfläche und tauscht sie bei einer
// Änderung aus.
type Manager struct {
	// Host ist die Bind-Adresse aus der Startkonfiguration ("" = alle).
	Host string
	// TLS: HTTPS mit dem Zertifikat aus Server.TLSConfig.
	TLS bool
	// Locked: Ports kommen aus /etc/default/orad oder Flags.
	Locked bool
	// Defaults sind die Ports aus der Startkonfiguration (HTTP 0 = aus).
	Defaults Ports
	// Store speichert die Einstellung (nil = nur im Speicher, für Tests).
	Store *store.Store
	// Server ist der Webserver der Oberfläche.
	Server *http.Server
	// Redirect ist der Server für die Umleitung; sein Handler wird gesetzt.
	Redirect *http.Server
	// InUse nennt die App, die einen Port belegt ("" = frei).
	InUse func(ctx context.Context, port int) string
	// OnChange wird nach jedem Wechsel aufgerufen (Avahi, reservierte Ports …).
	OnChange func(Ports)
	// Errors erhält Fehler, mit denen der Webserver nicht weiterlaufen kann.
	Errors chan<- error
	Log    *slog.Logger
	// Grace ist die Zeit, bis die alten Ports schließen (Standard 5 s): Die
	// Antwort auf die Änderung geht noch über die alte Verbindung hinaus.
	Grace time.Duration
	// Listen öffnet einen Port (Standard net.Listen; für Tests ersetzbar).
	Listen func(network, addr string) (net.Listener, error)

	mu        sync.Mutex
	cur       Ports
	mainLn    net.Listener
	redirLn   net.Listener
	httpsPort atomic.Int64
	started   bool
}

func (m *Manager) log() *slog.Logger {
	if m.Log != nil {
		return m.Log
	}
	return slog.Default()
}

func (m *Manager) listen(port int) (net.Listener, error) {
	l := m.Listen
	if l == nil {
		l = net.Listen
	}
	return l("tcp", net.JoinHostPort(m.Host, strconv.Itoa(port)))
}

// Current liefert die eingestellten Ports.
func (m *Manager) Current() Ports {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cur
}

// HTTPSPort ist der Port der Oberfläche (auch ohne TLS der Hauptport).
func (m *Manager) HTTPSPort() int { return int(m.httpsPort.Load()) }

// View liefert den Zustand für die Oberfläche.
func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	return View{Ports: m.cur, TLS: m.TLS, Locked: m.Locked, Defaults: m.Defaults, RedirectActive: m.redirLn != nil}
}

// stored liest die gespeicherte Einstellung (ok = vorhanden und gültig).
func (m *Manager) stored(ctx context.Context) (Ports, bool) {
	if m.Store == nil || m.Locked {
		return Ports{}, false
	}
	v, ok, err := m.Store.Setting(ctx, SettingKey)
	if err != nil || !ok {
		return Ports{}, false
	}
	var p Ports
	if json.Unmarshal([]byte(v), &p) != nil || m.check(p) != nil {
		m.log().Warn("Gespeicherte Ports der Weboberfläche ungültig – nutze die Standardwerte", "value", v)
		return Ports{}, false
	}
	return p, true
}

// Start öffnet die Ports und startet die Server. Lässt sich die gespeicherte
// Einstellung nicht öffnen, nimmt orad die Startkonfiguration – so bleibt die
// Oberfläche erreichbar.
func (m *Manager) Start(ctx context.Context) error {
	if m.Redirect != nil {
		m.Redirect.Handler = RedirectHandler(m.HTTPSPort)
	}
	want := m.Defaults
	if p, ok := m.stored(ctx); ok {
		want = p
	}
	ln, err := m.listen(want.HTTPS)
	if err != nil && want != m.Defaults {
		m.log().Warn("Gespeicherter Port der Weboberfläche nicht verfügbar – nutze den Standardport",
			"port", want.HTTPS, "standard", m.Defaults.HTTPS, "err", err)
		want = m.Defaults
		ln, err = m.listen(want.HTTPS)
	}
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.cur = want
	m.mainLn = ln
	m.httpsPort.Store(int64(want.HTTPS))
	m.started = true
	go m.serveMain(ln)
	if want.HTTP != 0 && m.TLS && m.Redirect != nil {
		if rl, err := m.listen(want.HTTP); err != nil {
			// Ohne Umleitung geht es auch – nur http:// funktioniert dann nicht.
			m.log().Warn("Umleitung von http auf https nicht möglich", "port", want.HTTP, "err", err)
		} else {
			m.redirLn = rl
			go m.serveRedirect(rl)
		}
	}
	m.mu.Unlock()
	m.log().Info("Weboberfläche", "https", want.HTTPS, "http", want.HTTP, "tls", m.TLS)
	if m.OnChange != nil {
		m.OnChange(want)
	}
	return nil
}

func ignorable(err error) bool {
	return err == nil || errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed)
}

func (m *Manager) serveMain(ln net.Listener) {
	var err error
	if m.TLS {
		err = m.Server.ServeTLS(ln, "", "")
	} else {
		err = m.Server.Serve(ln)
	}
	if ignorable(err) {
		return
	}
	m.log().Error("Webserver beendet", "addr", ln.Addr().String(), "err", err)
	if m.Errors != nil {
		select {
		case m.Errors <- err:
		default:
		}
	}
}

func (m *Manager) serveRedirect(ln net.Listener) {
	if err := m.Redirect.Serve(ln); !ignorable(err) {
		m.log().Warn("Umleitung beendet", "addr", ln.Addr().String(), "err", err)
	}
}

// check prüft die Werte ohne Rücksicht auf belegte Ports.
func (m *Manager) check(p Ports) error {
	if p.HTTPS < 1 || p.HTTPS > 65535 {
		return svc.Bad("invalid_port", "Der Port der Weboberfläche muss zwischen 1 und 65535 liegen.")
	}
	if p.HTTP < 0 || p.HTTP > 65535 {
		return svc.Bad("invalid_port", "Der Port für http:// muss zwischen 1 und 65535 liegen (0 = aus).")
	}
	if p.HTTP != 0 && !m.TLS {
		return svc.Bad("invalid_port", "Ohne HTTPS gibt es keine Umleitung von http://.")
	}
	if p.HTTP == p.HTTPS {
		return svc.Bad("invalid_port", "Die beiden Ports müssen verschieden sein.")
	}
	for _, port := range []int{p.HTTPS, p.HTTP} {
		if name, ok := systemPorts[port]; ok {
			return svc.Conflict("port_reserved", fmt.Sprintf("Port %d braucht das System (%s).", port, name))
		}
	}
	return nil
}

// Apply stellt auf neue Ports um. Die alten Ports schließen kurz danach.
func (m *Manager) Apply(ctx context.Context, a plans.Actor, p Ports) (View, error) {
	if !a.Admin {
		return View{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if m.Locked {
		return View{}, svc.Conflict("ports_locked",
			"Die Ports sind in /etc/default/orad festgelegt (ORAD_LISTEN/ORAD_REDIRECT) und lassen sich nur dort ändern.")
	}
	if err := m.check(p); err != nil {
		return View{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.started {
		return View{}, svc.Unavailable("unavailable", "Der Webserver läuft noch nicht.", nil)
	}
	old := m.cur
	if p == old {
		return m.viewLocked(), nil
	}
	// Ports von Apps – auch angehaltener – bleiben tabu.
	if m.InUse != nil {
		for _, port := range []int{p.HTTPS, p.HTTP} {
			if port == 0 || port == old.HTTPS || port == old.HTTP {
				continue
			}
			if app := m.InUse(ctx, port); app != "" {
				return View{}, svc.Conflict("port_in_use", fmt.Sprintf("Port %d gehört schon der App „%s“.", port, app))
			}
		}
	}
	// Tausch zwischen den beiden eigenen Ports geht nicht in einem Schritt.
	if (p.HTTPS == old.HTTP && old.HTTP != 0) || (p.HTTP == old.HTTPS && p.HTTP != 0) {
		return View{}, svc.Conflict("port_in_use",
			"Dieser Port wird gerade von oraOS selbst für die andere Aufgabe genutzt. Bitte erst einen anderen Port wählen.")
	}

	// 1. Neue Ports öffnen.
	var newMain, newRedir net.Listener
	closeNew := func() {
		if newMain != nil {
			_ = newMain.Close()
		}
		if newRedir != nil {
			_ = newRedir.Close()
		}
	}
	var err error
	if p.HTTPS != old.HTTPS {
		if newMain, err = m.listen(p.HTTPS); err != nil {
			return View{}, busyErr(p.HTTPS, err)
		}
	}
	redirChange := p.HTTP != old.HTTP || (p.HTTP != 0 && m.redirLn == nil)
	if redirChange && p.HTTP != 0 && m.Redirect != nil {
		if newRedir, err = m.listen(p.HTTP); err != nil {
			closeNew()
			return View{}, busyErr(p.HTTP, err)
		}
	}

	// 2. Speichern – erst danach wird umgeschaltet.
	if m.Store != nil {
		b, _ := json.Marshal(p)
		if err := m.Store.SetSetting(ctx, SettingKey, string(b)); err != nil {
			closeNew()
			return View{}, svc.Failed("Die Einstellung konnte nicht gespeichert werden.", err)
		}
	}

	// 3. Umschalten; die alten Ports schließen nach der Schonfrist.
	var retire []net.Listener
	if newMain != nil {
		retire = append(retire, m.mainLn)
		m.mainLn = newMain
		m.httpsPort.Store(int64(p.HTTPS))
		go m.serveMain(newMain)
	}
	if redirChange {
		if m.redirLn != nil {
			retire = append(retire, m.redirLn)
		}
		m.redirLn = newRedir
		if newRedir != nil {
			go m.serveRedirect(newRedir)
		}
	}
	m.cur = p
	grace := m.Grace
	if grace == 0 {
		grace = 5 * time.Second
	}
	if len(retire) > 0 {
		time.AfterFunc(grace, func() {
			for _, l := range retire {
				_ = l.Close()
			}
		})
	}
	if m.Store != nil {
		_ = svc.Audit(ctx, m.Store, m.log(), a, "system.webports", "done",
			map[string]any{"https": p.HTTPS, "http": p.HTTP, "previousHttps": old.HTTPS, "previousHttp": old.HTTP})
	}
	m.log().Warn("Ports der Weboberfläche geändert", "https", p.HTTPS, "http", p.HTTP,
		"vorher_https", old.HTTPS, "vorher_http", old.HTTP, "user", a.UserName)
	if m.OnChange != nil {
		go m.OnChange(p)
	}
	return m.viewLocked(), nil
}

func (m *Manager) viewLocked() View {
	return View{Ports: m.cur, TLS: m.TLS, Locked: m.Locked, Defaults: m.Defaults, RedirectActive: m.redirLn != nil}
}

func busyErr(port int, err error) error {
	return &svc.Error{
		Status: http.StatusConflict, Code: "port_in_use",
		Message: fmt.Sprintf("Port %d lässt sich nicht öffnen – ein anderes Programm nutzt ihn schon.", port),
		Err:     err,
	}
}

// RedirectHandler leitet http:// dauerhaft auf https:// um; port liefert den
// aktuellen HTTPS-Port.
func RedirectHandler(port func() int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host == "" || strings.ContainsAny(host, "/\\@ ") {
			http.Error(w, "Bitte https:// verwenden.", http.StatusBadRequest)
			return
		}
		if strings.Contains(host, ":") { // IPv6
			host = "[" + strings.Trim(host, "[]") + "]"
		}
		if p := port(); p != 0 && p != 443 {
			host += ":" + strconv.Itoa(p)
		}
		w.Header().Set("Connection", "close")
		http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusPermanentRedirect)
	})
}
