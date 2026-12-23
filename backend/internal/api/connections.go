package api

import (
	"context"
	"net/http"
	"strconv"

	"oraos/internal/external"
	"oraos/internal/gateway"
	"oraos/internal/svc"
)

func (s *Server) handleExternalStorage(w http.ResponseWriter, r *http.Request) {
	if s.External == nil {
		unavailable(w)
		return
	}
	if r.Method != http.MethodPost {
		v, err := s.External.List(r.Context())
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
		return
	}
	var in struct {
		Action string         `json:"action"`
		ID     string         `json:"id"`
		Input  external.Input `json:"input"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	err := s.External.Change(r.Context(), in.Action, in.ID, in.Input)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	// Keine Zugangsdaten oder privaten Pfade ins Protokoll übernehmen.
	detail := map[string]string{"id": in.ID}
	if in.Action == "connect" {
		detail = map[string]string{"name": in.Input.Name, "kind": in.Input.Kind}
	}
	_ = svc.Audit(context.WithoutCancel(r.Context()), s.Store, s.log, actorOf(r), "external."+in.Action, "done", detail)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDomains(w http.ResponseWriter, r *http.Request) {
	if s.Gateway == nil {
		unavailable(w)
		return
	}
	if r.Method != http.MethodPost {
		v, err := s.Gateway.View(r.Context())
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
		return
	}
	var in struct {
		Action string        `json:"action"`
		Input  gateway.Input `json:"input"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	err := s.Gateway.Change(r.Context(), in.Action, in.Input)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	detail := map[string]string{"host": in.Input.Host}
	if in.Action == "save" {
		detail["mode"] = in.Input.Mode
		detail["app"] = in.Input.App
		if in.Input.App != "" {
			detail["appPort"] = strconv.Itoa(in.Input.AppPort)
		}
	}
	_ = svc.Audit(context.WithoutCancel(r.Context()), s.Store, s.log, actorOf(r), "gateway."+in.Action, "done", detail)
	w.WriteHeader(http.StatusNoContent)
}
