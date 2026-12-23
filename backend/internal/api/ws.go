package api

import (
	"context"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// GET /ws – Ereignisse live. Nur mit gültiger Sitzung; der Browser muss von
// derselben Adresse kommen (Origin == Host, Sec-Fetch-Site same-origin).
// Die Sitzung wird regelmäßig erneut geprüft: Nach Abmelden oder Ablauf
// endet die Verbindung.
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	if s.Hub == nil {
		unavailable(w)
		return
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		writeError(w, http.StatusForbidden, codeCSRF, "Anfrage von fremder Seite abgelehnt.")
		return
	}
	sess := mustSession(r)
	name, _ := cookieNames(r)
	cookie, _ := r.Cookie(name)
	// Lange Verbindung: Fristen des HTTP-Servers aufheben.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	c, err := websocket.Accept(w, r, nil) // prüft Origin gegen Host
	if err != nil {
		s.log.Info("WebSocket abgelehnt", "err", err)
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(4096)
	ctx := c.CloseRead(context.Background())

	msgs, cancel := s.Hub.Subscribe(sess.User.IsAdmin())
	defer cancel()

	if s.Sampler != nil {
		if err := writeWS(ctx, c, wsMessage{Type: "stats", Data: s.Sampler.Latest()}); err != nil {
			return
		}
	}
	sessionValid := func() bool {
		if cookie != nil {
			current, err := s.Auth.Authenticate(ctx, cookie.Value)
			if err == nil && current.ID == sess.ID && current.User.IsAdmin() == sess.User.IsAdmin() {
				return true
			}
		}
		_ = c.Close(websocket.StatusPolicyViolation, "Sitzung abgelaufen")
		return false
	}
	check := time.NewTicker(30 * time.Second)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-msgs:
			// Nach Abmeldung oder Rechteentzug dürfen bis zum nächsten Ping
			// keine weiteren Verwaltungsmeldungen verschickt werden.
			if m.AdminOnly() && !sessionValid() {
				return
			}
			if err := writeWS(ctx, c, m); err != nil {
				return
			}
		case <-check.C:
			if !sessionValid() {
				return
			}
			pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
			err := c.Ping(pctx)
			pcancel()
			if err != nil {
				return
			}
		}
	}
}

type wsMessage struct {
	Type string `json:"type"`
	Data any    `json:"data,omitempty"`
}

func writeWS(ctx context.Context, c *websocket.Conn, v any) error {
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return wsjson.Write(wctx, c, v)
}
