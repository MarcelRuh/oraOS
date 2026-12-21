package installer

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/auth"
	"oraos/internal/webui"
)

// HTTP-Oberfläche des Installers.
//
// Es gibt zwei Zugänge mit derselben API unter /api/install/:
//
//   - Local: der Kiosk-Browser auf dem Gerät (nur 127.0.0.1, ohne Anmeldung –
//     wer vor dem Gerät sitzt, darf installieren).
//   - Remote: HTTPS im Netzwerk, erst nach Eingabe des Zugangscodes, der auf
//     dem Bildschirm des Geräts steht.

const (
	maxBody       = 64 << 10
	sessionCookie = "oraos_install"
	sessionTTL    = 12 * time.Hour
	maxSessions   = 32
)

// ServerConfig beschreibt die HTTP-Oberfläche.
type ServerConfig struct {
	Installer *Installer
	// Code ist der Zugangscode für den Fernzugriff ("" = Fernzugriff gesperrt).
	Code string
	// UI liefert die Oberfläche (nil = eingebettetes installer.html).
	UI http.Handler
	// Access liefert dem Kiosk-Browser die Adressen für den Fernzugriff und
	// den Fingerabdruck des Zertifikats (nil = nicht anzeigen). Den Code
	// ergänzt der Server.
	Access func() Access
	Now    func() time.Time
	Log    *slog.Logger
}

// Access beschreibt den Fernzugriff. Nur der Kiosk-Browser auf dem Gerät
// bekommt sie – wer am Bildschirm sitzt, sieht den Code ohnehin.
type Access struct {
	URLs        []string `json:"urls"`
	Code        string   `json:"code"`
	Fingerprint string   `json:"fingerprint,omitempty"`
}

// Server ist die HTTP-Oberfläche des Installers.
type Server struct {
	in     *Installer
	code   string // normalisiert
	ui     http.Handler
	access func() Access
	now    func() time.Time
	log    *slog.Logger

	loginIP  *limiter
	loginAll *limiter

	mu       sync.Mutex
	sessions map[string]time.Time // sha256(Token) → Ablauf
}

// NewServer erzeugt die HTTP-Oberfläche.
func NewServer(cfg ServerConfig) *Server {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.UI == nil {
		cfg.UI = webui.HandlerIndex(webui.FS(), "installer.html")
	}
	return &Server{
		in: cfg.Installer, code: auth.NormalizeSetupCode(cfg.Code), ui: cfg.UI,
		access: cfg.Access, now: cfg.Now, log: cfg.Log,
		loginIP:  newLimiter(5, time.Minute, cfg.Now),
		loginAll: newLimiter(30, time.Minute, cfg.Now),
		sessions: map[string]time.Time{},
	}
}

// Local ist der Zugang für den Kiosk-Browser (nur Loopback, ohne Anmeldung).
func (s *Server) Local() http.Handler { return s.handler(false) }

// Remote ist der Zugang im Netzwerk (mit Zugangscode).
func (s *Server) Remote() http.Handler { return s.handler(true) }

func (s *Server) handler(remote bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/install/info", func(w http.ResponseWriter, r *http.Request) {
		s.handleInfo(w, r, remote)
	})
	if remote {
		mux.HandleFunc("POST /api/install/login", s.handleLogin)
		mux.HandleFunc("POST /api/install/logout", s.handleLogout)
	}
	mux.Handle("GET /api/install/disks", s.guard(remote, s.handleDisks))
	mux.Handle("POST /api/install/start", s.guard(remote, s.handleStart))
	mux.Handle("GET /api/install/status", s.guard(remote, s.handleStatus))
	mux.Handle("GET /api/install/log", s.guard(remote, s.handleLog))
	mux.Handle("POST /api/install/power", s.guard(remote, s.handlePower))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "Diese Schnittstelle gibt es nicht.")
	})
	mux.Handle("/", s.ui)

	var h http.Handler = checkOrigin(mux)
	if !remote {
		h = localOnly(h)
	}
	return securityHeaders(h)
}

// --- Handler -----------------------------------------------------------------

// InfoResponse ist Info plus der Zugangsstand des Aufrufs.
type InfoResponse struct {
	Info
	// Local ist true im Kiosk-Browser auf dem Gerät.
	Local bool `json:"local"`
	// Authenticated ist true, wenn die API ohne weitere Anmeldung nutzbar ist.
	Authenticated bool `json:"authenticated"`
	// RemoteEnabled ist false, wenn kein Zugangscode gesetzt ist.
	RemoteEnabled bool `json:"remoteEnabled"`
	// Access zeigt der Kiosk an, damit man auch von einem anderen Rechner
	// aus installieren kann (nur lokal und nur mit Zugangscode).
	Access *Access `json:"access,omitempty"`
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request, remote bool) {
	resp := InfoResponse{
		Info: s.in.Info(), Local: !remote,
		Authenticated: !remote || s.authed(r), RemoteEnabled: s.code != "",
	}
	if !remote && s.code != "" && s.access != nil {
		a := s.access()
		a.Code = FormatCode(s.code)
		if a.URLs == nil {
			a.URLs = []string{}
		}
		resp.Access = &a
	}
	writeJSON(w, http.StatusOK, resp)
}

