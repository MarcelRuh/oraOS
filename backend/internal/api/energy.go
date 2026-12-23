package api

import (
	"net/http"

	"oraos/internal/system"
)

func (s *Server) handleEnergy(w http.ResponseWriter, r *http.Request) {
	if s.System == nil || s.System.Energy == nil {
		unavailable(w)
		return
	}
	if r.Method == http.MethodPost {
		var input system.EnergyInput
		if !decodeJSON(w, r, &input) {
			return
		}
		if err := s.System.Energy.Change(r.Context(), actorOf(r), input); err != nil {
			s.writeErr(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	v, err := s.System.Energy.View(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
