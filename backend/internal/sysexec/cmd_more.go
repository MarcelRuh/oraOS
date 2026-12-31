package sysexec

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ---- ZFS: lesend ----

// zfsListProps sind die Eigenschaften, die orad für Dateisysteme braucht.
const zfsListProps = "name,used,available,referenced,logicalreferenced,mountpoint,mounted,compression,compressratio,quota,org.oraos:managed,org.oraos:kind"

// ZfsListAll liefert alle Dateisysteme mit den Eigenschaften für die Ordner-Ansicht.
func ZfsListAll() Cmd {
	return mustCmd(Zfs, time.Minute, "list", "--json", "--json-int", "-p", "-t", "filesystem", "-o", zfsListProps)
}

// ZfsListFiles beschränkt die laufende Pfadprüfung auf Mounts, Art und Platz.
func ZfsListFiles() Cmd {
	return mustCmd(Zfs, time.Minute, "list", "--json", "--json-int", "-p", "-t", "filesystem", "-o", "name,used,available,mountpoint,mounted,org.oraos:kind")
}

// ZfsListPoolSpace benötigt nur das Wurzel-Dataset jedes Pools.
// Tiefe 0 vermeidet das Traversieren aller Ordner bei jeder Statusabfrage.
func ZfsListPoolSpace() Cmd {
	return mustCmd(Zfs, time.Minute, "list", "--json", "--json-int", "-p", "-d", "0", "-t", "filesystem", "-o", "name,used,available")
}

// ZfsListSnapshotNames liefert nur Namen zum Zählen je Dataset.
func ZfsListSnapshotNames() Cmd {
	return mustCmd(Zfs, 2*time.Minute, "list", "--json", "--json-int", "-p", "-t", "snapshot", "-o", "name")
}

// ZfsListSnapshots liefert alle Schnappschüsse.
func ZfsListSnapshots() Cmd {
	return mustCmd(Zfs, 2*time.Minute, "list", "--json", "--json-int", "-p", "-t", "snapshot", "-o", "name,used,creation")
}

// ---- ZFS: ändernd ----

// ZpoolScrub startet eine Prüfung aller Daten eines Pools.
func ZpoolScrub(pool PoolName) (Cmd, error) {
	if _, err := ParsePoolName(string(pool)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Zpool, time.Minute, "scrub", string(pool))
}

// ZpoolScrubStop bricht eine laufende Prüfung ab.
func ZpoolScrubStop(pool PoolName) (Cmd, error) {
	if _, err := ParsePoolName(string(pool)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Zpool, time.Minute, "scrub", "-s", string(pool))
}

// ZpoolClear setzt Fehlerzähler zurück.
func ZpoolClear(pool PoolName) (Cmd, error) {
	if _, err := ParsePoolName(string(pool)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Zpool, time.Minute, "clear", string(pool))
}

// ZfsCreate legt ein Dateisystem mit oraOS-Kennzeichnung an. quota 0 = ohne
// Begrenzung; kind beschreibt den Zweck (folder, app, timemachine, system).
func ZfsCreate(ds DatasetName, quota uint64, kind string) (Cmd, error) {
	if _, err := ParseDatasetName(string(ds)); err != nil {
		return Cmd{}, err
	}
	if ds.IsPool() {
		return Cmd{}, invalid("Pool-Wurzel kann nicht angelegt werden")
	}
	switch kind {
	case "folder", "app", "timemachine", "system":
	default:
		return Cmd{}, invalid("unbekannte Dataset-Art %q", kind)
	}
	args := []string{"create", "-p", "-o", "org.oraos:managed=yes", "-o", "org.oraos:kind=" + kind}
	if quota > 0 {
		args = append(args, "-o", "quota="+strconv.FormatUint(quota, 10))
	}
	args = append(args, string(ds))
	return newCmd(Zfs, 2*time.Minute, args...)
}

// ZfsSetQuota setzt oder entfernt (0) die Größenbegrenzung.
func ZfsSetQuota(ds DatasetName, quota uint64) (Cmd, error) {
	if _, err := ParseDatasetName(string(ds)); err != nil {
		return Cmd{}, err
	}
	v := "none"
	if quota > 0 {
		v = strconv.FormatUint(quota, 10)
	}
	return newCmd(Zfs, time.Minute, "set", "quota="+v, string(ds))
}

