package api

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLogRoutePrivacy(t *testing.T) {
	var out bytes.Buffer
	s := &Server{log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.writeErr(w, r, errors.New("test"))
	})
	mux.HandleFunc("GET /pools/{name}", func(http.ResponseWriter, *http.Request) { panic("test") })
	h := s.recoverer(s.requestLog(mux))
	for _, path := range []string{"/jobs/privat?token=geheim", "/pools/privat", "/privat"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
	}
	logs := out.String()
	if strings.Contains(logs, "privat") || strings.Contains(logs, "geheim") {
		t.Fatal("Protokoll enthält dynamische URL-Bestandteile")
	}
	if strings.Count(logs, "/jobs/{id}") != 2 || !strings.Contains(logs, "/pools/{name}") {
		t.Fatal("Routen fehlen im Anfrage- oder Fehlerprotokoll")
	}
}
