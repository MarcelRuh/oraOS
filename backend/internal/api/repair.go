package api

import "net/http"

func (s *Server) handleRepair(w http.ResponseWriter, r *http.Request) {
	if s.System == nil {
		unavailable(w)
		return
	}
	var input struct {
		Service string `json:"service"`
		Confirm string `json:"confirm"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if err := s.System.Repair(r.Context(), actorOf(r), input.Service, input.Confirm); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