// ZfsSnapshot legt einen Schnappschuss an.
func ZfsSnapshot(s SnapshotName) (Cmd, error) {
	if _, err := ParseSnapshotName(string(s)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Zfs, 2*time.Minute, "snapshot", string(s))
}

// ZfsDestroyAutoSnapshot löscht einen automatischen Schnappschuss (Aufbewahrung).
func ZfsDestroyAutoSnapshot(s SnapshotName) (Cmd, error) {
	if !isAutoSnapshot(string(s)) {
		return Cmd{}, invalid("%q ist kein automatischer Schnappschuss", s)
	}
	return newCmd(Zfs, 5*time.Minute, "destroy", string(s))
}

// ---- ZFS: zerstörend (nur über Pläne) ----

// ZfsDestroy löscht ein Dateisystem samt Schnappschüssen.
func ZfsDestroy(ds DatasetName) (Cmd, error) {
	if _, err := ParseDatasetName(string(ds)); err != nil {
		return Cmd{}, err
	}
	if ds.IsPool() {
		return Cmd{}, invalid("die Pool-Wurzel wird über „Pool löschen“ entfernt")
	}
	return newCmd(Zfs, 30*time.Minute, "destroy", "-r", string(ds))
}

// ZfsDestroySnapshot löscht einen einzelnen Schnappschuss.
func ZfsDestroySnapshot(s SnapshotName) (Cmd, error) {
	if _, err := ParseSnapshotName(string(s)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Zfs, 10*time.Minute, "destroy", "-d", string(s))
}

// ZfsRollback setzt ein Dateisystem auf einen Schnappschuss zurück; neuere
// Schnappschüsse gehen dabei verloren.
func ZfsRollback(s SnapshotName) (Cmd, error) {
	if _, err := ParseSnapshotName(string(s)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Zfs, 30*time.Minute, "rollback", "-r", string(s))
}

// ZpoolReplace ersetzt ein Gerät (per GUID) durch eine neue Platte.
func ZpoolReplace(pool PoolName, old VdevRef, newDisk ByID) (Cmd, error) {
	if _, err := ParsePoolName(string(pool)); err != nil {
		return Cmd{}, err
	}
	if _, err := ParseVdevRef(string(old)); err != nil {
		return Cmd{}, err
	}
	if _, err := ParseByID(string(newDisk)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Zpool, 10*time.Minute, "replace", string(pool), string(old), string(newDisk))
}

// ZpoolAttach hängt eine Platte an ein Gerät (Spiegel) oder an eine
// raidz-Gruppe (raidz-Erweiterung, OpenZFS ≥ 2.3).
func ZpoolAttach(pool PoolName, target VdevRef, newDisk ByID) (Cmd, error) {
	if _, err := ParsePoolName(string(pool)); err != nil {
		return Cmd{}, err
	}
	if _, err := ParseVdevRef(string(target)); err != nil {
		return Cmd{}, err
	}
	if _, err := ParseByID(string(newDisk)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Zpool, 10*time.Minute, "attach", string(pool), string(target), string(newDisk))
}

// ZpoolAdd fügt eine neue Datenträgergruppe hinzu.
func ZpoolAdd(pool PoolName, v Vdev) (Cmd, error) {
	if _, err := ParsePoolName(string(pool)); err != nil {
		return Cmd{}, err
	}
	if err := validateVdevs([]Vdev{v}); err != nil {
		return Cmd{}, err
	}
	args := []string{"add", string(pool)}
	if v.Kind != VdevSingle {
		args = append(args, string(v.Kind))
	}
	for _, d := range v.Disks {
		args = append(args, string(d))
	}
	return newCmd(Zpool, 10*time.Minute, args...)
}

// ---- SMART ----

// SmartctlTest startet einen Selbsttest (short oder long).
func SmartctlTest(d ByID, kind string) (Cmd, error) {
	if kind != "short" && kind != "long" {
		return Cmd{}, invalid("unbekannte Testart %q", kind)
	}
	return newCmd(Smartctl, time.Minute, "-t", kind, string(d))
}

// ---- Benutzer und Samba ----

// UseraddCmd legt ein Linux-Konto ohne Anmeldung und ohne Heimordner an.
func UseraddCmd(name string) (Cmd, error) {
	if !ValidAccountName(name) {
		return Cmd{}, invalid("ungültiger Benutzername")
	}
	return newCmd(Useradd, time.Minute, "-M", "-s", NologinShell, "-c", AccountComment, name)
}

