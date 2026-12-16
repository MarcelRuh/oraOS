package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"oraos/internal/auth"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Allgemeine Fehlercodes der API (zusätzlich zu denen aus auth und plans).
const (
	codeBadRequest      = "bad_request"
	codeNotFound        = "not_found"
	codeForbidden       = "forbidden"
	codeCSRF            = "csrf_failed"
	codeUnsupportedType = "unsupported_media_type"
	codeTooLarge        = "request_too_large"
	codeRateLimited     = "rate_limited"
	codeCanceled        = "canceled"
	codeInternal        = "internal"
)

const msgInternal = "Da ist intern etwas schiefgelaufen. Details stehen im Systemprotokoll."

// writeErr übersetzt einen Fehler aus den Fachpaketen in eine API-Antwort.
// Technische Ursachen landen nur im Log, nie in der Antwort.
func (s *Server) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var pe *plans.Error
	var ae *auth.Error
	var se *svc.Error
	switch {
	case err == nil:
		return
	case errors.As(err, &se):
		if se.Status >= 500 {
			s.log.Error("Anfrage fehlgeschlagen", "path", r.URL.Path, "code", se.Code, "err", se.Err)
		}
		writeError(w, se.Status, se.Code, se.Message)
	case errors.As(err, &pe):
		if pe.Status >= 500 {
			s.log.Error("Anfrage fehlgeschlagen", "path", r.URL.Path, "code", pe.Code, "err", pe.Err)
		}
		writeError(w, pe.Status, pe.Code, pe.Message)
	case errors.As(err, &ae):
		if ae.Status >= 500 {
			s.log.Error("Anfrage fehlgeschlagen", "path", r.URL.Path, "code", ae.Code, "err", ae.Err)
		}
		if ae.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.FormatInt(ae.RetryAfter, 10))
		}
		writeError(w, ae.Status, ae.Code, ae.Message)
	case errors.Is(err, sysexec.ErrProgramMissing):
		s.log.Error("Systemprogramm fehlt", "path", r.URL.Path, "err", err)
		writeError(w, http.StatusServiceUnavailable, "program_missing",
			"Ein benötigtes Systemprogramm ist nicht installiert. Details stehen im Systemprotokoll.")
	case errors.Is(err, sysexec.ErrZFSUnavailable):
		// Kein interner Fehler: ZFS gibt es hier nicht (z. B. im Container).
		s.log.Debug("ZFS nicht verfügbar", "path", r.URL.Path, "err", err)
		writeError(w, http.StatusServiceUnavailable, "zfs_unavailable",
			"ZFS ist auf diesem System nicht verfügbar (z. B. weil oraOS in einem Container läuft).")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, codeNotFound, "Nicht gefunden.")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		// Meist hat der Client abgebrochen; 503 statt 500, ohne Fehler-Log.
		s.log.Debug("Anfrage abgebrochen", "path", r.URL.Path, "err", err)
		writeError(w, http.StatusServiceUnavailable, codeCanceled, "Die Anfrage wurde abgebrochen oder hat zu lange gedauert.")
	default:
		s.log.Error("Anfrage fehlgeschlagen", "path", r.URL.Path, "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, msgInternal)
	}
}
