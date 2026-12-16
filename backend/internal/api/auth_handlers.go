package api

import (
	"net/http"

	"oraos/internal/auth"
)

// GET /auth/csrf – setzt das Vor-Anmelde-Cookie und liefert dasselbe Token
// für den Header X-CSRF-Token bei POST /auth/login und POST /setup.
func (s *Server) handleCSRF(w http.ResponseWriter, r *http.Request) {
	_, name := cookieNames(r)
	if c, err := r.Cookie(name); err == nil && validToken(c.Value) {
		writeJSON(w, http.StatusOK, map[string]string{"csrfToken": c.Value})
		return
	}
	tok, err := newToken()
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	setCookie(w, r, name, tok, preLoginTTL)
	writeJSON(w, http.StatusOK, map[string]string{"csrfToken": tok})
}

type loginRequest struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Remember bool   `json:"remember"`
}

// POST /auth/login
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	l, err := s.Auth.Login(r.Context(), req.Name, req.Password, req.Remember, clientOf(r))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if s.Accounts != nil {
		s.Accounts.AfterLogin(r.Context(), l.Session.User.Name, req.Password)
	}
	s.startSession(w, r, l, http.StatusOK)
}

// startSession setzt das Sitzungs-Cookie, verwirft das Vor-Anmelde-Cookie und
// liefert Konto und CSRF-Token der neuen Sitzung.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, l *auth.Login, status int) {
	sessName, preName := cookieNames(r)
	setCookie(w, r, sessName, l.Token, l.MaxAge)
	clearCookie(w, r, preName)
	writeJSON(w, status, toSession(l.Session))
}

// GET /setup – ob die Ersteinrichtung (erstes Admin-Konto) noch aussteht.
func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	need, err := s.Auth.NeedsSetup(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"needed": need})
}

type setupRequest struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

// POST /setup – legt mit dem Einrichtungs-Code das erste Admin-Konto an und
// meldet es gleich an.
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req setupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	l, err := s.Auth.Setup(r.Context(), req.Code, req.Name, req.Password, clientOf(r))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if s.Accounts != nil {
		// Konto auch für die Netzlaufwerke anlegen (Fehler nur im Log).
		s.Accounts.Provision(r.Context(), l.Session.User.Name, req.Password)
	}
	s.startSession(w, r, l, http.StatusCreated)
}

// GET /auth/session – das eigene Konto und das CSRF-Token (z. B. nach Neuladen).
func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, toSession(mustSession(r)))
}

// POST /auth/logout
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.Auth.Logout(r.Context(), mustSession(r)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	name, _ := cookieNames(r)
	clearCookie(w, r, name)
	w.WriteHeader(http.StatusNoContent)
}
