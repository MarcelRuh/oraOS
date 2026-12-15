// Package api stellt die REST-API von orad bereit (Präfix /api/v1).
//
// Phase 0 enthält nur das Gerüst: Routing, einheitliches Fehlerformat,
// Sicherheits-Header, Request-Log und Panic-Schutz. Die fachlichen Endpunkte
// (Platten, Pools, …) kommen ab Phase 1 hinzu; ihre verbindliche Beschreibung
// steht in backend/api/openapi.yaml.
package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"oraos/internal/version"
)

// Server bündelt die Abhängigkeiten der HTTP-Handler.
type Server struct {
	log     *slog.Logger
	mux     *http.ServeMux
	started time.Time
}

// New erzeugt den API-Server mit allen Routen.
func New(log *slog.Logger) *Server {
	s := &Server{log: log, mux: http.NewServeMux(), started: time.Now()}
	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/version", s.handleVersion)
	// Unbekannte Pfade (404) und falsche Methoden (405) beantwortet ServeMux
	// selbst; plainErrorsToJSON wandelt diese Antworten ins JSON-Format um.
}

// Handler liefert den vollständigen HTTP-Handler inklusive Middleware.
// Reihenfolge von außen nach innen: Panic-Schutz → Log → Sicherheits-Header → Routing.
func (s *Server) Handler() http.Handler {
	return s.recoverer(s.requestLog(securityHeaders(plainErrorsToJSON(s.mux))))
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "ok",
		"uptimeSeconds": int64(time.Since(s.started).Seconds()),
	})
}

func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, version.Get())
}

// ErrorBody ist das einheitliche Fehlerformat der API.
//
//	{"error": {"code": "not_found", "message": "Für Menschen verständlicher Text"}}
//
// code ist stabil und für Programme gedacht, message für die Oberfläche.
// Technische Details gehören ins Log, nicht in message.
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail beschreibt einen Fehler.
type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, ErrorBody{Error: ErrorDetail{Code: code, Message: message}})
}
