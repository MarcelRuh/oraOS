package api

import (
	"net/http"

	"oraos/internal/backup"
	"oraos/internal/backupcrypt"
	"oraos/internal/svc"
)

// Handler für Verschlüsselung und Prüfung der Sicherungen. Geheime Schlüssel
// verlassen den Server nur nach erneuter Eingabe des Passworts und stehen
// weder im Protokoll noch in den Einstellungen.

type backupProtection struct {
	backupcrypt.Settings
	Keys []backupcrypt.Key `json:"keys"`
	// KeyError: Die Schlüsseldatei ist nicht lesbar. Die Vorgaben bleiben sichtbar.
	KeyError string `json:"keyError,omitempty"`
}

func (s *Server) backupCryptReady(w http.ResponseWriter) bool {
	if s.BackupCrypt == nil {
		unavailable(w)
		return false
	}
	return true
}

func (s *Server) writeBackupProtection(w http.ResponseWriter, r *http.Request) {
	st, err := s.BackupCrypt.Settings(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	out := backupProtection{Settings: st}
	if out.Keys, err = s.BackupCrypt.Keys(r.Context()); err != nil {
		if s.log != nil {
			s.log.Error("Schlüssel für Sicherungen nicht lesbar", "err", err)
		}
		out.Keys = []backupcrypt.Key{}
		out.KeyError = "Die Schlüsseldatei auf dem Server ist nicht lesbar."
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /backup-protection
func (s *Server) handleBackupProtection(w http.ResponseWriter, r *http.Request) {
	if s.backupCryptReady(w) {
		s.writeBackupProtection(w, r)
	}
}

// PUT /backup-protection
func (s *Server) handleSaveBackupProtection(w http.ResponseWriter, r *http.Request) {
	var in struct {
		backupcrypt.Settings
		KeySaved bool                  `json:"keySaved"`
		Expected *backupcrypt.Settings `json:"expected,omitempty"`
	}
	if !s.backupCryptReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	if err := s.BackupCrypt.SaveIfCurrent(r.Context(), in.Settings, in.KeySaved, in.Expected); err != nil {
		s.writeErr(w, r, err)
		return
	}
	_ = svc.Audit(r.Context(), s.Store, s.log, actorOf(r), "backup.protection", "saved", in.Settings)
	s.writeBackupProtection(w, r)
}

// confirmBackupKey liest die Anfrage und verlangt das Passwort erneut.
func (s *Server) confirmBackupKey(w http.ResponseWriter, r *http.Request, in any, password *string) bool {
	if !s.backupCryptReady(w) || !decodeJSON(w, r, in) {
		return false
	}
	if err := s.Auth.ConfirmPassword(r.Context(), mustSession(r).User, *password, clientOf(r)); err != nil {
		s.writeErr(w, r, err)
		return false
	}
	return true
}

type passwordInput struct {
	Password string `json:"password"`
}

// POST /backup-protection/key: neuer Schlüssel. Die Antwort enthält die ganze
// Schlüsseldatei, damit auch ältere Sicherungen lesbar bleiben.
func (s *Server) handleCreateBackupKey(w http.ResponseWriter, r *http.Request) {
	var in passwordInput
	if !s.confirmBackupKey(w, r, &in, &in.Password) {
		return
	}
	key, err := s.BackupCrypt.Create()
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	_ = svc.Audit(r.Context(), s.Store, s.log, actorOf(r), "backup.key", "created", map[string]string{"key": key})
	s.writeBackupKey(w, r, http.StatusCreated, key)
}

// POST /backup-protection/key/show
func (s *Server) handleShowBackupKey(w http.ResponseWriter, r *http.Request) {
	var in passwordInput
	if !s.confirmBackupKey(w, r, &in, &in.Password) {
		return
	}
	s.writeBackupKey(w, r, http.StatusOK, "")
}

func (s *Server) writeBackupKey(w http.ResponseWriter, r *http.Request, status int, key string) {
	file, err := s.BackupCrypt.Export()
	if err == nil {
		// Ohne Eintrag im Protokoll wird kein Schlüssel herausgegeben.
		err = svc.Audit(r.Context(), s.Store, s.log, actorOf(r), "backup.key", "shown", nil)
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, status, map[string]string{"key": key, "file": file, "name": backupcrypt.FileName})
}

// POST /backup-protection/key/import
func (s *Server) handleImportBackupKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		passwordInput
		File string `json:"file"`
	}
	if !s.confirmBackupKey(w, r, &in, &in.Password) {
		return
	}
	added, err := s.BackupCrypt.Import(in.File)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	_ = svc.Audit(r.Context(), s.Store, s.log, actorOf(r), "backup.key", "imported", map[string]any{"keys": added})
	writeJSON(w, http.StatusOK, map[string]any{"added": added})
}

func (s *Server) backupChecksReady(w http.ResponseWriter) bool {
	if s.BackupChecks == nil {
		unavailable(w)
		return false
	}
	return true
}

// GET /backup-checks
func (s *Server) handleBackupChecks(w http.ResponseWriter, r *http.Request) {
	if !s.backupChecksReady(w) {
		return
	}
	v, err := s.BackupChecks.Get(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// POST /backup-checks: Prüfung oder Wiederherstellungstest im Hintergrund.
func (s *Server) handleStartBackupCheck(w http.ResponseWriter, r *http.Request) {
	var in backup.CheckRequest
	if !s.backupChecksReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	if err := s.BackupChecks.Start(r.Context(), actorOf(r), in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// DELETE /backup-checks: laufende Prüfung abbrechen.
func (s *Server) handleStopBackupCheck(w http.ResponseWriter, r *http.Request) {
	if !s.backupChecksReady(w) {
		return
	}
	if err := s.BackupChecks.Stop(r.Context(), actorOf(r)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
