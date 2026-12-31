package api

import (
	"encoding/json"
	"net/http"

	"oraos/internal/apps"
	"oraos/internal/files"
	"oraos/internal/store"
)

// Nichts aus der Installation selbst wird für die Wiederholung im
// Auftragsverlauf abgelegt. Nach Dienstneustart gibt es keinen Knopf mehr.
func (s *Server) jobFor(r *http.Request, j store.Job) jobDTO {
	out := toJob(j)
	if j.Kind == files.JobCopy {
		if j.State == store.JobDone || j.State == store.JobFailed {
			out.Message = "" // Etwaige Rückfragen sind bereits erledigt.
		}
		out.Result = s.Files.CopyJobView(j, mustSession(r).UserID, r.PathValue("id") != "")
	}
	if s.Apps != nil && j.Kind == apps.JobInstall && j.State == "failed" {
		if until := s.Apps.RetryUntil(j.ID, mustSession(r).UserID); until > 0 {
			var result map[string]json.RawMessage
			if json.Unmarshal(j.Result, &result) == nil && result != nil {
				result["retryUntil"], _ = json.Marshal(until)
				out.Result, _ = json.Marshal(result)
			}
		}
	}
	return out
}

func (s *Server) handleCancelInstall(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	if err := s.Apps.CancelInstall(actorOf(r), r.PathValue("id")); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) handleRetryInstall(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	s.jobAccepted(w, r)(s.Apps.RetryInstall(r.Context(), actorOf(r), r.PathValue("id")))
}
