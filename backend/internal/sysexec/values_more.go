package sysexec

import (
	"path/filepath"
	"regexp"
	"strings"
)

// NologinShell ist die Shell aller oraOS-Benutzerkonten (kein Anmelden am
// System, nur Samba).
const NologinShell = "/usr/sbin/nologin"

// AccountComment kennzeichnet von oraOS angelegte Linux-Konten.
const AccountComment = "oraOS"

// DatasetName ist ein ZFS-Dateisystem „pool/teil/teil“.
type DatasetName string

var (
	datasetPartRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,63}$`)
	snapLabelRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,79}$`)
	vdevRefRe     = regexp.MustCompile(`^([0-9]{1,20}|(mirror|raidz[1-3]?)-[0-9]{1,3})$`)
	hostnameRe    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	timezoneRe    = regexp.MustCompile(`^(UTC|[A-Z][A-Za-z_]+(/[A-Za-z0-9_+-]+){1,2})$`)
	accountRe     = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	projectRe     = regexp.MustCompile(`^oraos-[a-z0-9][a-z0-9-]{0,40}$`)
)

// Incus verwaltet diese zufällig benannten Teilbäume selbst, einschließlich
// interner Schnappschüsse, Abbilder und eingehängter Container.
var lxcRoot = regexp.MustCompile(`^[^/]+/oraos-lxc-[a-z2-7]{26}(/|$)`)

func LXCDataset(name string) bool { return lxcRoot.MatchString(name) }

// ParseDatasetName prüft einen Dataset-Namen (Pool plus 1–8 Teile).
func ParseDatasetName(s string) (DatasetName, error) {
	if LXCDataset(s) {
		return "", invalid("Dieser Speicherbereich ist für LXC reserviert")
	}
	if len(s) > 255 {
		return "", invalid("Dataset-Name zu lang")
	}
	parts := strings.Split(s, "/")
	if len(parts) > 9 {
		return "", invalid("Dataset-Name zu tief verschachtelt")
	}
	if _, err := ParsePoolName(parts[0]); err != nil {
		return "", err
	}
	for _, p := range parts[1:] {
		if !datasetPartRe.MatchString(p) {
			return "", invalid("ungültiger Dataset-Name %q", s)
		}
	}
	return DatasetName(s), nil
}

// Pool liefert den Pool-Anteil.
func (d DatasetName) Pool() PoolName {
	p, _, _ := strings.Cut(string(d), "/")
	return PoolName(p)
}

// IsPool meldet, ob das Dataset das Wurzel-Dateisystem des Pools ist.
func (d DatasetName) IsPool() bool { return !strings.Contains(string(d), "/") }

// SnapshotName ist „dataset@label“.
type SnapshotName string

// ParseSnapshotName prüft einen Schnappschuss-Namen.
func ParseSnapshotName(s string) (SnapshotName, error) {
	ds, label, ok := strings.Cut(s, "@")
	if !ok {
		return "", invalid("Schnappschuss-Name ohne @")
	}
	if _, err := ParseDatasetName(ds); err != nil {
		return "", err
	}
	if !snapLabelRe.MatchString(label) {
		return "", invalid("ungültige Schnappschuss-Bezeichnung %q", label)
	}
	return SnapshotName(s), nil
}

// Dataset liefert den Dataset-Anteil.
func (s SnapshotName) Dataset() DatasetName {
	ds, _, _ := strings.Cut(string(s), "@")
	return DatasetName(ds)
}

// Label liefert die Bezeichnung hinter dem @.
func (s SnapshotName) Label() string {
	_, l, _ := strings.Cut(string(s), "@")
	return l
}

// ValidSnapshotLabel prüft eine Schnappschuss-Bezeichnung.
func ValidSnapshotLabel(l string) bool { return snapLabelRe.MatchString(l) }

// VdevRef bezeichnet ein vorhandenes Gerät im Pool über seine GUID oder eine
// Gruppe über ihren Namen (mirror-0, raidz1-0). Pfade werden hier bewusst
// nicht angenommen: ZFS führt Partitionen, die Regel 3 nicht zulässt.
type VdevRef string

// ParseVdevRef prüft eine Gerätereferenz.
func ParseVdevRef(s string) (VdevRef, error) {
	if !vdevRefRe.MatchString(s) {
		return "", invalid("ungültige Gerätereferenz %q", s)
	}
	return VdevRef(s), nil
}

// ValidHostname prüft einen Rechnernamen (RFC 1123, nur Kleinbuchstaben).
func ValidHostname(s string) bool { return hostnameRe.MatchString(s) && s != "localhost" }

// ValidTimezone prüft die Form einer Zeitzone (Bereich/Ort).
func ValidTimezone(s string) bool {
	return timezoneRe.MatchString(s) && !strings.Contains(s, "..")
}

// ValidAccountName prüft einen Benutzernamen.
func ValidAccountName(s string) bool { return accountRe.MatchString(s) }

// ComposeProject ist eine App: Projektname und Ordner mit compose.yaml.
type ComposeProject struct {
	Name string // oraos-<id>
	Dir  string // absoluter Ordner, endet auf /apps/<id>
}

// ParseComposeProject prüft Name und Ordner einer App.
func ParseComposeProject(name, dir string) (ComposeProject, error) {
	if !projectRe.MatchString(name) {
		return ComposeProject{}, invalid("ungültiger App-Projektname %q", name)
	}
	id := strings.TrimPrefix(name, "oraos-")
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || strings.Contains(dir, "..") {
		return ComposeProject{}, invalid("App-Ordner muss ein sauberer absoluter Pfad sein")
	}
	if !strings.HasSuffix(dir, "/apps/"+id) {
		return ComposeProject{}, invalid("App-Ordner passt nicht zur App")
	}
	if !validUTF8Printable(dir) || strings.ContainsAny(dir, " \t'\"$`\\") {
		return ComposeProject{}, invalid("App-Ordner enthält unzulässige Zeichen")
	}
	return ComposeProject{Name: name, Dir: dir}, nil
}

// File liefert den Pfad der Compose-Datei.
func (p ComposeProject) File() string { return p.Dir + "/compose.yaml" }

// Units, die orad über systemctl steuern darf.
var allowedUnits = map[string]bool{
	"smbd": true, "nmbd": true, "avahi-daemon": true, "docker": true,
	"zfs-zed": true, "orad": true, "oraos-update.service": true, "oraos-packages.service": true,
	"oraos-network@apply.service": true, "oraos-network@rollback.service": true,
}

// AllowedUnit meldet, ob orad eine Unit steuern darf.
func AllowedUnit(u string) bool { return allowedUnits[u] }
