package api

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"oraos/internal/plans"
	"oraos/internal/system"
	"oraos/internal/webport"
)

// Handler für Geräteangaben, Auslastung, Einstellungen, Ein/Aus, Updates
// und die verschlüsselte Sicherung der Einstellungen.

// maxRestoreBody begrenzt den Körper von POST /system/restore (Datei plus
// Formularfelder). Alle anderen Anfragen bleiben bei maxBody.
const maxRestoreBody = system.MaxBackupSize + 64<<10

func unavailable(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, "unavailable", "Diese Funktion ist gerade nicht verfügbar.")
}

// GET /system/info
func (s *Server) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	if s.System == nil {
		unavailable(w)
		return
	}
	writeJSON(w, http.StatusOK, s.System.Info(r.Context()))
}

// GET /system/stats
func (s *Server) handleSystemStats(w http.ResponseWriter, _ *http.Request) {
	if s.Sampler == nil {
		unavailable(w)
		return
	}
	writeJSON(w, http.StatusOK, s.Sampler.Latest())
}

// GET /system/timezones
func (s *Server) handleTimezones(w http.ResponseWriter, r *http.Request) {
	if s.System == nil {
		unavailable(w)
		return
	}
	zones, err := s.System.Timezones(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"timezones": zones})
}

// PUT /system/settings
func (s *Server) handleSystemSettings(w http.ResponseWriter, r *http.Request) {
	if s.System == nil {
		unavailable(w)
		return
	}
	var in system.SettingsInput
	if !decodeJSON(w, r, &in) {
		return
	}
	info, err := s.System.Update(r.Context(), actorOf(r), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// POST /system/power
func (s *Server) handlePower(w http.ResponseWriter, r *http.Request) {
	if s.System == nil {
		unavailable(w)
		return
	}
	var in struct {
		Action string `json:"action"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := s.System.Power(r.Context(), actorOf(r), in.Action); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// GET /system/update
func (s *Server) handleUpdateStatus(w http.ResponseWriter, _ *http.Request) {
	if s.Updater == nil {
		unavailable(w)
		return
	}
	writeJSON(w, http.StatusOK, s.Updater.Status())
}

// POST /system/update
func (s *Server) handleStartUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Updater == nil {
		unavailable(w)
		return
	}
	var in struct {
		Action string `json:"action"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	var (
		st  system.UpdateStatus
		err error
	)
	switch in.Action {
	case "check":
		st, err = s.Updater.StartCheck(actorOf(r))
	case "install":
		st, err = s.Updater.StartInstall(r.Context(), actorOf(r))
	default:
		writeError(w, http.StatusBadRequest, codeBadRequest, "Unbekannte Aktion.")
		return
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, st)
}

func (s *Server) handlePackageStatus(w http.ResponseWriter, _ *http.Request) {
	if s.Updater == nil {
		unavailable(w)
		return
	}
	writeJSON(w, http.StatusOK, s.Updater.PackageStatus())
}

func (s *Server) handleStartPackages(w http.ResponseWriter, r *http.Request) {
	if s.Updater == nil {
		unavailable(w)
		return
	}
	var in struct {
		Action string `json:"action"`
		Plan   string `json:"plan"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	st, err := s.Updater.StartPackages(r.Context(), actorOf(r), in.Action, in.Plan)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, st)
}

// GET /system/update/schedule
func (s *Server) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	if s.AutoUpdate == nil {
		unavailable(w)
		return
	}
	v, err := s.AutoUpdate.Get(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// PUT /system/update/schedule
func (s *Server) handleSaveUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	var in system.AutoInput
	if s.AutoUpdate == nil {
		unavailable(w)
		return
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	v, err := s.AutoUpdate.Save(r.Context(), actorOf(r), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// GET /system/network
func (s *Server) handleNetwork(w http.ResponseWriter, r *http.Request) {
	if s.Network == nil {
		unavailable(w)
		return
	}
	v, err := s.Network.Get(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// PUT /system/network – startet die Umstellung; die Antwort enthält den
// Einmal-Code für die Bestätigung über die neue Adresse.
func (s *Server) handleSaveNetwork(w http.ResponseWriter, r *http.Request) {
	var in struct {
		system.NetInput
		Additional []system.NetInput `json:"additional"`
	}
	if s.Network == nil {
		unavailable(w)
		return
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	v, err := s.Network.Apply(r.Context(), actorOf(r), in.NetInput, in.Additional...)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, v)
}

// GET /system/webports
func (s *Server) handleWebPorts(w http.ResponseWriter, r *http.Request) {
	if s.WebPorts == nil {
		unavailable(w)
		return
	}
	writeJSON(w, http.StatusOK, s.WebPorts.View())
}

// PUT /system/webports – wechselt die Ports ohne Neustart.
func (s *Server) handleSaveWebPorts(w http.ResponseWriter, r *http.Request) {
	var in webport.Ports
	if s.WebPorts == nil {
		unavailable(w)
		return
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	v, err := s.WebPorts.Apply(r.Context(), actorOf(r), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// POST /system/network/confirm (ohne Sitzung, mit Einmal-Code)
func (s *Server) handleNetworkConfirm(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if s.Network == nil {
		unavailable(w)
		return
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if _, err := s.Network.Confirm(r.Context(), plans.Actor{UserName: "Bestätigungscode", IP: clientIP(r)}, in.Token); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"confirmed": true})
}

// POST /system/backup
func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	if s.Backups == nil {
		unavailable(w)
		return
	}
	var in struct {
		Passphrase string `json:"passphrase"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	data, name, err := s.Backups.Create(r.Context(), actorOf(r), in.Passphrase)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// POST /system/restore (multipart/form-data: file, passphrase, dryRun)
func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	if s.Backups == nil {
		unavailable(w)
		return
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" {
		writeError(w, http.StatusUnsupportedMediaType, codeUnsupportedType,
			"Bitte die Sicherungsdatei als Formular senden (multipart/form-data).")
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Ungültige Anfrage.")
		return
	}
	var (
		data    []byte
		pass    string
		gotFile bool
		gotPass bool
		dryRun  bool
	)
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.restoreReadError(w, err)
			return
		}
		switch p.FormName() {
		case "file":
			if gotFile {
				writeError(w, http.StatusBadRequest, codeBadRequest, "Bitte nur eine Datei senden.")
				return
			}
			data, err = io.ReadAll(io.LimitReader(p, system.MaxBackupSize+1))
			if err == nil && len(data) > system.MaxBackupSize {
				writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, "Die Sicherungsdatei ist zu groß.")
				return
			}
			gotFile = true
		case "passphrase":
			var b []byte
			b, err = io.ReadAll(io.LimitReader(p, 1025))
			if err == nil && len(b) > 1024 {
				writeError(w, http.StatusBadRequest, codeBadRequest, "Das Passwort ist zu lang.")
				return
			}
			pass, gotPass = string(b), true
		case "dryRun":
			// Unbekannte Werte abweisen: Ein Schreibfehler darf nicht aus dem
			// Probelauf eine echte Wiederherstellung machen.
			var b []byte
			b, err = io.ReadAll(io.LimitReader(p, 6))
			if err == nil && string(b) != "true" && string(b) != "false" {
				writeError(w, http.StatusBadRequest, codeBadRequest, "Ungültige Angabe zum Probelauf.")
				return
			}
			dryRun = dryRun || string(b) == "true"
		default:
			_, err = io.Copy(io.Discard, io.LimitReader(p, 4096))
		}
		_ = p.Close()
		if err != nil {
			s.restoreReadError(w, err)
			return
		}
	}
	if !gotFile || !gotPass {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Bitte Sicherungsdatei und Passwort angeben.")
		return
	}
	apply, status := s.Backups.Restore, http.StatusAccepted
	if dryRun {
		apply, status = s.Backups.Verify, http.StatusOK
	}
	man, err := apply(r.Context(), actorOf(r), data, pass)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var pools []poolComparison
	if len(man.Pools) > 0 {
		var active map[string]string
		if dryRun {
			active = system.PoolIDs(r.Context(), s.Run)
		}
		pools = comparePools(man.Pools, active)
	}
	writeJSON(w, status, map[string]any{
		"pools":     pools,
		"createdAt": man.CreatedAt.Format(time.RFC3339), "hostname": man.Hostname,
		"version": man.Version, "apps": man.Apps, "backupKey": man.BackupKey, "syncEntries": man.SyncEntries, "syncTruncated": man.SyncTruncated,
	})
}

func (s *Server) restoreReadError(w http.ResponseWriter, err error) {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, "Die Sicherungsdatei ist zu groß.")
		return
	}
	s.log.Warn("Sicherung konnte nicht gelesen werden", "err", err)
	writeError(w, http.StatusBadRequest, codeBadRequest, "Die Datei konnte nicht gelesen werden.")
}