// UserdelCmd löscht ein Linux-Konto (Dateien bleiben).
func UserdelCmd(name string) (Cmd, error) {
	if !ValidAccountName(name) {
		return Cmd{}, invalid("ungültiger Benutzername")
	}
	return newCmd(Userdel, time.Minute, name)
}

// SmbpasswdSet legt das Samba-Konto an bzw. setzt sein Passwort. Das
// Passwort geht nur über die Standardeingabe.
func SmbpasswdSet(name, password string) (Cmd, error) {
	if !ValidAccountName(name) {
		return Cmd{}, invalid("ungültiger Benutzername")
	}
	if password == "" || len(password) > 256 || !validUTF8Printable(password) {
		return Cmd{}, invalid("ungültiges Passwort")
	}
	c, err := newCmd(Smbpasswd, time.Minute, "-s", "-a", name)
	if err != nil {
		return Cmd{}, err
	}
	c.stdin = []byte(password + "\n" + password + "\n")
	return c, nil
}

// SmbpasswdToggle aktiviert (-e) oder sperrt (-d) ein Samba-Konto.
func SmbpasswdToggle(name string, enable bool) (Cmd, error) {
	if !ValidAccountName(name) {
		return Cmd{}, invalid("ungültiger Benutzername")
	}
	flag := "-d"
	if enable {
		flag = "-e"
	}
	return newCmd(Smbpasswd, time.Minute, flag, name)
}

// SmbpasswdDelete entfernt ein Samba-Konto.
func SmbpasswdDelete(name string) (Cmd, error) {
	if !ValidAccountName(name) {
		return Cmd{}, invalid("ungültiger Benutzername")
	}
	return newCmd(Smbpasswd, time.Minute, "-x", name)
}

// SmbReload lässt Samba die Konfiguration neu lesen.
func SmbReload() Cmd {
	return mustCmd(Smbcontrol, defaultTimout, "smbd", "reload-config")
}

