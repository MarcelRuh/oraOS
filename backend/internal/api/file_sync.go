package api

import (
	"net/http"
	"oraos/internal/files"
	"path"
)

func (s *Server) handleFileSync(w http.ResponseWriter, r *http.Request) {
	if s.FileSync == nil {
		unavailable(w)
		return
	}
	var err error
	switch r.Method {
	case http.MethodPut:
		var plan files.SyncPlan
		if !decodeJSON(w, r, &plan) {
			return
		}
		err = s.FileSync.Save(r.Context(), actorOf(r), plan)
	case http.MethodPost:
		var req struct {
			Revision string `json:"revision"`
			Token    string `json:"token"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		err = s.FileSync.Action(r.Context(), actorOf(r), path.Base(r.URL.Path), req.Revision, req.Token)
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	v, err := s.FileSync.View(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
