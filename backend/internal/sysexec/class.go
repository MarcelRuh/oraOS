package sysexec

import (
	"slices"
	"strings"
)

// Class ordnet einen Befehl nach seiner Wirkung ein. Sie wird immer aus
// Programm und Argumenten berechnet, nie gespeichert oder vom Aufrufer gesetzt.
type Class int

const (
	// ReadOnly liest nur; läuft ohne Freigabe.
	ReadOnly Class = iota
	// Change verändert Zustand, ohne vorhandene Daten zu löschen (Ordner
	// anlegen, Dienst neu starten, Benutzer anlegen …). Braucht eine Freigabe
	// mit Prüffunktion (Plan oder einzelne Operation).
	Change
	// Destroy kann Daten unwiderruflich löschen oder Platten belegen. Läuft
	// nur im Rahmen eines bestätigten Plans (Regel 2).
	Destroy
)

func (c Class) String() string {
	switch c {
	case ReadOnly:
		return "read"
	case Change:
		return "change"
	default:
		return "destroy"
	}
}

// classify ist die Positivliste der Befehlsformen. Alles, was hier nicht
// ausdrücklich als lesend oder ändernd erkannt wird, gilt als zerstörend
// (fail closed).
func classify(p Program, args []string) Class {
	first := ""
	if len(args) > 0 {
		first = args[0]
	}
	switch p {
	case dataCopy:
		if validDataArgs(args) {
			return Change
		}
	case dcmiTool:
		if slices.Equal(args, dcmiArgs()) {
			return ReadOnly
		}
	case ssStats:
		if slices.Equal(args, tcpArgs()) {
			return ReadOnly
		}
	case arpProbe:
		if validARPProbe(args) {
			return ReadOnly
		}
	case Ethtool:
		if len(args) == 4 && first == "-s" && args[1] != "lo" && energyNIC.MatchString(args[1]) && args[2] == "wol" && (args[3] == "g" || args[3] == "d") {
			return Change
		}
	case Hdparm:
		if len(args) == 3 && first == "-S" && slices.Contains([]string{"0", "120", "240", "241", "242"}, args[1]) {
			if _, err := ParseByID(args[2]); err == nil {
				return Change
			}
		}
	case Lsblk, Findmnt:
		return ReadOnly
	case Udevadm:
		if first == "settle" {
			return ReadOnly
		}
	case Zpool:
		if first == "import" && len(args) == 1 {
			return ReadOnly
		}
		switch first {
		case "status", "list", "get", "version":
			return ReadOnly
		case "scrub", "online", "clear":
			return Change
		}
	case Zfs:
		switch first {
		case "list", "get", "version":
			return ReadOnly
		case "create", "snapshot", "set":
			return Change
		case "destroy":
			// Automatische Schnappschüsse ohne Rekursion dürfen von der
			// Aufbewahrung gelöscht werden (ARCHITECTURE.md §4.3).
			if len(args) == 2 && isAutoSnapshot(args[1]) {
				return Change
			}
		}
	case Wipefs:
		if slices.Contains(args, "--no-act") && !slices.Contains(args, "--all") && !slices.Contains(args, "-a") {
			return ReadOnly
		}
	case Smartctl:
		return classifySmartctl(args)
	case Useradd:
		if slices.Contains(args, "-M") && hasPair(args, "-s", NologinShell) && !slices.Contains(args, "-o") {
			return Change
		}
	case Userdel:
		if len(args) == 1 && !strings.HasPrefix(first, "-") {
			return Change
		}
	case Smbpasswd:
		switch {
		case len(args) == 3 && first == "-s" && args[1] == "-a":
			return Change
		case len(args) == 2 && (first == "-e" || first == "-d" || first == "-x"):
			return Change
		}
	case Smbcontrol:
		if len(args) == 2 && first == "smbd" && args[1] == "reload-config" {
			return Change
		}
		if len(args) == 3 && first == "smbd" && args[1] == "close-share" && shareNameRe.MatchString(args[2]) {
			return Change
		}
	case Systemctl:
		if len(args) == 1 && first == "daemon-reload" {
			return Change
		}
		if vmLimits(args) {
			return Change
		}
		switch first {
		case "is-active", "show", "status":
			return ReadOnly
		case "reboot", "poweroff":
			if len(args) == 1 {
				return Change
			}
		case "start", "stop", "restart", "reload", "try-restart", "reload-or-restart", "enable", "disable":
			unit := args[len(args)-1]
			plain := len(args) == 2
			// Nach einer Wiederherstellung startet orad sich selbst asynchron neu.
			noBlock := len(args) == 3 && args[1] == "--no-block" &&
				(first == "start" || first == "restart" && unit == "orad")
			// Sofortiges Abschalten einer VM bleibt Destroy (bestätigter Plan).
			if plain && (first == "start" || first == "stop") && cloudUnit.MatchString(unit) {
				return Change
			}
			if plain && first == "start" && vmUnit.MatchString(unit) {
				return Change
			}
			if (plain || noBlock) && AllowedUnit(unit) {
				return Change
			}
		}
	case Hostnamectl:
		switch {
		case first == "status" || (first == "hostname" && len(args) == 1):
			return ReadOnly
		case first == "set-hostname":
			return Change
		}
	case Timedatectl:
		switch first {
		case "show", "status", "list-timezones":
			return ReadOnly
		case "set-timezone":
			return Change
		}
	case Docker:
		return classifyDocker(args)
	case Rclone:
		if slices.Equal(args, []string{"obscure", "-"}) {
			return ReadOnly
		}
	case Cryptsetup:
		if luksArgs(args) {
			return Change
		}
	case Mount:
		if externalMountArgs(args) || luksMountArgs(args) {
			return Change
		}
		return classifyMount(args)
	case Umount:
		if len(args) == 2 && first == "--" && externalTarget(args[1]) {
			return Change
		}
		return classifyUmount(args)
	}
	return Destroy
}

