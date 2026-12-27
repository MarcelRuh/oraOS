package api

import (
	"net/http"
	"oraos/internal/apps"
	"oraos/internal/svc"
)

func (s *Server) handleAppPreflight(w http.ResponseWriter, r *http.Request) {
	var in apps.InstallInput
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	out, err := s.Apps.Preflight(r.Context(), actorOf(r), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
func (s *Server) handleCustomPreflight(w http.ResponseWriter, r *http.Request) {
	var in apps.CustomInput
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	out, err := s.Apps.PreflightCustom(r.Context(), actorOf(r), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
func (s *Server) handleAppCare(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Time        *string `json:"time"`
		Days        *[]int  `json:"days"`
		CPU         *int    `json:"cpu"`
		RAM         *int    `json:"ramMiB"`
		AutoRestart bool    `json:"autoRestart"`
		Rollback    *bool   `json:"rollback"`
	}
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	if in.Time == nil || in.Days == nil || in.CPU == nil || in.RAM == nil || in.Rollback == nil {
		s.writeErr(w, r, svc.Bad("missing_field", "Bitte alle Einstellungen angeben."))
		return
	}
	err := s.Apps.SetCare(r.Context(), actorOf(r), r.PathValue("id"), apps.Care{Time: *in.Time, Days: *in.Days, CPU: *in.CPU, RAM: *in.RAM, Rollback: *in.Rollback, AutoRestart: in.AutoRestart})
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) handleGetCleanup(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	enabled, err := s.Apps.CleanupEnabled(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": enabled})
}
func (s *Server) handleSetCleanup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		s.writeErr(w, r, svc.Bad("missing_field", "Bitte eine Einstellung wählen."))
		return
	}
	if err := s.Apps.SetCleanup(r.Context(), actorOf(r), *in.Enabled); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
