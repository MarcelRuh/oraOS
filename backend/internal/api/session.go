package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"oraos/internal/auth"
	"oraos/internal/plans"
	"oraos/internal/store"
)

// maxBody begrenzt den Körper jeder Anfrage (die API kennt nur kleine JSON-Objekte).
const maxBody = 64 << 10

// preLoginTTL: so lange gilt das CSRF-Cookie für Anmeldung und Einrichtung.
const preLoginTTL = time.Hour

// Cookie-Namen. Unter TLS mit __Host--Präfix: Der Browser akzeptiert sie
// dann nur mit Secure, ohne Domain und mit Path=/ – Subdomains können sie
// weder setzen noch überschreiben.
func cookieNames(r *http.Request) (session, prelogin string) {
	if r.TLS != nil {
		return "__Host-oraos_session", "__Host-oraos_prelogin"
	}
	return "oraos_session", "oraos_prelogin"
}

func setCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge time.Duration) {
	c := &http.Cookie{
		Name: name, Value: value, Path: "/",
		HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode,
	}
	switch {
	case maxAge > 0:
		c.MaxAge = int(maxAge / time.Second)
	case maxAge < 0:
		c.MaxAge = -1 // löschen
	}
	http.SetCookie(w, c)
}

func clearCookie(w http.ResponseWriter, r *http.Request, name string) {
	setCookie(w, r, name, "", -1)
}

// clientIP ist die Gegenstelle der TCP-Verbindung. Proxy-Header werden
// bewusst nicht ausgewertet (orad steht direkt im Heimnetz).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func clientOf(r *http.Request) auth.Client {
	ua := r.UserAgent()
	if len(ua) > 256 {
		ua = ua[:256]
	}
	return auth.Client{IP: clientIP(r), UserAgent: ua}
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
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

// validToken prüft das Format eines selbst erzeugten Tokens (32 Byte base64url).
func validToken(t string) bool {
	b, err := base64.RawURLEncoding.DecodeString(t)
	return err == nil && len(b) == 32
}

