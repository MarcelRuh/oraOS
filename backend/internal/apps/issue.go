package apps

import (
	"context"
	"errors"
	"strings"
	"syscall"

	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// AppIssue enthält ausschließlich vorgegebene Texte und ausgewählte Statusfelder.
// Docker-Ausgaben können Zugangsdaten enthalten und bleiben auf dem Server.
type AppIssue struct {
	Code      string `json:"code"`
	Title     string `json:"title"`
	TitleEn   string `json:"titleEn"`
	Detail    string `json:"detail"`
	DetailEn  string `json:"detailEn"`
	Hint      string `json:"hint"`
	HintEn    string `json:"hintEn"`
	Container string `json:"container,omitempty"`
	ExitCode  *int   `json:"exitCode,omitempty"`
}

type issueText struct {
	title, titleEn, detail, detailEn, hint, hintEn string
}

var issueTexts = map[string]issueText{
	"port_busy": {
		"Port bereits belegt", "Port already in use",
		"Ein anderer Dienst verwendet den benötigten Port.", "Another service is using the requested port.",
		"Prüfe die Portbelegung der Apps und wähle für diese App einen freien Host-Port.", "Check app port assignments and choose an unused host port for this app."},
	"disk_full": {
		"Speicherplatz erschöpft", "Storage full",
		"Das System konnte keine weiteren Daten schreiben.", "The system could not write any more data.",
		"Prüfe den freien Platz und die Speichergrenzen auf der Systemplatte und im App-Pool.", "Check free space and quotas on the system drive and in the app pool."},
	"permission": {
		"Zugriff verweigert", "Access denied",
		"Der Dienst hat für einen benötigten Zugriff keine Berechtigung.", "The service lacks a required permission.",
		"Prüfe die Freigaben, den App-Benutzer und seine Rechte auf die eingebundenen Ordner.", "Check shares, the app user and their permissions on mounted folders."},
	"read_only": {
		"Dateisystem schreibgeschützt", "Read-only file system",
		"Die App kann in einem eingebundenen Dateisystem nicht schreiben.", "The app cannot write to a mounted file system.",
		"Prüfe den Speicherzustand und ob der Datenordner schreibbar eingebunden ist.", "Check storage health and whether the data folder is mounted read-write."},
	"mount": {
		"Ordner nicht verfügbar", "Folder unavailable",
		"Docker konnte einen benötigten Pfad nicht einbinden.", "Docker could not mount a required path.",
		"Prüfe die Ordnerzuordnung und ob das Laufwerk eingebunden ist.", "Check the folder mapping and whether the drive is mounted."},
	"architecture": {
		"Architektur oder Programmformat unpassend", "Architecture or executable mismatch",
		"Das Image oder sein Startprogramm passt nicht zur Ausführungsumgebung.", "The image or its executable is incompatible with the runtime.",
		"Prüfe die Unterstützung für ARM64 oder AMD64 sowie das Startprogramm der App.", "Check ARM64 or AMD64 support and the app’s startup command."},
	"dns": {
		"Namensauflösung fehlgeschlagen", "Name resolution failed",
		"Eine benötigte Netzwerkadresse ließ sich nicht ermitteln.", "A required host name could not be resolved.",
		"Prüfe DNS, die Netzwerkverbindung und die eingetragenen Servernamen.", "Check DNS, the network connection and the configured host names."},
	"connection": {
		"Verbindung abgelehnt", "Connection refused",
		"Ein benötigter Dienst hat die Verbindung abgelehnt.", "A required service refused the connection.",
		"Prüfe, ob der Zieldienst läuft und die Adresse und der Port stimmen.", "Check whether the target service is running and verify its address and port."},
	"timeout": {
		"Zeitüberschreitung", "Timed out",
		"Der Vorgang hat zu lange gedauert.", "The operation did not finish in time.",
		"Prüfe die Erreichbarkeit der Dienste und die Systemlast. Versuche es danach erneut.", "Check service availability and system load, then retry."},
	"registry_access": {
		"Image-Zugriff verweigert", "Image access denied",
		"Die Image-Quelle hat den Download abgelehnt.", "The image registry denied the download.",
		"Prüfe den Image-Namen und die Zugriffsrechte bei der Quelle.", "Check the image name and access permissions at the registry."},
	"image_missing": {
		"Image nicht gefunden", "Image not found",
		"Die angeforderte Image-Version ist bei der Quelle nicht verfügbar.", "The requested image version is unavailable at the registry.",
		"Prüfe den Image-Namen und die Version. Bei Store-Apps prüfe, ob es ein Update gibt.", "Verify the image name and tag. For store apps, check for updates."},
	"rate_limit": {
		"Download-Limit erreicht", "Download limit reached",
		"Die Image-Quelle nimmt vorerst keine weiteren Anfragen an.", "The image registry is temporarily limiting requests.",
		"Warte vor dem nächsten Versuch, bis die Quelle wieder Downloads erlaubt.", "Wait for the registry to allow downloads again before retrying."},
	"docker": {
		"Docker nicht erreichbar", "Docker unavailable",
		"oraOS konnte den Containerdienst nicht erreichen.", "oraOS could not reach the container service.",
		"Prüfe unter System, ob Docker verfügbar ist und läuft.", "Check under System whether Docker is available and running."},
	"missing_files": {
		"App-Dateien fehlen", "Missing app files",
		"Die Compose-Datei der App ist nicht vorhanden.", "The app’s Compose file is missing.",
		"Prüfe den Datenträger und die App-Konfiguration. Versuche danach, die App zu aktualisieren.", "Check the drive and app configuration, then try updating the app."},
	"config": {
		"Konfiguration ungültig", "Invalid configuration",
		"Eine Einstellung oder die Compose-Datei konnte nicht übernommen werden.", "A setting or the Compose file could not be applied.",
		"Prüfe die Pflichtfelder, Ordner und Portangaben der App.", "Check the app’s required fields, folders and port settings."},
	"download": {
		"Download fehlgeschlagen", "Download failed",
		"Das Image konnte nicht heruntergeladen werden. Die genaue Ursache ist unbekannt.", "The image could not be downloaded. The exact cause is unknown.",
		"Prüfe die Verbindung zur Image-Quelle und ob die Version verfügbar ist.", "Check connectivity to the registry and whether the version is available."},
	"start": {
		"Start fehlgeschlagen", "Start failed",
		"Die App konnte nicht gestartet werden. Die genaue Ursache ist unbekannt.", "The app could not be started. The exact cause is unknown.",
		"Prüfe die App-Einstellungen, die Ordner und den verfügbaren Speicher.", "Check app settings, folders and available storage."},
	"unhealthy": {
		"Gesundheitsprüfung fehlgeschlagen", "Health check failed",
		"Der Container läuft, besteht aber seine eigene Prüfung nicht.", "The container is running but failing its own health check.",
		"Prüfe die Verbindung zu abhängigen Diensten und die App-Einstellungen.", "Check connectivity to required services and review the app settings."},
	"restarting": {
		"Container startet neu", "Container restarting",
		"Docker startet den Container nach einer Unterbrechung neu.", "Docker is restarting the container after an interruption.",
		"Prüfe bei wiederholten Neustarts die Einstellungen und das Arbeitsspeicherlimit.", "If restarts continue, check settings and the memory limit."},
	"oom": {
		"Arbeitsspeicher erschöpft", "Out of memory",
		"Docker meldet, dass der Container wegen Speichermangels beendet wurde.", "Docker reports the container was killed because it ran out of memory.",
		"Prüfe das RAM-Limit der App und die Auslastung des Geräts.", "Check the app’s memory limit and device memory usage."},
	"exit": {
		"Container mit Fehler beendet", "Container exited with an error",
		"Der Prozess hat einen Fehlercode zurückgegeben. Die genaue Ursache ist unbekannt.", "The process exited with a non-zero status. The exact cause is unknown.",
		"Prüfe das Startprogramm, die erforderlichen Einstellungen und die abhängigen Dienste.", "Check the startup command, required settings and dependent services."},
	"dead": {
		"Container nicht betriebsbereit", "Container in dead state",
		"Docker meldet den Container als nicht mehr funktionsfähig.", "Docker reports that the container is no longer operational.",
		"Prüfe den Zustand des Speichers und des Docker-Dienstes.", "Check storage health and the Docker service."},
	"partial": {
		"Nur ein Teil der App läuft", "Only part of the app is running",
		"Mindestens ein Container läuft aktuell nicht. Ein einmaliger Einrichtungsschritt kann bereits abgeschlossen sein.", "At least one container is not running. A one-time setup step may have completed.",
		"Prüfe, welche Dienste die App dauerhaft benötigt und ob sie verfügbar sind.", "Check which services the app needs continuously and whether they are available."},
	"unknown": {
		"Ursache noch unklar", "Cause unknown",
		"oraOS hat einen Fehler festgestellt, konnte ihn aber nicht eindeutig zuordnen.", "oraOS detected a failure but could not identify a specific cause.",
		"Prüfe die App-Einstellungen und den Speicher. Aktualisiere anschließend die Diagnose.", "Check app settings and storage, then refresh the diagnosis."},
	"unavailable": {
		"Status nicht verfügbar", "Status unavailable",
		"Der aktuelle Containerzustand konnte nicht abgerufen werden.", "The current container state could not be retrieved.",
		"Prüfe den Docker-Dienst und aktualisiere die Diagnose.", "Check the Docker service and refresh the diagnosis."},
	"busy": {
		"Vorgang läuft noch", "Operation in progress",
		"oraOS arbeitet gerade an der App. Der endgültige Zustand steht noch nicht fest.", "oraOS is still working on the app. Its final state is not available yet.",
		"Aktualisiere die Diagnose nach Abschluss des Vorgangs.", "Refresh the diagnosis when the operation completes."},
	"ok": {
		"Aktuell kein Fehler erkennbar", "No current fault detected",
		"Die erneute Prüfung hat keinen Fehler ergeben.", "The latest check did not detect a fault.",
		"Aktualisiere bei Bedarf die App-Liste.", "Refresh the app list if needed."},
}

func issue(code string) *AppIssue {
	t, ok := issueTexts[code]
	if !ok {
		return nil
	}
	return &AppIssue{Code: code, Title: t.title, TitleEn: t.titleEn, Detail: t.detail, DetailEn: t.detailEn, Hint: t.hint, HintEn: t.hintEn}
}

// Nur die Fehlerklasse übernehmen, niemals Teile der Eingabe kopieren.
func matchFailure(text string) string {
	text = strings.ToLower(text)
	for _, rule := range []struct {
		code    string
		markers []string
	}{
		{"docker", []string{"cannot connect to the docker daemon", "is the docker daemon running"}},
		{"port_busy", []string{"port is already allocated", "address already in use", "eaddrinuse"}},
		{"disk_full", []string{"no space left on device", "disk quota exceeded", "enospc"}},
		{"read_only", []string{"read-only file system", "erofs:"}},
		{"mount", []string{"bind source path does not exist", "invalid mount config", "error while mounting volume"}},
		{"architecture", []string{"no matching manifest for", "exec format error", "does not match the specified platform"}},
		{"rate_limit", []string{"toomanyrequests", "pull rate limit"}},
		{"registry_access", []string{"pull access denied", "unauthorized: authentication required", "denied: requested access to the resource"}},
		{"image_missing", []string{"manifest unknown", "manifest not found", "no such image"}},
		{"permission", []string{"permission denied", "eacces:"}},
		{"dns", []string{"no such host", "temporary failure in name resolution", "getaddrinfo enotfound", "name or service not known"}},
		{"connection", []string{"connection refused", "econnrefused"}},
		{"timeout", []string{"i/o timeout", "context deadline exceeded", "connection timed out"}},
	} {
		for _, marker := range rule.markers {
			if strings.Contains(text, marker) {
				return rule.code
			}
		}
	}
	return ""
}

func failureCode(err error) string {
	var ex *sysexec.ExitError
	var pe *pullError
	var ue *upError
	var se *svc.Error
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return "disk_full"
	case errors.Is(err, syscall.EACCES):
		return "permission"
	case errors.Is(err, syscall.EROFS):
		return "read_only"
	case errors.Is(err, sysexec.ErrProgramMissing):
		return "docker"
	}
	if errors.As(err, &ex) && ex.Cmd == string(sysexec.Docker) {
		if code := matchFailure(ex.Stderr); code != "" {
			return code
		}
	}
	switch {
	case errors.As(err, &pe):
		return "download"
	case errors.As(err, &ue):
		return "start"
	case errors.As(userErr(err), &se):
		switch se.Code {
		case "unsupported":
			return "architecture"
		case "app_files_missing":
			return "missing_files"
		case "invalid_input", "compose_invalid":
			return "config"
		}
	}
	return "unknown"
}
