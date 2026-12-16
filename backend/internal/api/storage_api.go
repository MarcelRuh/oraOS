package api

import (
	"net/http"
	"regexp"

	"oraos/internal/storage"
	"oraos/internal/store"
)

// Handler für Phase 2: Ordner, Sicherungspunkte, Zeitpläne, Scrub und
// Plattentests. Die Fachlogik (inklusive Audit) steckt in internal/storage.

var datasetNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func (s *Server) storageReady(w http.ResponseWriter) bool {
	if s.Storage == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Diese Funktion ist gerade nicht verfügbar.")
		return false
	}
	return true
}

// POST /disks/{id}/smart/test
func (s *Server) handleSmartTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind string `json:"kind"`
	}
	if !s.storageReady(w) || !decodeJSON(w, r, &req) {
		return
	}
	if req.Kind != "short" && req.Kind != "long" {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Bitte „short“ (kurz) oder „long“ (gründlich) wählen.")
		return
	}
	if err := s.Storage.SmartTest(r.Context(), actorOf(r), r.PathValue("id"), req.Kind); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// POST /pools/{name}/scrub
func (s *Server) handleStartScrub(w http.ResponseWriter, r *http.Request) {
	if !s.storageReady(w) {
		return
	}
	if err := s.Storage.StartScrub(r.Context(), actorOf(r), r.PathValue("name")); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// DELETE /pools/{name}/scrub
func (s *Server) handleStopScrub(w http.ResponseWriter, r *http.Request) {
	if !s.storageReady(w) {
		return
	}
	if err := s.Storage.StopScrub(r.Context(), actorOf(r), r.PathValue("name")); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /datasets
func (s *Server) handleDatasets(w http.ResponseWriter, r *http.Request) {
	if !s.storageReady(w) {
		return
	}
	ds, err := s.Storage.Datasets(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if ds == nil {
		ds = []storage.Dataset{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"datasets": ds})
}

// POST /datasets
func (s *Server) handleCreateDataset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Pool       string `json:"pool"`
		Name       string `json:"name"`
		QuotaBytes uint64 `json:"quotaBytes"`
	}
	if !s.storageReady(w) || !decodeJSON(w, r, &req) {
		return
	}
	if !datasetNameRe.MatchString(req.Name) {
		writeError(w, http.StatusBadRequest, "invalid_name",
			"Der Ordnername darf nur Kleinbuchstaben, Ziffern, - und _ enthalten (höchstens 64 Zeichen).")
		return
	}
	d, err := s.Storage.CreateDataset(r.Context(), actorOf(r), req.Pool, req.Name, req.QuotaBytes)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, d)
}

// PATCH /datasets/{name...}
func (s *Server) handleUpdateDataset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		QuotaBytes *uint64 `json:"quotaBytes"`
	}
	if !s.storageReady(w) || !decodeJSON(w, r, &req) {
		return
	}
	name := r.PathValue("name")
	if req.QuotaBytes == nil {
		d, err := s.Storage.Dataset(r.Context(), name)
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, d)
		return
	}
	d, err := s.Storage.SetQuota(r.Context(), actorOf(r), name, *req.QuotaBytes)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// GET /snapshots?dataset=
func (s *Server) handleSnapshots(w http.ResponseWriter, r *http.Request) {
	if !s.storageReady(w) {
		return
	}
	snaps, err := s.Storage.Snapshots(r.Context(), r.URL.Query().Get("dataset"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if snaps == nil {
		snaps = []storage.Snapshot{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": snaps})
}

var snapLabelRe = regexp.MustCompile(`^[a-z0-9-]{0,40}$`)

// POST /snapshots
func (s *Server) handleCreateSnapshot(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dataset string `json:"dataset"`
		Label   string `json:"label"`
	}
	if !s.storageReady(w) || !decodeJSON(w, r, &req) {
		return
	}
	if !snapLabelRe.MatchString(req.Label) {
		writeError(w, http.StatusBadRequest, "invalid_label",
			"Die Bezeichnung darf nur Kleinbuchstaben, Ziffern und - enthalten (höchstens 40 Zeichen).")
		return
	}
	snap, err := s.Storage.CreateSnapshot(r.Context(), actorOf(r), req.Dataset, req.Label)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, snap)
}

// GET /snapshot-policies
func (s *Server) handlePolicies(w http.ResponseWriter, r *http.Request) {
	if !s.storageReady(w) {
		return
	}
	ps, err := s.Storage.Policies(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if ps == nil {
		ps = []store.SnapshotPolicy{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"policies": ps})
}

// PUT /snapshot-policies
func (s *Server) handleSetPolicy(w http.ResponseWriter, r *http.Request) {
	var p store.SnapshotPolicy
	if !s.storageReady(w) || !decodeJSON(w, r, &p) {
		return
	}
	out, err := s.Storage.SetPolicy(r.Context(), actorOf(r), p)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /schedules
func (s *Server) handleSchedules(w http.ResponseWriter, r *http.Request) {
	if !s.storageReady(w) {
		return
	}
	writeJSON(w, http.StatusOK, s.Storage.Schedules(r.Context()))
}

// PUT /schedules – lastScrubAt/lastSmartAt sind nur lesbar und werden ignoriert.
func (s *Server) handleSetSchedules(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ScrubEnabled *bool  `json:"scrubEnabled"`
		SmartEnabled *bool  `json:"smartEnabled"`
		LastScrubAt  string `json:"lastScrubAt"`
		LastSmartAt  string `json:"lastSmartAt"`
	}
	if !s.storageReady(w) || !decodeJSON(w, r, &req) {
		return
	}
	if req.ScrubEnabled == nil || req.SmartEnabled == nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, "scrubEnabled und smartEnabled fehlen.")
		return
	}
	out, err := s.Storage.SetSchedules(r.Context(), actorOf(r), *req.ScrubEnabled, *req.SmartEnabled)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
