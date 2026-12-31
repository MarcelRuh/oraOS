package api

import (
	"context"
	"net/http"
	"time"

	"oraos/internal/notify"
	"oraos/internal/vmbackup"
	"oraos/internal/vms"
)

// Handler für Sicherungen virtueller Maschinen.

func (s *Server) vmBackupReady(w http.ResponseWriter) bool {
	if s.VMs == nil || s.VMBackups == nil {
		unavailable(w)
		return false
	}
	return true
}

// Platten dürfen bis 2 TiB groß sein und werden vor der Antwort kopiert.
func vmCopyDeadline(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	// Der kleine JSON-Body ist bereits gelesen. Für die Kopie gilt das längere Zeitfenster.
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Now().Add(24 * time.Hour))
}

// vmBackupDir nimmt den angegebenen Ordner oder den aus dem Zeitplan.
func (s *Server) vmBackupDir(ctx context.Context, folder string, create bool) (shown, dir string, err error) {
	if folder == "" {
		v, err := s.VMBackups.Get(ctx)
		if err != nil {
			return "", "", err
		}
		folder = v.Folder
	}
	if folder == "" && !create {
		return "", "", nil
	}
	dir, err = s.VMs.BackupFolder(ctx, folder, create)
	return folder, dir, err
}

// POST /vms/{id}/backup
func (s *Server) handleBackupVM(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Folder string `json:"folder"`
	}
	if !s.vmBackupReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	vmCopyDeadline(w)
	// Ein geschlossener Browser-Tab bricht die Sicherung nicht ab.
	ctx := context.WithoutCancel(r.Context())
	folder, dir, err := s.vmBackupDir(ctx, in.Folder, true)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	res, err := s.VMs.Backup(ctx, actorOf(r), r.PathValue("id"), dir)
	if s.Notify != nil {
		notify.ManualBackup(ctx, s.Notify.Notify, "VM-Sicherung", err)
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.Store.RecordBackup(ctx, "vm", folder, false)
	writeJSON(w, http.StatusOK, res)
}

// GET /vm-backups?folder=
func (s *Server) handleListVMBackups(w http.ResponseWriter, r *http.Request) {
	if !s.vmBackupReady(w) {
		return
	}
	folder, dir, err := s.vmBackupDir(r.Context(), r.URL.Query().Get("folder"), false)
	list := []vms.BackupInfo{}
	if err == nil && dir != "" {
		list, err = s.VMs.ListBackups(r.Context(), dir)
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folder": folder, "backups": list})
}

// DELETE /vm-backups?folder=&file=
func (s *Server) handleDeleteVMBackup(w http.ResponseWriter, r *http.Request) {
	if !s.vmBackupReady(w) {
		return
	}
	q := r.URL.Query()
	_, dir, err := s.vmBackupDir(r.Context(), q.Get("folder"), false)
	if err == nil {
		err = s.VMs.DeleteBackup(r.Context(), actorOf(r), dir, q.Get("file"))
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /vm-backups/restore
func (s *Server) handleRestoreVMBackup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Folder  string `json:"folder"`
		File    string `json:"file"`
		Name    string `json:"name"`
		Storage string `json:"storage"`
	}
	if !s.vmBackupReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	vmCopyDeadline(w)
	ctx := context.WithoutCancel(r.Context())
	folder, dir, err := s.vmBackupDir(ctx, in.Folder, false)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	v, err := s.VMs.RestoreBackupTo(ctx, actorOf(r), dir, in.File, in.Name, in.Storage)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.Store.RecordBackup(ctx, "vm", folder, true)
	writeJSON(w, http.StatusCreated, v)
}

// GET /vm-backups/settings
func (s *Server) handleGetVMBackupSettings(w http.ResponseWriter, r *http.Request) {
	if !s.vmBackupReady(w) {
		return
	}
	v, err := s.VMBackups.Get(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// PUT /vm-backups/settings
func (s *Server) handlePutVMBackupSettings(w http.ResponseWriter, r *http.Request) {
	var in vmbackup.Settings
	if !s.vmBackupReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	v, err := s.VMBackups.Save(r.Context(), actorOf(r), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// POST /vm-backups/run
func (s *Server) handleRunVMBackups(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if !s.vmBackupReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	if err := s.VMBackups.RunNow(r.Context(), actorOf(r)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
