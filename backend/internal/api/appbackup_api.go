package api

import (
	"context"
	"net/http"

	"oraos/internal/apps"
	"oraos/internal/backup"
	"oraos/internal/backupdest"
	"oraos/internal/notify"
	"oraos/internal/svc"
)

// Handler für Sicherungen von Apps (einzeln, nach Zeitplan, Wiederherstellen).

func (s *Server) backupReady(w http.ResponseWriter) bool {
	if s.Apps == nil || s.AppBackups == nil {
		unavailable(w)
		return false
	}
	return true
}

type appBackupRequest struct {
	Folder string `json:"folder"`
	Stop   bool   `json:"stop"`
}

type backupFileRequest struct {
	Folder string `json:"folder"`
	File   string `json:"file"`
}

type webhookTestRequest struct {
	Webhook string `json:"webhook"`
}

// folderOr nimmt den angegebenen Ordner oder den aus dem Zeitplan.
func (s *Server) folderOr(r *http.Request, folder string) (string, error) {
	if folder != "" {
		return folder, nil
	}
	v, err := s.AppBackups.Get(r.Context())
	if err != nil {
		return "", err
	}
	return v.Folder, nil
}

// GET /backup-targets
func (s *Server) handleBackupTargets(w http.ResponseWriter, r *http.Request) {
	targets, err := backupdest.List()
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": targets})
}

// GET /app-backups?folder=
func (s *Server) handleListAppBackups(w http.ResponseWriter, r *http.Request) {
	if !s.backupReady(w) {
		return
	}
	folder, err := s.folderOr(r, r.URL.Query().Get("folder"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if folder == "" {
		writeJSON(w, http.StatusOK, map[string]any{"folder": "", "backups": []apps.BackupInfo{}})
		return
	}
	dir, err := s.Apps.BackupFolder(r.Context(), folder, false)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	list, err := s.Apps.ListBackups(r.Context(), dir)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if list == nil {
		list = []apps.BackupInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"folder": folder, "backups": list})
}

// POST /apps/{id}/backup – sichert sofort (wartet, bis die Sicherung fertig ist).
func (s *Server) handleBackupApp(w http.ResponseWriter, r *http.Request) {
	var in appBackupRequest
	if !s.backupReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	folder, err := s.folderOr(r, in.Folder)
	if err == nil {
		var dir string
		if dir, err = s.Apps.BackupFolder(r.Context(), folder, true); err == nil {
			// Ein geschlossenes Browserfenster bricht die Sicherung nicht ab.
			var res apps.BackupResult
			ctx := context.WithoutCancel(r.Context())
			res, err = s.Apps.BackupApp(ctx, actorOf(r), r.PathValue("id"), dir, in.Stop)
			if s.Notify != nil {
				notify.ManualBackup(ctx, s.Notify.Notify, "App-Sicherung", err)
			}
			if err == nil {
				s.Store.RecordBackup(ctx, "app", folder, false)
				writeJSON(w, http.StatusOK, res)
				return
			}
		}
	}
	s.writeErr(w, r, err)
}

// POST /app-backups/restore
func (s *Server) handleRestoreAppBackup(w http.ResponseWriter, r *http.Request) {
	var in backupFileRequest
	if !s.backupReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	folder, err := s.folderOr(r, in.Folder)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	dir, err := s.Apps.BackupFolder(r.Context(), folder, false)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.jobAccepted(w, r)(s.Apps.RestoreAppFrom(r.Context(), actorOf(r), dir, in.File, folder))
}

// DELETE /app-backups?folder=&file=
func (s *Server) handleDeleteAppBackup(w http.ResponseWriter, r *http.Request) {
	if !s.backupReady(w) {
		return
	}
	folder, err := s.folderOr(r, r.URL.Query().Get("folder"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	dir, err := s.Apps.BackupFolder(r.Context(), folder, false)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	file := r.URL.Query().Get("file")
	if err := apps.DeleteBackup(dir, file); err != nil {
		s.writeErr(w, r, err)
		return
	}
	_ = svc.Audit(r.Context(), s.Store, s.log, actorOf(r), "app.backup_delete", "done", map[string]any{"folder": folder, "file": file})
	w.WriteHeader(http.StatusNoContent)
}

// GET /app-backups/settings
func (s *Server) handleBackupSettings(w http.ResponseWriter, r *http.Request) {
	if !s.backupReady(w) {
		return
	}
	v, err := s.AppBackups.Get(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// PUT /app-backups/settings
func (s *Server) handleSaveBackupSettings(w http.ResponseWriter, r *http.Request) {
	var in backup.Update
	if !s.backupReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	v, err := s.AppBackups.Save(r.Context(), actorOf(r), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// POST /app-backups/run
func (s *Server) handleRunBackups(w http.ResponseWriter, r *http.Request) {
	if !s.backupReady(w) {
		return
	}
	if err := s.AppBackups.RunNow(r.Context(), actorOf(r)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// POST /app-backups/test-webhook
func (s *Server) handleTestBackupWebhook(w http.ResponseWriter, r *http.Request) {
	var in webhookTestRequest
	if !s.backupReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	if err := s.AppBackups.TestWebhook(r.Context(), actorOf(r), in.Webhook); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePreviewComposeImport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Folder string `json:"folder"`
		Name   string `json:"name"`
	}
	if !s.backupReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	out, err := s.Apps.PreviewComposeImport(r.Context(), actorOf(r), in.Folder, in.Name)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleImportCompose(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Folder   string `json:"folder"`
		Name     string `json:"name"`
		Revision string `json:"revision"`
	}
	if !s.backupReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	s.jobAccepted(w, r)(s.Apps.ImportCompose(r.Context(), actorOf(r), in.Folder, in.Name, in.Revision))
}
