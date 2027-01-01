package api

import (
	"net/http"

	"oraos/internal/apps"
	"oraos/internal/store"
)

// Handler für den App-Store (Phase 4). Die Fachlogik – Katalog, Prüfung der
// Compose-Dateien, Ports, Aufträge und Audit – steckt in internal/apps.

// maxCustomBody begrenzt POST /apps/custom und PUT /apps/{id}/compose (Compose-Datei bis 64 KiB, als
// JSON-Zeichenkette maskiert mitunter deutlich länger).
const maxCustomBody = 256 << 10

func (s *Server) appsReady(w http.ResponseWriter) bool {
	if s.Apps == nil {
		unavailable(w)
		return false
	}
	return true
}

// jobAccepted beantwortet einen gestarteten Auftrag mit 202 (wie
// POST /plans/{id}/execute): {jobId, job} und Location auf /jobs/{id}.
func (s *Server) jobAccepted(w http.ResponseWriter, r *http.Request) func(store.Job, error) {
	return func(job store.Job, err error) {
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
		writeJSON(w, http.StatusAccepted, executeResponse{JobID: job.ID, Job: s.jobFor(r, job)})
	}
}

// GET /apps/catalog
func (s *Server) handleAppCatalog(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	list, err := s.Apps.Catalog(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": list, "updates": s.Apps.UpdatesStatus(r.Context())})
}

// POST /apps/updates/check – fragt die Registries der Hersteller nach neuen
// Images (läuft im Hintergrund, Ergebnis kommt per Ereignis apps.updates).
func (s *Server) handleCheckAppUpdates(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	if err := s.Apps.StartUpdateCheck(r.Context(), actorOf(r)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.Apps.UpdatesStatus(r.Context()))
}

type appAutoUpdateRequest struct {
	Enabled bool `json:"enabled"`
}

// PUT /apps/{id}/autoupdate – App bei neuen Images automatisch aktualisieren.
func (s *Server) handleAppAutoUpdate(w http.ResponseWriter, r *http.Request) {
	var in appAutoUpdateRequest
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	if err := s.Apps.SetAutoUpdate(r.Context(), actorOf(r), r.PathValue("id"), in.Enabled); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": in.Enabled})
}

// GET /apps/catalog/{id}/icon – SVG oder PNG aus dem eingebauten Katalog. Die
// strenge CSP und nosniff verhindern, dass Skripte im Bild ausgeführt würden
// (der Katalogtest schließt <script> zusätzlich aus).
func (s *Server) handleAppIcon(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	data, ct, err := s.Apps.Icon(r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// GET /apps/{id}/icon – Original-Bild einer eigenen App (bei der Installation
// aus x-casaos.icon/x-oraos.icon geladen). Auch hier verhindern sandbox-CSP
// und nosniff, dass ein SVG Skripte ausführt oder als HTML gedeutet wird.
func (s *Server) handleInstalledAppIcon(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	data, ct, err := s.Apps.AppIcon(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// GET /apps
func (s *Server) handleApps(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	list, err := s.Apps.List(r.Context(), r.Host)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": list, "updates": s.Apps.UpdatesStatus(r.Context())})
}

// GET /apps/metrics/usage – aktueller Verbrauch aller installierten Apps.
func (s *Server) handleAppsUsage(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	items, err := s.Apps.Usage(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// GET /apps/{id}
func (s *Server) handleApp(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	a, err := s.Apps.Get(r.Context(), r.PathValue("id"), r.Host)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// POST /apps
func (s *Server) handleInstallApp(w http.ResponseWriter, r *http.Request) {
	var in apps.InstallInput
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	s.jobAccepted(w, r)(s.Apps.Install(r.Context(), actorOf(r), in))
}

// POST /apps/custom
func (s *Server) handleInstallCustom(w http.ResponseWriter, r *http.Request) {
	var in apps.CustomInput
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	s.jobAccepted(w, r)(s.Apps.InstallCustom(r.Context(), actorOf(r), in))
}

// GET /apps/{id}/config – Compose-Datei, .env, Ports und Einstellungen zum
// Bearbeiten. Enthält Geheimnisse aus der .env, deshalb nicht zwischenspeichern.
func (s *Server) handleAppConfig(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	cfg, err := s.Apps.Config(r.Context(), actorOf(r), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleAppPermissions(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	options, err := s.Apps.PermissionOptions(r.Context(), actorOf(r), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, options)
}

func (s *Server) handleSetAppPermissions(w http.ResponseWriter, r *http.Request) {
	var in apps.PermissionInput
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	s.jobAccepted(w, r)(s.Apps.SetPermissions(r.Context(), actorOf(r), r.PathValue("id"), in))
}

// PUT /apps/{id}/compose
func (s *Server) handleEditCompose(w http.ResponseWriter, r *http.Request) {
	var in apps.ComposeInput
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	s.jobAccepted(w, r)(s.Apps.EditCompose(r.Context(), actorOf(r), r.PathValue("id"), in))
}

// PUT /apps/{id}/settings
func (s *Server) handleEditSettings(w http.ResponseWriter, r *http.Request) {
	var in apps.SettingsInput
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	s.jobAccepted(w, r)(s.Apps.EditSettings(r.Context(), actorOf(r), r.PathValue("id"), in))
}

type appActionRequest struct {
	Action string `json:"action"`
}

// POST /apps/{id}/actions
func (s *Server) handleAppAction(w http.ResponseWriter, r *http.Request) {
	var in appActionRequest
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	s.jobAccepted(w, r)(s.Apps.Action(r.Context(), actorOf(r), r.PathValue("id"), in.Action))
}

// DELETE /apps/{id} – Daten bleiben erhalten (Dataset appdata/<id> im Pool bzw. /DATA/AppData/<id> auf der Systemplatte).
func (s *Server) handleRemoveApp(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	s.jobAccepted(w, r)(s.Apps.Remove(r.Context(), actorOf(r), r.PathValue("id")))
}

// GET /apps/{id}/diagnosis
func (s *Server) handleAppDiagnosis(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	d, err := s.Apps.Diagnosis(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, d)
}

// GET /apps/{id}/logs?lines=
func (s *Server) handleAppLogs(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	n, ok := queryInt(r, "lines", 200)
	if !ok || n < 1 || n > 2000 {
		writeError(w, http.StatusBadRequest, codeBadRequest, "lines muss zwischen 1 und 2000 liegen.")
		return
	}
	lines, err := s.Apps.Logs(r.Context(), r.PathValue("id"), int(n))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
}
