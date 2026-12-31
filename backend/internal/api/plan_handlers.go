package api

import (
	"errors"
	"net/http"
	"strconv"

	"oraos/internal/plans"
	"oraos/internal/store"
)

// Ablauf jeder verändernden Platten-/Pool-Aktion (Regel 2):
//  1. POST /plans           → Trockenlauf: Vorschau mit allen Befehlen, nichts passiert
//  2. POST /plans/{id}/execute mit {"confirm": "<Pool-Name bzw. Seriennummer>"}
//     → 202 mit Auftrag; der Plan prüft Seriennummer und Größe erneut (Regel 4)
//  3. GET /jobs/{id}        → Fortschritt und Ergebnis
// Jeder Schritt landet im Audit-Log.

type createPlanRequest struct {
	RaidCreate       *plans.RaidCreateParams  `json:"raidCreate,omitempty"`
	DiskCreate       *plans.DiskCreateParams  `json:"diskCreate,omitempty"`
	Action           string                   `json:"action"`
	Pool             *plans.PoolCreateParams  `json:"pool,omitempty"`
	PoolDestroy      *plans.PoolTargetParams  `json:"poolDestroy,omitempty"`
	PoolReplace      *plans.PoolReplaceParams `json:"poolReplace,omitempty"`
	PoolExpand       *plans.PoolExpandParams  `json:"poolExpand,omitempty"`
	DatasetDestroy   *plans.NameParams        `json:"datasetDestroy,omitempty"`
	SnapshotRollback *plans.NameParams        `json:"snapshotRollback,omitempty"`
	SnapshotDestroy  *plans.NameParams        `json:"snapshotDestroy,omitempty"`
	AppRemove        *plans.AppRemoveParams   `json:"appRemove,omitempty"`
}

// missingField meldet ein fehlendes Parameter-Objekt verständlich.
func missingField(w http.ResponseWriter, field string) {
	writeError(w, http.StatusBadRequest, codeBadRequest, "Angaben zur Aktion fehlen (Feld „"+field+"“).")
}

func (s *Server) handleSingle(back bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Plans == nil {
			writeError(w, http.StatusServiceUnavailable, "unavailable", "Speicherverwaltung nicht verfügbar.")
			return
		}
		if r.Method == http.MethodPost {
			var req struct {
				ByID    string `json:"byId"`
				Confirm string `json:"confirm"`
			}
			if !decodeJSON(w, r, &req) {
				return
			}
			if err := s.Plans.ScheduleSingle(r.Context(), actorOf(r), req.ByID, req.Confirm, back); err != nil {
				s.writeErr(w, r, err)
				return
			}
		}
		view, err := s.Plans.Single.Status()
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	}
}