// checkOrigin ist die erste CSRF-Schranke für alle verändernden Anfragen:
// Kommt die Anfrage erkennbar von einer fremden Seite (Sec-Fetch-Site oder
// Origin), wird sie abgewiesen. Programme ohne diese Header (curl, Skripte)
// kommen durch – für sie gilt weiter das CSRF-Token. Außerdem wird der
// Körper jeder Anfrage auf maxBody begrenzt.
func (s *Server) checkOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(maxBody)
		if r.Method == http.MethodPut && r.URL.Path == "/api/v1/home/links" {
			limit = 320 << 10 // Bis zu 100 Links mit je 2000 URL-Bytes und ein Bild in Base64.
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/system/restore" {
			limit = maxRestoreBody
		}
		if r.Method == http.MethodPost && (r.URL.Path == "/api/v1/apps/custom" || r.URL.Path == "/api/v1/apps/custom/preflight") ||
			r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/apps/") && strings.HasSuffix(r.URL.Path, "/compose") {
			limit = maxCustomBody
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/files/upload" {
			limit = maxUploadBody
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/files/copy-jobs" {
			limit = 2 << 20 // Nur die ausgewählten Pfade, keine Dateiinhalte.
		}
		if r.URL.Path == "/api/v1/files/chunk" {
			limit = chunkSize
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if !safeMethod(r.Method) {
			if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
				writeError(w, http.StatusForbidden, codeCSRF, "Anfrage von fremder Seite abgelehnt.")
				return
			}
			if o := r.Header.Get("Origin"); o != "" {
				scheme := "http"
				if r.TLS != nil {
					scheme = "https"
				}
				if o != scheme+"://"+r.Host {
					writeError(w, http.StatusForbidden, codeCSRF, "Anfrage von fremder Seite abgelehnt.")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

type ctxKey int

const sessionKey ctxKey = 1

func sessionFrom(ctx context.Context) (store.Session, bool) {
	s, ok := ctx.Value(sessionKey).(store.Session)
	return s, ok
}

func mustSession(r *http.Request) store.Session {
	s, _ := sessionFrom(r.Context())
	return s
}

func actorOf(r *http.Request) plans.Actor {
	s := mustSession(r)
	return plans.Actor{UserID: s.UserID, UserName: s.User.Name, SessionID: s.ID,
		IP: clientIP(r), Admin: s.User.IsAdmin()}
}

// authed verlangt eine gültige Sitzung; verändernde Anfragen zusätzlich das
// CSRF-Token der Sitzung im Header X-CSRF-Token und ein freies Rate-Limit.
func (s *Server) authed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name, _ := cookieNames(r)
		c, err := r.Cookie(name)
		if err != nil || c.Value == "" {
			s.writeErr(w, r, auth.ErrUnauthorized)
			return
		}
		authenticate := s.Auth.Authenticate
		// Hintergrundabrufe und das Wiederverbinden des Ereignisstroms
		// prüfen dieselben Rechte, ohne die Anmeldung wach zu halten.
		if safeMethod(r.Method) && (r.Header.Get("X-OraOS-Background") == "1" || r.URL.Path == "/api/v1/ws") {
			authenticate = s.Auth.CheckSession
		}
		sess, err := authenticate(r.Context(), c.Value)
		if err != nil {
			// Kein Set-Cookie bei 401. Die Antwort kann nach einer neuen
			// Anmeldung eintreffen und deren gültiges Cookie löschen.
			s.writeErr(w, r, err)
			return
		}
		if !safeMethod(r.Method) {
			if !tokenEqual(r.Header.Get("X-CSRF-Token"), sess.CSRFToken) {
				writeError(w, http.StatusForbidden, codeCSRF,
					"Sicherheitsprüfung fehlgeschlagen (CSRF). Bitte Seite neu laden.")
				return
			}
			limit := s.writeLimit
			if r.URL.Path == "/api/v1/files/chunk" {
				limit = s.chunkLimit
			}
			if ok, wait := limit.allow("s:" + strconv.FormatInt(sess.ID, 10)); !ok {
				writeRateLimited(w, wait)
				return
			}
		}
		next(w, r.WithContext(context.WithValue(r.Context(), sessionKey, sess)))
	}
}

// admin verlangt eine Sitzung mit Admin-Rolle.
func (s *Server) admin(next http.HandlerFunc) http.HandlerFunc {
	return s.authed(func(w http.ResponseWriter, r *http.Request) {
		if !mustSession(r).User.IsAdmin() {
			writeError(w, http.StatusForbidden, codeForbidden, "Dafür fehlen dir die Rechte.")
			return
		}
		next(w, r)
	})
}

// preLogin schützt Anmeldung und Einrichtung: Rate-Limit je IP und
// Double-Submit-Token (Cookie aus GET /auth/csrf == Header X-CSRF-Token).
// Das verhindert Login-CSRF (Anmelden des Opfers mit fremdem Konto).
func (s *Server) preLogin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := s.loginLimit.allow("ip:" + clientIP(r)); !ok {
			writeRateLimited(w, wait)
			return
		}
		_, name := cookieNames(r)
		c, err := r.Cookie(name)
		if err != nil || !validToken(c.Value) || !tokenEqual(r.Header.Get("X-CSRF-Token"), c.Value) {
			writeError(w, http.StatusForbidden, codeCSRF,
				"Sicherheitsprüfung fehlgeschlagen (CSRF). Bitte Seite neu laden.")
			return
		}
		next(w, r)
	}
}

// decodeJSON liest genau ein JSON-Objekt ohne unbekannte Felder. Bei einem
// Fehler ist die Antwort schon geschrieben und false kommt zurück.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, codeUnsupportedType,
			"Bitte als JSON senden (Content-Type: application/json).")
		return false
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err = dec.Decode(v)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("mehr als ein JSON-Wert")
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, "Die Anfrage ist zu groß.")
			return false
		}
		writeError(w, http.StatusBadRequest, codeBadRequest, "Ungültige Anfrage: "+jsonProblem(err))
		return false
	}
	return true
}

// jsonProblem beschreibt einen JSON-Fehler knapp, ohne Eingaben zu spiegeln.
func jsonProblem(err error) string {
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	switch {
	case errors.Is(err, io.EOF):
		return "leerer Inhalt."
	case errors.As(err, &se):
		return "kein gültiges JSON."
	case errors.As(err, &te):
		return "falscher Typ für Feld „" + te.Field + "“."
	default:
		if msg := err.Error(); len(msg) > 18 && msg[:18] == "json: unknown fiel" {
			return "unbekanntes Feld."
		}
		return "Inhalt nicht lesbar."
	}
}
