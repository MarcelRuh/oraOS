package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"oraos/internal/lxc"
	"oraos/internal/svc"
)

func (s *Server) handleLXCUsage(w http.ResponseWriter, r *http.Request) {
	if s.LXC == nil {
		unavailable(w)
		return
	}
	items, err := s.LXC.Usage(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleLXC(w http.ResponseWriter, r *http.Request) {
	if s.LXC == nil {
		unavailable(w)
		return
	}
	if r.Method == http.MethodGet {
		list, err := s.LXC.List(r.Context())
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
		return
	}
	var q lxc.Request
	if !decodeJSON(w, r, &q) {
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(65 * time.Minute))
	out, err := s.LXC.Action(r.Context(), actorOf(r), q)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleLXCTerminal(w http.ResponseWriter, r *http.Request) {
	site := r.Header.Get("Sec-Fetch-Site")
	if r.TLS == nil || r.Header.Get("Origin") != "https://"+r.Host || (site != "" && site != "same-origin") {
		writeError(w, http.StatusForbidden, codeCSRF, "Öffne das Terminal direkt in oraOS über HTTPS.")
		return
	}
	name, _ := cookieNames(r)
	cookie, err := r.Cookie(name)
	if err != nil || s.LXC == nil {
		unavailable(w)
		return
	}
	if r.Method != "GET" || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Das Terminal braucht eine WebSocket-Verbindung.")
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	a := actorOf(r)
	target := r.PathValue("name")
	audit := func(event string) error {
		return svc.Audit(context.WithoutCancel(r.Context()), s.Store, s.log, a, "lxc.terminal", event, map[string]string{"name": target})
	}
	if audit("started") != nil {
		return
	}
	tty, err := s.LXC.Console(r.Context(), target)
	if err != nil {
		_ = audit("failed")
		return
	}
	defer audit("done")
	valid := func(ctx context.Context) bool {
		session, err := s.Auth.Authenticate(ctx, cookie.Value)
		return err == nil && session.ID == a.SessionID && session.User.IsAdmin()
	}
	serveTTY(r.Context(), c, tty, tty.Resize, valid, 10*time.Second, 15*time.Minute)
}