func (s *Server) handleRaid(w http.ResponseWriter, r *http.Request) {
	if s.Plans == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Speicherverwaltung nicht verfügbar.")
		return
	}
	v, err := s.Plans.RAID.Status()
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// POST /plans
func (s *Server) handleCreatePlan(w http.ResponseWriter, r *http.Request) {
	var req createPlanRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	var (
		p   *plans.Preview
		err error
	)
	switch req.Action {
	case plans.ActionRaidCreate:
		if req.RaidCreate == nil {
			missingField(w, "raidCreate")
			return
		}
		p, err = s.Plans.PreviewRaidCreate(r.Context(), actorOf(r), *req.RaidCreate)
	case plans.ActionDiskCreate:
		if req.DiskCreate == nil {
			missingField(w, "diskCreate")
			return
		}
		p, err = s.Plans.PreviewDiskCreate(r.Context(), actorOf(r), *req.DiskCreate)
	case plans.ActionPoolCreate:
		if req.Pool == nil {
			writeError(w, http.StatusBadRequest, codeBadRequest, "Angaben zum Pool fehlen (Feld „pool“).")
			return
		}
		p, err = s.Plans.PreviewPoolCreate(r.Context(), actorOf(r), *req.Pool)
	case plans.ActionPoolDestroy:
		if req.PoolDestroy == nil {
			missingField(w, "poolDestroy")
			return
		}
		p, err = s.Plans.PreviewPoolDestroy(r.Context(), actorOf(r), *req.PoolDestroy)
	case plans.ActionPoolReplace:
		if req.PoolReplace == nil {
			missingField(w, "poolReplace")
			return
		}
		p, err = s.Plans.PreviewPoolReplace(r.Context(), actorOf(r), *req.PoolReplace)
	case plans.ActionPoolExpand:
		if req.PoolExpand == nil {
			missingField(w, "poolExpand")
			return
		}
		p, err = s.Plans.PreviewPoolExpand(r.Context(), actorOf(r), *req.PoolExpand)
	case plans.ActionDatasetDestroy:
		if req.DatasetDestroy == nil {
			missingField(w, "datasetDestroy")
			return
		}
		p, err = s.Plans.PreviewDatasetDestroy(r.Context(), actorOf(r), *req.DatasetDestroy)
	case plans.ActionSnapshotRollback:
		if req.SnapshotRollback == nil {
			missingField(w, "snapshotRollback")
			return
		}
		p, err = s.Plans.PreviewSnapshotRollback(r.Context(), actorOf(r), *req.SnapshotRollback)
	case plans.ActionSnapshotDestroy:
		if req.SnapshotDestroy == nil {
			missingField(w, "snapshotDestroy")
			return
		}
		p, err = s.Plans.PreviewSnapshotDestroy(r.Context(), actorOf(r), *req.SnapshotDestroy)
	case plans.ActionAppRemove:
		if req.AppRemove == nil {
			missingField(w, "appRemove")
			return
		}
		p, err = s.Plans.PreviewAppRemove(r.Context(), actorOf(r), *req.AppRemove)
	default:
		writeError(w, http.StatusBadRequest, "unknown_action", "Unbekannte Aktion.")
		return
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/plans/"+p.ID)
	writeJSON(w, http.StatusCreated, p)
}

// GET /plans/{id}
func (s *Server) handleGetPlan(w http.ResponseWriter, r *http.Request) {
	p, err := s.Plans.Get(r.Context(), actorOf(r), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// DELETE /plans/{id} – Plan verwerfen (nur solange er noch nicht läuft).
func (s *Server) handleCancelPlan(w http.ResponseWriter, r *http.Request) {
	if err := s.Plans.Cancel(r.Context(), actorOf(r), r.PathValue("id")); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type executeRequest struct {
	Confirm string `json:"confirm"`
}

type executeResponse struct {
	JobID string `json:"jobId"`
	Job   jobDTO `json:"job"`
}

// POST /plans/{id}/execute
func (s *Server) handleExecutePlan(w http.ResponseWriter, r *http.Request) {
	var req executeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	job, err := s.Plans.Execute(r.Context(), actorOf(r), r.PathValue("id"), req.Confirm)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
	writeJSON(w, http.StatusAccepted, executeResponse{JobID: job.ID, Job: s.jobFor(r, job)})
}

// queryInt liest einen ganzzahligen Query-Parameter (leer = def).
func queryInt(r *http.Request, name string, def int64) (int64, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil && n >= 0
}

// GET /jobs?limit=
func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	limit, ok := queryInt(r, "limit", 50)
	if !ok || limit > 200 {
		writeError(w, http.StatusBadRequest, codeBadRequest, "limit muss zwischen 1 und 200 liegen.")
		return
	}
	jobs, err := s.Store.JobSummaries(r.Context(), int(limit), r.URL.Query().Get("includeActive") == "true", mustSession(r).UserID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	out := make([]jobDTO, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, s.jobFor(r, j))
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out})
}

// GET /jobs/{id}
func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	j, err := s.Store.VisibleJob(r.Context(), r.PathValue("id"), mustSession(r).UserID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "job_not_found", "Diesen Auftrag gibt es nicht.")
		return
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.jobFor(r, j))
}

// GET /audit?beforeId=&limit= – neueste zuerst; nextBeforeId blättert weiter.
func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	before, ok1 := queryInt(r, "beforeId", 0)
	limit, ok2 := queryInt(r, "limit", 100)
	if !ok1 || !ok2 || limit > 500 {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Ungültige Parameter (beforeId ≥ 0, limit 1–500).")
		return
	}
	entries, err := s.Store.AuditList(r.Context(), before, int(limit))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	out := make([]auditDTO, 0, len(entries))
	for _, e := range entries {
		out = append(out, toAudit(e))
	}
	resp := map[string]any{"entries": out}
	if n := len(entries); n > 0 && entries[n-1].ID > 1 {
		resp["nextBeforeId"] = entries[n-1].ID
	}
	writeJSON(w, http.StatusOK, resp)
}

// GET /audit/verify – prüft die Hash-Kette des Audit-Logs.
func (s *Server) handleAuditVerify(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.VerifyAudit(r.Context())
	if errors.Is(err, store.ErrAuditChain) {
		s.log.Error("Audit-Kette beschädigt", "err", err)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "entries": n, "message": err.Error()})
		return
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "entries": n})
}
