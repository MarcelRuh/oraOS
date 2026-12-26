package api

import (
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

// permissionsPolicy sperrt Browser-Funktionen, die die Oberfläche nie nutzt.
// Chromium unter Linux meldet für "bluetooth" eine harmlose Konsolenwarnung
// (Web Bluetooth gibt es dort nicht); die Sperre gilt trotzdem überall sonst.
const permissionsPolicy = "camera=(), microphone=(), geolocation=(), payment=(), usb=(), serial=(), " +
	"bluetooth=(), hid=(), midi=(), magnetometer=(), gyroscope=(), accelerometer=()"

// securityHeaders setzt Header, die typische Browser-Angriffe erschweren.
// Die Content-Security-Policy ist streng: nur eigene Skripte/Styles, keine
// fremden Quellen (oraOS lädt nichts aus dem Internet nach).
// HSTS fehlt bewusst: oraOS läuft oft mit selbstsigniertem Zertifikat, und
// HSTS würde dann jede Ausnahme im Browser dauerhaft unmöglich machen.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		// Fremde Seiten dürfen Antworten (z. B. Downloads, Icons) nicht
		// einbetten; die Oberfläche braucht keine Geräte-Schnittstellen.
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", permissionsPolicy)
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; "+
				"connect-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

// statusRecorder merkt sich den Statuscode für das Request-Log.
type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

// 1xx-Zwischenantworten (z. B. 103 Early Hints) beenden die Antwort nicht –
// danach folgt noch der eigentliche Status. Sie zählen deshalb nicht als
// „Antwort begonnen“. Ausnahme: 101 (Protokollwechsel, z. B. WebSocket).
func (r *statusRecorder) WriteHeader(code int) {
	if !r.wrote && (code >= 200 || code == http.StatusSwitchingProtocols) {
		r.status = code
		r.wrote = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if !r.wrote {
		r.status = http.StatusOK
		r.wrote = true
	}
	return r.ResponseWriter.Write(b)
}

// FlushError leitet ein Flush weiter (über http.ResponseController) und merkt
// sich, dass die Antwort damit begonnen hat – ein Flush sendet die Header.
func (r *statusRecorder) FlushError() error {
	if !r.wrote {
		r.status = http.StatusOK
		r.wrote = true
	}
	return http.NewResponseController(r.ResponseWriter).Flush()
}

// Unwrap erlaubt http.ResponseController den Zugriff auf den echten Writer
// (wichtig später für WebSocket-Upgrades).
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// logPath gibt nur das registrierte Muster aus. Pfade können Sitzungs-IDs,
// Namen privater Datensätze oder beliebige nicht zugeordnete Eingaben enthalten.
func logPath(r *http.Request) string {
	if _, path, ok := strings.Cut(r.Pattern, " "); ok && strings.HasPrefix(path, "/") {
		return path
	}
	return "-"
}

// requestLog schreibt pro Anfrage eine Zeile ins Log.
func (s *Server) requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.log.Debug("http",
			"method", r.Method,
			"path", logPath(r),
			"status", rec.status,
			"duration", time.Since(start).Round(time.Microsecond).String(),
		)
	})
}

// recoverer fängt Programmfehler ab, damit ein einzelner Fehler nicht den
// ganzen Dienst beendet. Der Nutzer sieht eine verständliche Meldung, die
// Details (Stacktrace) stehen im Log.
//
// Hat der Handler vor der Panic schon etwas gesendet (Header, Teile des
// Körpers oder ein Flush), wird KEIN JSON-Fehler mehr angehängt – das ergäbe
// eine scheinbar gültige, aber verfälschte Antwort. Stattdessen wird die
// Verbindung abgebrochen (http.ErrAbortHandler); der Client sieht einen
// Übertragungsfehler.
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			s.log.Error("panic im Handler", "path", logPath(r), "panic", v,
				"responseStarted", rec.wrote, "stack", string(debug.Stack()))
			if rec.wrote {
				panic(http.ErrAbortHandler)
			}
			writeError(w, http.StatusInternalServerError, "internal",
				"Da ist intern etwas schiefgelaufen. Details stehen im Systemprotokoll.")
		}()
		next.ServeHTTP(rec, r)
	})
}

// plainErrorsToJSON ersetzt die Text-Antworten von http.ServeMux bei 404
// (unbekannter Pfad) und 405 (falsche Methode) durch das JSON-Fehlerformat.
// Antworten, die schon JSON sind (von unseren Handlern), bleiben unverändert.
func plainErrorsToJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&jsonErrorWriter{ResponseWriter: w}, r)
	})
}

type jsonErrorWriter struct {
	http.ResponseWriter
	swallow bool
}

func (j *jsonErrorWriter) WriteHeader(code int) {
	if !strings.HasPrefix(j.Header().Get("Content-Type"), "application/json") {
		switch code {
		case http.StatusNotFound:
			j.swallow = true
			writeError(j.ResponseWriter, code, "not_found", "Diese Funktion gibt es nicht.")
			return
		case http.StatusMethodNotAllowed:
			j.swallow = true
			writeError(j.ResponseWriter, code, "method_not_allowed", "Diese Aktion ist hier nicht erlaubt.")
			return
		}
	}
	j.ResponseWriter.WriteHeader(code)
}

func (j *jsonErrorWriter) Write(b []byte) (int, error) {
	if j.swallow {
		return len(b), nil // Text-Körper von ServeMux verwerfen
	}
	return j.ResponseWriter.Write(b)
}

func (j *jsonErrorWriter) Unwrap() http.ResponseWriter { return j.ResponseWriter }
