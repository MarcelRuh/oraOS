package api

import (
	"net/http"
	"strings"

	"oraos/internal/files"
)

func (s *Server) handleAnalysis(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	var input struct {
		Path       string `json:"path"`
		Duplicates bool   `json:"duplicates"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	vmCopyDeadline(w)
	data, err := s.Files.Analyze(r.Context(), input.Path, input.Duplicates)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}
func (s *Server) handleFolderSettings(w http.ResponseWriter, r *http.Request) {
	if s.Folders == nil {
		unavailable(w)
		return
	}
	if r.Method == http.MethodPut {
		var plan files.FolderPlan
		if !decodeJSON(w, r, &plan) {
			return
		}
		if err := s.Folders.Save(r.Context(), actorOf(r), plan); err != nil {
			s.writeErr(w, r, err)
			return
		}
	}
	plan, status, err := s.Folders.View(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plan": plan, "status": status, "running": s.Folders.Running()})
}
func (s *Server) handleFolderList(w http.ResponseWriter, r *http.Request) {
	if s.Folders == nil {
		unavailable(w)
		return
	}
	items, err := s.Folders.Archives(r.Context(), r.URL.Query().Get("folder"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
func (s *Server) handleFolderRun(w http.ResponseWriter, r *http.Request) {
	if s.Folders == nil {
		unavailable(w)
		return
	}
	var input *files.FolderAction
	if strings.HasSuffix(r.URL.Path, "/restore") {
		input = &files.FolderAction{}
		if !decodeJSON(w, r, input) {
			return
		}
	}
	if err := s.Folders.Start(r.Context(), actorOf(r), input, false); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