// shareNameRe: Freigabenamen ohne Sonderzeichen. „*“ (alle Freigaben) und
// Optionen (führendes „-“) sind damit ausgeschlossen.
var shareNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _-]{0,47}$`)

// SmbCloseShare trennt alle bestehenden Verbindungen zu einer Freigabe.
// „close-denied-share“ reicht nicht: Bei Gastfreigaben lässt es Verbindungen
// mit entzogenem Schreibrecht oder zu entfernten Freigaben bestehen.
func SmbCloseShare(share string) (Cmd, error) {
	if !shareNameRe.MatchString(share) {
		return Cmd{}, invalid("ungültiger Freigabename")
	}
	return newCmd(Smbcontrol, defaultTimout, "smbd", "close-share", share)
}

// ---- systemd ----

// SystemctlIsActive fragt den Zustand mehrerer Units ab (eine Zeile je Unit).
func SystemctlIsActive(units ...string) (Cmd, error) {
	if len(units) == 0 {
		return Cmd{}, invalid("keine Unit angegeben")
	}
	for _, u := range units {
		if !AllowedUnit(u) {
			return Cmd{}, invalid("Unit %q nicht erlaubt", u)
		}
	}
	return newCmd(Systemctl, defaultTimout, append([]string{"is-active"}, units...)...)
}

// SystemctlUnit startet, stoppt oder lädt eine erlaubte Unit neu.
func SystemctlUnit(verb, unit string) (Cmd, error) {
	if !slices.Contains([]string{"start", "stop", "restart", "reload", "try-restart", "enable", "disable"}, verb) {
		return Cmd{}, invalid("systemctl-Aktion %q nicht erlaubt", verb)
	}
	if !AllowedUnit(unit) {
		return Cmd{}, invalid("Unit %q nicht erlaubt", unit)
	}
	args := []string{verb}
	// Nicht auf das Ende warten: das Update-Skript bzw. der Neustart von
	// orad selbst würde den Aufruf sonst mitten drin beenden.
	if (verb == "start" && (unit == "oraos-update.service" || unit == "oraos-packages.service" || strings.HasPrefix(unit, "oraos-network@"))) || (verb == "restart" && unit == "orad") {
		args = append(args, "--no-block")
	}
	return newCmd(Systemctl, 2*time.Minute, append(args, unit)...)
}

// SystemctlPower startet neu (reboot) oder schaltet aus (poweroff).
func SystemctlPower(action string) (Cmd, error) {
	if action != "reboot" && action != "poweroff" {
		return Cmd{}, invalid("unbekannte Aktion %q", action)
	}
	return newCmd(Systemctl, defaultTimout, action)
}

// HostnameSet setzt den Rechnernamen.
func HostnameSet(name string) (Cmd, error) {
	if !ValidHostname(name) {
		return Cmd{}, invalid("ungültiger Rechnername")
	}
	return newCmd(Hostnamectl, defaultTimout, "set-hostname", name)
}

// TimezoneSet setzt die Zeitzone.
func TimezoneSet(tz string) (Cmd, error) {
	if !ValidTimezone(tz) {
		return Cmd{}, invalid("ungültige Zeitzone")
	}
	return newCmd(Timedatectl, defaultTimout, "set-timezone", tz)
}

// HostnameGet liest den Rechnernamen.
func HostnameGet() Cmd {
	return mustCmd(Hostnamectl, defaultTimout, "hostname")
}

// TimezoneGet liest die eingestellte Zeitzone (Ausgabe "Timezone=…").
func TimezoneGet() Cmd {
	return mustCmd(Timedatectl, defaultTimout, "show", "--property=Timezone")
}

// TimezoneList listet alle Zeitzonen.
func TimezoneList() Cmd {
	return mustCmd(Timedatectl, defaultTimout, "list-timezones")
}

// ---- Docker Compose ----

func composeArgs(p ComposeProject, sub ...string) ([]string, error) {
	if _, err := ParseComposeProject(p.Name, p.Dir); err != nil {
		return nil, err
	}
	return append([]string{"compose", "--project-name", p.Name, "--project-directory", p.Dir, "--file", p.File()}, sub...), nil
}

func composeCmd(p ComposeProject, timeout time.Duration, sub ...string) (Cmd, error) {
	args, err := composeArgs(p, sub...)
	if err != nil {
		return Cmd{}, err
	}
	return newCmd(Docker, timeout, args...)
}

// ComposePull lädt die Images einer App.
func ComposePull(p ComposeProject) (Cmd, error) {
	return composeCmd(p, time.Hour, "pull", "--quiet")
}

// ComposeUp startet eine App im Hintergrund.
func ComposeUp(p ComposeProject) (Cmd, error) {
	return composeCmd(p, 20*time.Minute, "up", "--detach", "--remove-orphans")
}

// ComposeProject.PinFile enthält beim Zurücksetzen nur die für das
// geprüfte Projekt erzeugten Image-Referenzen.
func (p ComposeProject) PinFile() string { return p.Dir + "/.oraos-restore-images.json" }

func RestorePull(p ComposeProject) (Cmd, error) {
	return composeCmd(p, time.Hour, "--file", p.PinFile(), "pull", "--quiet")
}

func RestoreUp(p ComposeProject) (Cmd, error) {
	return composeCmd(p, 20*time.Minute, "--file", p.PinFile(), "up", "--detach", "--remove-orphans", "--pull", "never")
}

// ComposeLocalUp stellt entfernte Container ohne Versionswechsel per Pull wieder her.
func ComposeLocalUp(p ComposeProject) (Cmd, error) {
	return composeCmd(p, 20*time.Minute, "up", "--detach", "--remove-orphans", "--pull", "never")
}

// ComposeDown entfernt die Container einer App. Volumes und Images bleiben.
func ComposeDown(p ComposeProject) (Cmd, error) {
	return composeCmd(p, 10*time.Minute, "down", "--remove-orphans")
}

// ComposeAction startet, stoppt oder startet eine App neu.
func ComposeAction(p ComposeProject, action string) (Cmd, error) {
	if action != "start" && action != "stop" && action != "restart" {
		return Cmd{}, invalid("unbekannte App-Aktion %q", action)
	}
	return composeCmd(p, 10*time.Minute, action)
}

// ComposeConfig liefert die aufgelöste Compose-Datei als JSON (nur lesend).
func ComposeConfig(p ComposeProject) (Cmd, error) {
	return composeCmd(p, time.Minute, "config", "--format", "json")
}

// ComposePs liefert den Zustand der Container als JSON (eine Zeile je Container).
func ComposePs(p ComposeProject) (Cmd, error) {
	return composeCmd(p, time.Minute, "ps", "--all", "--no-trunc", "--format", "json")
}

// ComposeLogs liefert die letzten Zeilen der Protokolle.
func ComposeLogs(p ComposeProject, lines int) (Cmd, error) {
	if lines < 1 || lines > 5000 {
		return Cmd{}, invalid("Zeilenzahl außerhalb von 1–5000")
	}
	return composeCmd(p, time.Minute, "logs", "--no-color", "--timestamps", "--tail", strconv.Itoa(lines))
}

// imageRefRe begrenzt Image-Angaben für "docker image inspect" (Name, Tag,
// Digest – kein Schalter, keine Leerzeichen).
var imageRefRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@+-]{0,254}$`)

