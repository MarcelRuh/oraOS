package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"oraos/internal/vms"
)

func (s *Server) handleVMs(w http.ResponseWriter, r *http.Request) {
	if s.VMs == nil {
		unavailable(w)
		return
	}
	list, err := s.VMs.List(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleVMCreate(w http.ResponseWriter, r *http.Request) {
	if s.VMs == nil {
		unavailable(w)
		return
	}
	var input vms.Config
	if !decodeJSON(w, r, &input) {
		return
	}
	// Zeit für den ISO-Download (bis zwei Stunden) und die Plattenreservierung.
	rc := http.NewResponseController(w)
	// Der JSON-Body ist gelesen. Bei HTTP/1.1 darf die allgemeine
	// Lesefrist jetzt nicht mehr den laufenden Download beenden.
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Now().Add(vms.CreateTimeout))
	v, err := s.VMs.Create(r.Context(), actorOf(r), input)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) handleVMEdit(w http.ResponseWriter, r *http.Request) {
	if s.VMs == nil {
		unavailable(w)
		return
	}
	var input vms.Edit
	if !decodeJSON(w, r, &input) {
		return
	}
	vmCopyDeadline(w)
	v, err := s.VMs.Edit(r.Context(), actorOf(r), r.PathValue("id"), input)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// POST /vms/{id}/clone
func (s *Server) handleVMClone(w http.ResponseWriter, r *http.Request) {
	if s.VMs == nil {
		unavailable(w)
		return
	}
	var req struct {
		Name    string `json:"name"`
		Storage string `json:"storage"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	vmCopyDeadline(w)
	v, err := s.VMs.CloneTo(r.Context(), actorOf(r), r.PathValue("id"), req.Name, req.Storage)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) handleVMSnapshots(w http.ResponseWriter, r *http.Request) {
	if s.VMs == nil {
		unavailable(w)
		return
	}
	items, err := s.VMs.Snapshots(r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleVMSnapshotCreate(w http.ResponseWriter, r *http.Request) {
	if s.VMs == nil {
		unavailable(w)
		return
	}
	var input struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	vmCopyDeadline(w)
	item, err := s.VMs.CreateSnapshot(r.Context(), actorOf(r), r.PathValue("id"), input.Name)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleVMPreview(w http.ResponseWriter, r *http.Request) {
	if s.VMs == nil {
		unavailable(w)
		return
	}
	var req struct {
		Action     string `json:"action"`
		SnapshotID string `json:"snapshotId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p, err := s.VMs.PreviewAction(r.Context(), actorOf(r), r.PathValue("id"), vms.Request{Action: req.Action, SnapshotID: req.SnapshotID})
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleVMAction(w http.ResponseWriter, r *http.Request) {
	if s.VMs == nil {
		unavailable(w)
		return
	}
	var req vms.Request
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Action == "snapshot-restore" {
		vmCopyDeadline(w)
	}
	if err := s.VMs.Action(r.Context(), actorOf(r), r.PathValue("id"), req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Die VNC-Verbindung gewährt Tastatur- und Mauszugriff. Auch der WebSocket
// darf nur aus der eigenen Oberfläche und mit aktiver Admin-Sitzung kommen.
func (s *Server) handleVMConsole(w http.ResponseWriter, r *http.Request) {
	scheme := "https://"
	if r.TLS == nil {
		scheme = "http://"
	}
	site := r.Header.Get("Sec-Fetch-Site")
	if r.Header.Get("Origin") != scheme+r.Host || (site != "" && site != "same-origin") {
		writeError(w, http.StatusForbidden, codeCSRF, "Öffne die Konsole direkt in oraOS.")
		return
	}
	if s.VMs == nil {
		unavailable(w)
		return
	}
	if r.Method != "GET" || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Die Konsole braucht eine WebSocket-Verbindung.")
		return
	}
	sess := mustSession(r)
	name, _ := cookieNames(r)
	cookie, err := r.Cookie(name)
	if err != nil {
		unavailable(w)
		return
	}
	peer, err := s.VMs.Console(r.Context(), actorOf(r), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	defer peer.Close()
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"binary"}})
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	client := websocket.NetConn(ctx, c, websocket.MessageBinary)
	c.SetReadLimit(8 << 20)
	go func() { defer cancel(); _, _ = io.Copy(client, peer) }()
	go func() { defer cancel(); _, _ = io.Copy(peer, client) }()
	check := time.NewTicker(10 * time.Second)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-check.C:
			current, err := s.Auth.CheckSession(ctx, cookie.Value)
			if err != nil || current.ID != sess.ID || !current.User.IsAdmin() {
				return
			}
			pctx, stop := context.WithTimeout(ctx, 5*time.Second)
			err = c.Ping(pctx)
			stop()
			if err != nil {
				return
			}
		}
	}
}
