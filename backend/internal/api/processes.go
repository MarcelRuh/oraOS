package api

import "net/http"

// GET /system/processes
func (s *Server) handleProcesses(w http.ResponseWriter, r *http.Request) {
	if s.System == nil {
		unavailable(w)
		return
	}
	items, err := s.System.Processes()
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