// ImageInspectFormat ist die feste Ausgabe von ImageInspect (JSON je Zeile).
const ImageInspectFormat = "{{json .}}"

// ImageInspect liest die Angaben eines lokalen Images (RepoDigests,
// Labels) – nur lesend.
func ImageInspect(ref string) (Cmd, error) {
	if !imageRefRe.MatchString(ref) {
		return Cmd{}, invalid("ungültiges Image %q", ref)
	}
	return newCmd(Docker, time.Minute, "image", "inspect", "--format", ImageInspectFormat, ref)
}

// ImagePrune entfernt nur verwaiste (dangling) Images, z. B. die alte
// Fassung nach einem App-Update. Benannte Images bleiben.
func ImagePrune() Cmd {
	return mustCmd(Docker, 10*time.Minute, "image", "prune", "--force")
}

// DockerVersion prüft, ob Docker läuft.
func DockerVersion() Cmd {
	return mustCmd(Docker, defaultTimout, "version", "--format", "{{.Server.Version}}")
}

// Feste Ausgaben für App-Liste und Verbrauchsanzeige (JSON je Zeile). Befehl,
// Umgebung und übrige Labels der Container werden bewusst nicht gelesen.
const (
	ContainerListFormat  = `{"id":{{json .ID}},"name":{{json .Names}},"image":{{json .Image}},"state":{{json .State}},"status":{{json .Status}},"project":{{json (.Label "com.docker.compose.project")}},"networks":{{json .Networks}}}`
	ContainerStatsFormat = `{"id":{{json .ID}},"cpu":{{json .CPUPerc}},"mem":{{json .MemUsage}},"pids":{{json .PIDs}},"net":{{json .NetIO}},"block":{{json .BlockIO}}}`
)

// MaxStatsContainers begrenzt die Container je ContainerStats (maxArgs).
const MaxStatsContainers = 200

// containerIDRe: nur vollständige IDs, keine Namen und keine Schalter.
var containerIDRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

var (
	// Beide Labels zusammen: dieselbe Auswahl wie "docker compose ps --all".
	containerListArgs = []string{"ps", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project",
		"--filter", "label=com.docker.compose.config-hash", "--format", ContainerListFormat}
	containerStatsArgs = []string{"stats", "--no-stream", "--no-trunc", "--format", ContainerStatsFormat}
)

const containerImageFormat = "{{.Image}}"

// ContainerImage liest nur die lokale Image-ID eines bestimmten Containers.
func ContainerImage(id string) (Cmd, error) {
	if !containerIDRe.MatchString(id) {
		return Cmd{}, invalid("ungültige Container-ID")
	}
	return newCmd(Docker, time.Minute, "container", "inspect", "--format", containerImageFormat, id)
}

// ContainerList listet die Container aller Compose-Projekte (nur lesend).
func ContainerList() Cmd {
	return mustCmd(Docker, 10*time.Second, slices.Clone(containerListArgs)...)
}

// ContainerStats misst CPU und Arbeitsspeicher der genannten Container einmal
// (nur lesend). Ohne IDs würde Docker alle Container messen – daher ein Fehler.
func ContainerStats(ids []string) (Cmd, error) {
	if !validStatsIDs(ids) {
		return Cmd{}, invalid("ungültige Container-IDs")
	}
	return newCmd(Docker, 10*time.Second, slices.Concat(containerStatsArgs, ids)...)
}

func validStatsIDs(ids []string) bool {
	return len(ids) > 0 && len(ids) <= MaxStatsContainers &&
		!slices.ContainsFunc(ids, func(id string) bool { return !containerIDRe.MatchString(id) })
}
