package api

import (
	"net/http"

	"oraos/internal/notify"
)

// Handler für Benachrichtigungen (E-Mail, ntfy, Telegram) und den Verlauf.

func (s *Server) notifyReady(w http.ResponseWriter) bool {
	if s.Notify == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Diese Funktion ist gerade nicht verfügbar.")
		return false
	}
	return true
}

// GET /notify/channels
func (s *Server) handleChannels(w http.ResponseWriter, r *http.Request) {
	if !s.notifyReady(w) {
		return
	}
	list, err := s.Notify.Channels(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": list})
}

func (s *Server) saveChannel(w http.ResponseWriter, r *http.Request, id int64, status int) {
	var in notify.Input
	if !decodeJSON(w, r, &in) {
		return
	}
	c, err := s.Notify.Save(r.Context(), actorOf(r), id, in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, status, c)
}

// POST /notify/channels
func (s *Server) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	if s.notifyReady(w) {
		s.saveChannel(w, r, 0, http.StatusCreated)
	}
}

// PUT /notify/channels/{id}
func (s *Server) handleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	if !s.notifyReady(w) {
		return
	}
	if id, ok := pathID(w, r); ok {
		s.saveChannel(w, r, id, http.StatusOK)
	}
}

// DELETE /notify/channels/{id}
func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request) {
	if !s.notifyReady(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.Notify.Delete(r.Context(), actorOf(r), id); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /notify/channels/{id}/test
func (s *Server) handleTestChannel(w http.ResponseWriter, r *http.Request) {
	if !s.notifyReady(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.Notify.Test(r.Context(), actorOf(r), id); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /notify/log?limit=
func (s *Server) handleNotifyLog(w http.ResponseWriter, r *http.Request) {
	if !s.notifyReady(w) {
		return
	}
	limit, ok := queryInt(r, "limit", 50)
	if !ok || limit < 1 || limit > 200 {
		writeError(w, http.StatusBadRequest, codeBadRequest, "limit muss zwischen 1 und 200 liegen.")
		return
	}
	list, err := s.Notify.History(r.Context(), int(limit))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notifications": list})
}
