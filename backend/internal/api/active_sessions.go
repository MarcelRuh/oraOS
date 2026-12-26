package api

import (
	"net/http"
	"oraos/internal/svc"
)

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ActiveSessions(r.Context(), mustSession(r))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list})
}

func (s *Server) revokeSession(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.RevokeSession(r.Context(), mustSession(r), r.PathValue("id")); err != nil {
		s.writeErr(w, r, err)
		return
	}
	_ = svc.Audit(r.Context(), s.Store, s.log, actorOf(r), "auth.session.revoke", "done", nil)
	w.WriteHeader(http.StatusNoContent)
}