var smartctlReadArgs = map[string]bool{
	"--json=c": true, "--all": true, "--info": true, "--health": true,
	"--nocheck=standby": true, "--xall": true,
}

func classifySmartctl(args []string) Class {
	read := true
	for _, a := range args {
		if !(smartctlReadArgs[a] || strings.HasPrefix(a, ByIDDir)) {
			read = false
			break
		}
	}
	if read {
		return ReadOnly
	}
	if len(args) == 3 && args[0] == "-t" && (args[1] == "short" || args[1] == "long") && strings.HasPrefix(args[2], ByIDDir) {
		return Change
	}
	return Destroy
}

// composeFlagsWithValue sind die globalen Compose-Schalter, die oraOS setzt.
var composeFlagsWithValue = map[string]bool{
	"--project-name": true, "--project-directory": true, "--file": true, "--env-file": true,
}

func classifyDocker(args []string) Class {
	if len(args) == 0 {
		return Destroy
	}
	if dockerReadOnly(args) {
		return ReadOnly
	}
	if containerChange(args) || trialChange(args) {
		return Change
	}
	switch args[0] {
	case "version", "info":
		if len(args) == 1 || (len(args) == 3 && args[1] == "--format") {
			return ReadOnly
		}
		return Destroy
	case "ps":
		if slices.Equal(args, containerListArgs) {
			return ReadOnly
		}
		return Destroy
	case "stats":
		if n := len(containerStatsArgs); len(args) > n && slices.Equal(args[:n], containerStatsArgs) && validStatsIDs(args[n:]) {
			return ReadOnly
		}
		return Destroy
	case "container":
		if len(args) == 5 && args[1] == "inspect" && args[2] == "--format" && args[3] == containerImageFormat && containerIDRe.MatchString(args[4]) {
			return ReadOnly
		}
		return Destroy
	case "image":
		switch {
		case len(args) == 5 && args[1] == "inspect" && args[2] == "--format" && args[3] == ImageInspectFormat && imageRefRe.MatchString(args[4]):
			return ReadOnly
		case len(args) == 5 && args[1] == "prune" && args[2] == "--force" && args[3] == "--filter" && args[4] == "until=168h":
			return Change
		case len(args) == 3 && args[1] == "prune" && args[2] == "--force":
			// Nur verwaiste Images (ohne -a): benannte bleiben erhalten.
			return Change
		}
		return Destroy
	case "compose":
	default:
		return Destroy
	}
	i := 1
	for i < len(args) && composeFlagsWithValue[args[i]] {
		i += 2
	}
	if i >= len(args) {
		return Destroy
	}
	if len(args) == i+3 && args[i] == "--progress" && (args[i+1] == "json" || args[i+1] == "plain") && args[i+2] == "pull" {
		return Change
	}
	sub, rest := args[i], args[i+1:]
	switch sub {
	case "ps", "logs", "config", "images", "top":
		return ReadOnly
	case "up", "pull", "start", "stop", "restart", "create":
		return Change
	case "down":
		for _, a := range rest {
			if a == "-v" || a == "--volumes" || strings.HasPrefix(a, "--rmi") {
				return Destroy
			}
		}
		return Change
	}
	return Destroy
}

func hasPair(args []string, k, v string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == k && args[i+1] == v {
			return true
		}
	}
	return false
}

// AutoSnapshotPrefix kennzeichnet Schnappschüsse der Aufbewahrungsregeln.
const AutoSnapshotPrefix = "oraos-auto-"

func isAutoSnapshot(s string) bool {
	ds, label, ok := strings.Cut(s, "@")
	if !ok || strings.HasPrefix(ds, "-") {
		return false
	}
	if _, err := ParseDatasetName(ds); err != nil {
		return false
	}
	return strings.HasPrefix(label, AutoSnapshotPrefix) && snapLabelRe.MatchString(label)
}
