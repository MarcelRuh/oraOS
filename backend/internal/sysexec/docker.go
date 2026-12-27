package sysexec

import (
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Feste Ausgaben der Docker-Übersicht (JSON je Zeile). Absichtlich ohne
// Umgebung, Startbefehl, Treiber-Optionen und übrige Labels: Dort stehen oft
// Passwörter, die niemand über die Oberfläche bekommen soll.
const (
	DockerContainersFormat = `{"id":{{json .ID}},"name":{{json .Names}},"image":{{json .Image}},"state":{{json .State}},"status":{{json .Status}},"project":{{json (.Label "com.docker.compose.project")}},"service":{{json (.Label "com.docker.compose.service")}},"networks":{{json .Networks}},"mounts":{{json .Mounts}},"ports":{{json .Ports}},"created":{{json .CreatedAt}}}`
	DockerImagesFormat     = `{"id":{{json .ID}},"repository":{{json .Repository}},"tag":{{json .Tag}},"size":{{json .Size}},"created":{{json .CreatedAt}}}`
	DockerVolumesFormat    = `{"name":{{json .Name}},"driver":{{json .Driver}},"project":{{json (.Label "com.docker.compose.project")}}}`
	DockerNetworksFormat   = `{"id":{{json .ID}},"name":{{json .Name}},"driver":{{json .Driver}},"scope":{{json .Scope}},"internal":{{json .Internal}},"project":{{json (.Label "com.docker.compose.project")}}}`
	// ContainerDetailsFormat: Image-ID, Neustart-Regel und Ende je Container.
	ContainerDetailsFormat = `{"id":{{json .Id}},"image":{{json .Image}},"restart":{{json .HostConfig.RestartPolicy.Name}},"restartCount":{{json .RestartCount}},"exitCode":{{json .State.ExitCode}},"oomKilled":{{json .State.OOMKilled}},"startedAt":{{json .State.StartedAt}}}`
)

// Arten von Docker-Objekten.
const (
	DockerContainer = "container"
	DockerImage     = "image"
	DockerVolume    = "volume"
	DockerNetwork   = "network"
)

var dockerListArgs = map[string][]string{
	DockerContainer: {"ps", "--all", "--no-trunc", "--format", DockerContainersFormat},
	DockerImage:     {"image", "ls", "--no-trunc", "--format", DockerImagesFormat},
	DockerVolume:    {"volume", "ls", "--format", DockerVolumesFormat},
	DockerNetwork:   {"network", "ls", "--no-trunc", "--format", DockerNetworksFormat},
}

var (
	containerDetailsArgs = []string{"container", "inspect", "--format", ContainerDetailsFormat}
	imageIDRe            = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	volumeNameRe         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)
	containerLogsArgs    = []string{"container", "logs", "--timestamps", "--tail"}
)

// MaxContainerLogLines begrenzt die Zeilen von ContainerLogs.
const MaxContainerLogLines = 1000

// DockerList listet alle Objekte einer Art (nur lesend).
func DockerList(kind string) (Cmd, error) {
	args, ok := dockerListArgs[kind]
	if !ok {
		return Cmd{}, invalid("unbekannte Docker-Art %q", kind)
	}
	return newCmd(Docker, 30*time.Second, slices.Clone(args)...)
}

// ContainerDetails liest feste Angaben der genannten Container (nur lesend).
func ContainerDetails(ids []string) (Cmd, error) {
	if !validStatsIDs(ids) {
		return Cmd{}, invalid("ungültige Container-IDs")
	}
	return newCmd(Docker, 30*time.Second, slices.Concat(containerDetailsArgs, ids)...)
}

// ContainerLogs liest die letzten Zeilen eines Containers (nur lesend).
func ContainerLogs(id string, lines int) (Cmd, error) {
	if !containerIDRe.MatchString(id) || lines < 1 || lines > MaxContainerLogLines {
		return Cmd{}, invalid("ungültige Container-ID oder Zeilenzahl")
	}
	return newCmd(Docker, 30*time.Second, slices.Concat(containerLogsArgs, []string{strconv.Itoa(lines), id})...)
}

// ContainerAction startet, stoppt oder startet einen einzelnen Container neu.
func ContainerAction(id, action string) (Cmd, error) {
	if !containerIDRe.MatchString(id) {
		return Cmd{}, invalid("ungültige Container-ID")
	}
	if action != "start" && action != "stop" && action != "restart" {
		return Cmd{}, invalid("unbekannte Container-Aktion %q", action)
	}
	return newCmd(Docker, 2*time.Minute, "container", action, id)
}

// DockerRemove entfernt genau ein Objekt – ohne --force und ohne --volumes.
// Docker lehnt damit laufende Container sowie benutzte Images, Volumes und
// Netzwerke selbst ab. Klasse Destroy: nur mit bestätigter Vorschau.
func DockerRemove(kind, ref string) (Cmd, error) {
	ok := false
	switch kind {
	case DockerContainer, DockerNetwork:
		ok = containerIDRe.MatchString(ref)
	case DockerImage:
		ok = imageIDRe.MatchString(ref) || imageRefRe.MatchString(ref)
	case DockerVolume:
		ok = volumeNameRe.MatchString(ref)
	}
	if !ok {
		return Cmd{}, invalid("ungültiges Docker-Objekt %q %q", kind, ref)
	}
	return newCmd(Docker, 5*time.Minute, kind, "rm", ref)
}

// ComposeCreate legt die Container einer angehaltenen App mit geänderten
// Einstellungen neu an, ohne sie zu starten und ohne Images zu laden. Mit
// pinned gelten die festgehaltenen Images aus PinFile (siehe RestoreUp).
func ComposeCreate(p ComposeProject, pinned bool) (Cmd, error) {
	sub := []string{"up", "--no-start", "--remove-orphans", "--pull", "never"}
	if pinned {
		sub = append([]string{"--file", p.PinFile()}, sub...)
	}
	return composeCmd(p, 20*time.Minute, sub...)
}

// dockerReadOnly erkennt die festen Abfragen dieser Datei.
func dockerReadOnly(args []string) bool {
	for _, l := range dockerListArgs {
		if slices.Equal(args, l) {
			return true
		}
	}
	if n := len(containerDetailsArgs); len(args) > n && slices.Equal(args[:n], containerDetailsArgs) {
		return validStatsIDs(args[n:])
	}
	if n := len(containerLogsArgs); len(args) == n+2 && slices.Equal(args[:n], containerLogsArgs) {
		lines, err := strconv.Atoi(args[n])
		return err == nil && lines > 0 && lines <= MaxContainerLogLines && containerIDRe.MatchString(args[n+1])
	}
	return false
}

// containerChange erkennt Start, Stopp und Neustart eines Containers.
func containerChange(args []string) bool {
	return len(args) == 3 && args[0] == "container" && containerIDRe.MatchString(args[2]) &&
		(args[1] == "start" || args[1] == "stop" || args[1] == "restart")
}
