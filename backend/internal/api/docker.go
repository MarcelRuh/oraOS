package api

import (
	"net/http"
	"time"

	"oraos/internal/apps"
	"oraos/internal/sysexec"
	"oraos/internal/vms"
)

// registerDocker meldet die Routen der Docker-Verwaltung, der Grenzen für
// CPU und Arbeitsspeicher und der Gesundheitsprüfung an. Alles nur für
// Administratoren.
func (s *Server) registerDocker() {
	s.handle("GET /api/v1/docker", s.admin(s.handleDocker))
	s.handle("POST /api/v1/docker/preview", s.admin(s.limited(s.planLimit, s.handleDockerPreview)))
	s.handle("POST /api/v1/docker/action", s.admin(s.limited(s.execLimit, s.handleDockerAction)))
	s.handle("GET /api/v1/docker/containers/{id}/logs", s.admin(s.handleDockerLogs))
	s.handle("PUT /api/v1/apps/{id}/limits", s.admin(s.limited(s.writeLimit, s.handleAppLimits)))
	s.handle("PUT /api/v1/apps/{id}/health", s.admin(s.limited(s.writeLimit, s.handleAppHealth)))
	s.handle("PUT /api/v1/vms/{id}/limits", s.admin(s.limited(s.writeLimit, s.handleVMLimits)))
}

func (s *Server) handleDocker(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	v, err := s.Apps.Docker(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleDockerPreview(w http.ResponseWriter, r *http.Request) {
	var in apps.DockerRequest
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	v, err := s.Apps.PreviewDocker(r.Context(), actorOf(r), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleDockerAction(w http.ResponseWriter, r *http.Request) {
	var in apps.DockerRequest
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	// Ein Container darf sich beim Anhalten Zeit lassen.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Now().Add(6 * time.Minute))
	if err := s.Apps.DockerAction(r.Context(), actorOf(r), in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /docker/containers/{id}/logs?lines=
func (s *Server) handleDockerLogs(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	n, ok := queryInt(r, "lines", 200)
	if !ok || n < 1 || n > sysexec.MaxContainerLogLines {
		writeError(w, http.StatusBadRequest, codeBadRequest, "lines muss zwischen 1 und 1000 liegen.")
		return
	}
	lines, err := s.Apps.DockerLogs(r.Context(), r.PathValue("id"), int(n))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
}

func (s *Server) handleAppLimits(w http.ResponseWriter, r *http.Request) {
	var in apps.Limits
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	s.jobAccepted(w, r)(s.Apps.SetLimits(r.Context(), actorOf(r), r.PathValue("id"), in))
}

func (s *Server) handleAppHealth(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	if err := s.Apps.SetHealth(r.Context(), actorOf(r), r.PathValue("id"), in.Enabled); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": in.Enabled})
}

func (s *Server) handleVMLimits(w http.ResponseWriter, r *http.Request) {
	if s.VMs == nil {
		unavailable(w)
		return
	}
	var in vms.Limits
	if !decodeJSON(w, r, &in) {
		return
	}
	v, err := s.VMs.SetLimits(r.Context(), actorOf(r), r.PathValue("id"), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