// FormatCode gliedert einen normalisierten Code zum Ablesen in Vierergruppen
// („ABCD2345“ → „ABCD-2345“).
func FormatCode(code string) string {
	var b strings.Builder
	n := 0
	for _, r := range code {
		if n > 0 && n%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.code == "" {
		writeError(w, http.StatusForbidden, "remote_disabled", "Der Fernzugriff ist ausgeschaltet.")
		return
	}
	ip := clientIP(r)
	if ok, wait := s.loginIP.allow(ip); !ok {
		writeRateLimited(w, wait)
		return
	}
	if ok, wait := s.loginAll.allow("*"); !ok {
		writeRateLimited(w, wait)
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !tokenEqual(auth.NormalizeSetupCode(req.Code), s.code) {
		s.log.Warn("installer: falscher Zugangscode", "ip", ip)
		writeError(w, http.StatusUnauthorized, "bad_code", "Der Zugangscode stimmt nicht.")
		return
	}
	tok, err := newToken()
	if err != nil {
		s.internal(w, "Sitzung", err)
		return
	}
	s.addSession(tok)
	setCookie(w, r, sessionCookie, tok, sessionTTL)
	s.log.Info("installer: Fernzugriff angemeldet", "ip", ip)
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.mu.Lock()
		delete(s.sessions, sessionKey(c.Value))
		s.mu.Unlock()
	}
	setCookie(w, r, sessionCookie, "", -1)
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": false})
}

func (s *Server) handleDisks(w http.ResponseWriter, r *http.Request) {
	list, err := s.in.Disks(r.Context())
	if err != nil {
		s.log.Error("installer: Platten nicht lesbar", "err", err)
		writeError(w, http.StatusInternalServerError, "disks_failed",
			"Die Platten konnten nicht eingelesen werden. Details stehen im Systemprotokoll.")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	var set Settings
	if !decodeJSON(w, r, &set) {
		return
	}
	if err := s.in.Start(r.Context(), set); err != nil {
		s.fail(w, "Start", err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.in.Status())
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.in.Status())
}

// LogResponse ist ein Ausschnitt des Installationsprotokolls.
type LogResponse struct {
	Entries []LogEntry `json:"entries"`
	Seq     int64      `json:"seq"`
}

func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	var since int64
	if v := r.URL.Query().Get("since"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "bad_request", "Ungültige Anfrage: „since“ muss eine Zahl ≥ 0 sein.")
			return
		}
		since = n
	}
	entries, seq := s.in.Log(since)
	writeJSON(w, http.StatusOK, LogResponse{Entries: entries, Seq: seq})
}

func (s *Server) handlePower(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.in.Power(req.Action); err != nil {
		s.fail(w, "Power", err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"power": req.Action})
}

// fail ordnet Fehler des Installers HTTP-Antworten zu.
func (s *Server) fail(w http.ResponseWriter, what string, err error) {
	var fe *FieldError
	switch {
	case errors.As(err, &fe):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]string{
			"code": "invalid", "message": fe.Message, "field": fe.Field}})
	case errors.Is(err, ErrBusy):
		writeError(w, http.StatusConflict, "busy", err.Error())
	case errors.Is(err, ErrDone):
		writeError(w, http.StatusConflict, "done", err.Error())
	case errors.Is(err, ErrBadAction):
		writeError(w, http.StatusBadRequest, "bad_action", err.Error())
	default:
		s.internal(w, what, err)
	}
}

func (s *Server) internal(w http.ResponseWriter, what string, err error) {
	s.log.Error("installer: interner Fehler", "bei", what, "err", err)
	writeError(w, http.StatusInternalServerError, "internal",
		"Da ist intern etwas schiefgelaufen. Details stehen im Systemprotokoll.")
}

// --- Sitzungen ----------------------------------------------------------------

// guard verlangt im Fernzugriff eine Sitzung.
func (s *Server) guard(remote bool, h http.HandlerFunc) http.Handler {
	if !remote {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authed(r) {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "Bitte zuerst den Zugangscode eingeben.")
			return
		}
		h(w, r)
	})
}

