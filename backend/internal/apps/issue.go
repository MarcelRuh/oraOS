package apps

import (
	"context"
	"errors"
	osuser "os/user"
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
	"update_reverted": {
		"Vorherige Version wiederhergestellt", "Previous version restored",
		"Die neue Version ließ sich nicht starten. oraOS hat die Schutzsicherung eingespielt und automatische Updates für diese App ausgeschaltet.", "The new version failed to start. oraOS restored the pre-update backup and disabled automatic updates for this app.",
		"Prüfe die App und ihre Daten vor dem nächsten Update.", "Check the app and its data before updating again."},
	"version_reverted": {
		"Vorherige Version läuft wieder", "Previous version is running again",
		"Die neue Version ließ sich nicht starten. oraOS hat die vorherige Version gestartet und automatische Updates für diese App ausgeschaltet. App-Daten wurden nicht zurückgesetzt.", "The new version failed to start. oraOS started the previous version and disabled automatic updates for this app. App data was not rolled back.",
		"Prüfe, ob die App ihre Daten noch richtig anzeigt. Hat die neue Version sie schon umgestellt, hilft nur eine Sicherung.", "Check that the app still shows its data correctly. If the new version already migrated it, only a backup helps."},
	"rollback_failed": {
		"Rückkehr zur vorherigen Version fehlgeschlagen", "Rollback failed",
		"Die neue Version ließ sich nicht starten und die automatische Wiederherstellung ist fehlgeschlagen.", "The new version failed to start and the automated restore failed.",
		"Bewahre die Schutzsicherung auf und prüfe die Wiederherstellung unter Sicherungen.", "Keep the pre-update backup and review restore options under Backups."},
	"backup_required": {
		"Update-Schutz erforderlich", "Update protection required",
		"Für die automatische Wiederherstellung benötigt oraOS ein Sicherungsziel.", "An automatic rollback needs a backup destination.",
		"Richte unter Sicherungen den Update-Schutz ein.", "Set up update protection under Backups."},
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
	"not_directory": {
		"Pfad ist kein Ordner", "Path is not a directory",
		"An der Stelle des benötigten Ordners liegt eine Datei oder ein Verweis.", "A file or link occupies the required folder path.",
		"Prüfe die Ordnerzuordnung der App und wähle einen vorhandenen Ordner oder einen freien Pfad.", "Check the app’s folder mapping and choose an existing directory or an unused path."},
	"share_user": {
		"Freigabekonto fehlt", "Share account missing",
		"Das Systemkonto für gemeinsame App-Ordner ist nicht verfügbar.", "The system account for shared app folders is unavailable.",
		"Prüfe die Einrichtung des Systemkontos oraos-share und der Dateifreigaben.", "Check the oraos-share system account and file sharing setup."},
	"io": {
		"Fehler beim Speicherzugriff", "Storage I/O error",
		"Der Datenträger meldet einen Lese- oder Schreibfehler.", "The storage device reported a read or write error.",
		"Prüfe den Laufwerkszustand und bei externem Speicher auch Kabel und Stromversorgung.", "Check drive health and, for external storage, the cable and power supply."},
	"memory": {
		"Zu wenig Arbeitsspeicher", "Not enough memory",
		"Das System konnte keinen weiteren Arbeitsspeicher bereitstellen.", "The system could not allocate more memory.",
		"Prüfe die Speicherauslastung und halte nicht benötigte Apps an.", "Check memory usage and stop apps you do not need."},
	"network": {
		"Netzwerk nicht erreichbar", "Network unreachable",
		"Es besteht keine Netzwerkverbindung zum Ziel.", "There is no network route to the destination.",
		"Prüfe die Netzwerkverbindung und das Standardgateway auf dem Gerät.", "Check the device’s network connection and default gateway."},
	"tls": {
		"Zertifikatsprüfung fehlgeschlagen", "Certificate verification failed",
		"Die sichere Verbindung zur Gegenstelle konnte nicht bestätigt werden.", "The secure connection to the remote server could not be verified.",
		"Prüfe Datum und Uhrzeit des Geräts sowie das Zertifikat der Gegenstelle.", "Check the device’s date and time and the remote server’s certificate."},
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
	"compose_missing": {
		"Docker Compose fehlt", "Docker Compose missing",
		"Docker kennt den Befehl für Compose nicht.", "Docker does not recognize the Compose command.",
		"Prüfe, ob das Docker-Compose-Plugin auf dem Gerät installiert ist.", "Check that the Docker Compose plugin is installed on the device."},
	"zfs": {
		"ZFS nicht verfügbar", "ZFS unavailable",
		"Das System kann den ZFS-Speicher nicht ansprechen.", "The system cannot access ZFS storage.",
		"Prüfe, ob das ZFS-Modul für den laufenden Kernel geladen ist und der Pool bereitsteht.", "Check that the ZFS module for the running kernel is loaded and the pool is available."},
	"restore_pending": {
		"Wiederherstellung offen", "Restore pending",
		"Eine frühere Wiederherstellung im Datenordner ist noch nicht abgeschlossen oder ihr Status ist unlesbar.", "An earlier restore in the data folder is unfinished or its status is unreadable.",
		"Prüfe den Speicher und den Stand der Wiederherstellung, bevor du es erneut versuchst.", "Check storage and restore status before retrying."},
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
		{"compose_missing", []string{"'compose' is not a docker command", "unknown command: docker compose"}},
		{"docker", []string{"cannot connect to the docker daemon", "is the docker daemon running"}},
		{"port_busy", []string{"port is already allocated", "address already in use", "eaddrinuse"}},
		{"disk_full", []string{"no space left on device", "disk quota exceeded", "enospc"}},
		{"read_only", []string{"read-only file system", "erofs:"}},
		{"not_directory", []string{"not a directory"}},
		{"io", []string{"input/output error"}},
		{"memory", []string{"cannot allocate memory", "out of memory"}},
		{"network", []string{"network is unreachable", "no route to host"}},
		{"tls", []string{"tls: failed to verify certificate", "x509: certificate"}},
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
	var ce *ComposeError
	var ie *InputError
	var conflict *ConflictError
	var missingUser osuser.UnknownUserError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &ie) && ie.issueCode != "":
		return ie.issueCode
	case errors.As(err, &conflict) && conflict.port > 0:
		return "port_busy"
	case errors.As(err, &ce) && ce.issueCode != "":
		return ce.issueCode
	case errors.Is(err, sysexec.ErrZFSUnavailable):
		return "zfs"
	case errors.As(err, &se) && se.Code == "unsupported":
		return "architecture"
	case errors.As(err, &missingUser) && missingUser == "oraos-share":
		return "share_user"
	case errors.Is(err, syscall.ENOTDIR):
		return "not_directory"
	case errors.Is(err, syscall.EIO):
		return "io"
	case errors.Is(err, syscall.ENOMEM):
		return "memory"
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		return "network"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, sysexec.ErrTimeout):
		return "timeout"
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return "disk_full"
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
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
		case "backup_required", "rollback_failed", "update_reverted", "version_reverted":
			return se.Code
		case "restore_pending":
			return "restore_pending"
		case "app_files_missing":
			return "missing_files"
		case "invalid_input", "compose_invalid":
			return "config"
		}
	}
	return "unknown"
}
