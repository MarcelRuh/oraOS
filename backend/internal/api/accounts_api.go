package api

import (
	"net/http"
	"strconv"

	"oraos/internal/accounts"
	"oraos/internal/shares"
)

// Handler für Phase 3: Benutzer, Gruppen, eigenes Passwort und Netzlaufwerke.
// Die Fachlogik (inklusive Audit und Samba) steckt in internal/accounts und
// internal/shares.

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Ungültige Nummer.")
		return 0, false
	}
	return id, true
}

func (s *Server) accountsReady(w http.ResponseWriter) bool {
	if s.Accounts == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Diese Funktion ist gerade nicht verfügbar.")
		return false
	}
	return true
}

func (s *Server) sharesReady(w http.ResponseWriter) bool {
	if s.Shares == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Diese Funktion ist gerade nicht verfügbar.")
		return false
	}
	return true
}

// GET /users
func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	if !s.accountsReady(w) {
		return
	}
	list, err := s.Accounts.List(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": list})
}

// POST /users
func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var in accounts.CreateInput
	if !s.accountsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	acc, err := s.Accounts.Create(r.Context(), actorOf(r), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, acc)
}

// PATCH /users/{id}
func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	var in accounts.UpdateInput
	id, ok := pathID(w, r)
	if !ok || !s.accountsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	acc, err := s.Accounts.Update(r.Context(), actorOf(r), id, in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, acc)
}

// DELETE /users/{id}
func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok || !s.accountsReady(w) {
		return
	}
	if err := s.Accounts.Delete(r.Context(), actorOf(r), id); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PUT /auth/password
func (s *Server) handleOwnPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !s.accountsReady(w) || !decodeJSON(w, r, &req) {
		return
	}
	if err := s.Accounts.ChangeOwnPassword(r.Context(), actorOf(r), req.Current, req.New, s.Auth); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /groups
func (s *Server) handleGroups(w http.ResponseWriter, r *http.Request) {
	if !s.accountsReady(w) {
		return
	}
	list, err := s.Accounts.Groups(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": list})
}

// POST /groups
func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var in accounts.GroupInput
	if !s.accountsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	g, err := s.Accounts.CreateGroup(r.Context(), actorOf(r), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

// PUT /groups/{id}
func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	var in accounts.GroupInput
	id, ok := pathID(w, r)
	if !ok || !s.accountsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	g, err := s.Accounts.UpdateGroup(r.Context(), actorOf(r), id, in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

// DELETE /groups/{id}
func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok || !s.accountsReady(w) {
		return
	}
	if err := s.Accounts.DeleteGroup(r.Context(), actorOf(r), id); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /shares – Nicht-Admins sehen nur, worauf sie zugreifen dürfen.
func (s *Server) handleShares(w http.ResponseWriter, r *http.Request) {
	if !s.sharesReady(w) {
		return
	}
	list, err := s.Shares.List(r.Context(), actorOf(r))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": list})
}

// POST /shares
func (s *Server) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	var in shares.Input
	if !s.sharesReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	sh, err := s.Shares.Save(r.Context(), actorOf(r), 0, in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, sh)
}

// PUT /shares/{id}
func (s *Server) handleUpdateShare(w http.ResponseWriter, r *http.Request) {
	var in shares.Input
	id, ok := pathID(w, r)
	if !ok || !s.sharesReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	sh, err := s.Shares.Save(r.Context(), actorOf(r), id, in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sh)
}

// DELETE /shares/{id}
func (s *Server) handleDeleteShare(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok || !s.sharesReady(w) {
		return
	}
	if err := s.Shares.Delete(r.Context(), actorOf(r), id); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