func sessionKey(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func (s *Server) authed(r *http.Request) bool {
	if s.code == "" {
		return false
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil || !validToken(c.Value) {
		return false
	}
	key := sessionKey(c.Value)
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.sessions[key]
	if !ok {
		return false
	}
	if !s.now().Before(exp) {
		delete(s.sessions, key)
		return false
	}
	return true
}

func (s *Server) addSession(tok string) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, exp := range s.sessions {
		if !now.Before(exp) {
			delete(s.sessions, k)
		}
	}
	for len(s.sessions) >= maxSessions {
		var oldest string
		var at time.Time
		for k, exp := range s.sessions {
			if oldest == "" || exp.Before(at) {
				oldest, at = k, exp
			}
		}
		delete(s.sessions, oldest)
	}
	s.sessions[sessionKey(tok)] = now.Add(sessionTTL)
}

// --- Middleware ---------------------------------------------------------------

// localOnly lässt nur Aufrufe über Loopback mit Loopback-Host zu (gegen DNS-
// Rebinding aus dem Netz).
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host) || !loopbackAddr(r.RemoteAddr) {
			writeError(w, http.StatusForbidden, "forbidden_host", "Dieser Zugang ist nur auf dem Gerät selbst erreichbar.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func loopbackHost(host string) bool {
	h := host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		h = hh
	}
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func loopbackAddr(addr string) bool {
	h, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=(), serial=()")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; "+
			"script-src 'self'; connect-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

// checkOrigin begrenzt die Anfragegröße und lehnt schreibende Anfragen von
// fremden Seiten ab.
func checkOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		if !safeMethod(r.Method) {
			if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
				writeError(w, http.StatusForbidden, "csrf_failed", "Anfrage von fremder Seite abgelehnt.")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				scheme := "http"
				if r.TLS != nil {
					scheme = "https"
				}
				if origin != scheme+"://"+r.Host {
					writeError(w, http.StatusForbidden, "csrf_failed", "Anfrage von fremder Seite abgelehnt.")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// --- Hilfen -------------------------------------------------------------------

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

func clientIP(r *http.Request) string {
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}

func tokenEqual(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func validToken(s string) bool {
	b, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && len(b) == 32
}

func setCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge time.Duration) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true,
		Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode}
	switch {
	case maxAge > 0:
		c.MaxAge = int(maxAge / time.Second)
	case maxAge < 0:
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func writeRateLimited(w http.ResponseWriter, wait int64) {
	w.Header().Set("Retry-After", strconv.FormatInt(wait, 10))
	writeError(w, http.StatusTooManyRequests, "rate_limited", "Zu viele Anfragen – bitte einen Moment warten.")
}

// decodeJSON liest genau ein JSON-Objekt ohne unbekannte Felder.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type",
			"Bitte als JSON senden (Content-Type: application/json).")
		return false
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err = dec.Decode(v)
	if err == nil {
		if dec.Decode(&struct{}{}) != io.EOF {
			err = errors.New("trailing data")
		}
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large", "Die Anfrage ist zu groß.")
			return false
		}
		writeError(w, http.StatusBadRequest, "bad_request", "Ungültige Anfrage: "+jsonProblem(err))
		return false
	}
	return true
}

func jsonProblem(err error) string {
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	switch {
	case errors.Is(err, io.EOF):
		return "leerer Inhalt."
	case errors.As(err, &se), errors.Is(err, io.ErrUnexpectedEOF), err.Error() == "trailing data":
		return "kein gültiges JSON."
	case errors.As(err, &te):
		return "falscher Typ für Feld „" + te.Field + "“."
	case strings.HasPrefix(err.Error(), "json: unknown field"):
		return "unbekanntes Feld."
	default:
		return "Inhalt nicht lesbar."
	}
}

// --- Rate-Limit (Token-Bucket je Schlüssel) ----------------------------------

type limiter struct {
	mu      sync.Mutex
	rate    float64 // Tokens pro Sekunde
	burst   float64
	now     func() time.Time
	buckets map[string]*bucket
	sweep   time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newLimiter(n int, per time.Duration, now func() time.Time) *limiter {
	return &limiter{rate: float64(n) / per.Seconds(), burst: float64(n), now: now,
		buckets: map[string]*bucket{}}
}

// allow nimmt ein Token; sonst die Wartezeit in Sekunden.
func (l *limiter) allow(key string) (bool, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.cleanup(now)
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	if el := now.Sub(b.last).Seconds(); el > 0 {
		b.tokens = math.Min(l.burst, b.tokens+el*l.rate)
	}
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	wait := int64(math.Ceil((1 - b.tokens) / l.rate))
	if wait < 1 {
		wait = 1
	}
	return false, wait
}

// cleanup entfernt höchstens einmal pro Minute volle Eimer.
func (l *limiter) cleanup(now time.Time) {
	if now.Sub(l.sweep) < time.Minute {
		return
	}
	l.sweep = now
	for k, b := range l.buckets {
		if b.tokens+now.Sub(b.last).Seconds()*l.rate >= l.burst {
			delete(l.buckets, k)
		}
	}
}
