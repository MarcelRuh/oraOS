package sysexec

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrInvalid kennzeichnet einen ungültigen Parameter für einen Systembefehl.
var ErrInvalid = errors.New("ungültiger Parameter")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// ByIDDir ist der einzige Ordner, über den Platten angesprochen werden (Regel 3).
const ByIDDir = "/dev/disk/by-id/"

var (
	byIDRe = regexp.MustCompile(`^/dev/disk/by-id/[A-Za-z0-9._:+-]+$`)
	partRe = regexp.MustCompile(`-part[0-9]+$`)
)

// ByID ist ein geprüfter Pfad /dev/disk/by-id/… auf eine ganze Platte.
// Ob der Pfad wirklich auf eine ganze Platte zeigt, prüft das Paket disks
// zur Laufzeit; hier wird nur die Form geprüft (Regel 3).
type ByID string

// ParseByID prüft die Form eines by-id-Pfads. Partitionen (-partN), "." und
// ".." sowie alles außerhalb von /dev/disk/by-id/ werden abgelehnt.
func ParseByID(s string) (ByID, error) {
	if len(s) > 255 || !byIDRe.MatchString(s) {
		return "", invalid("Plattenpfad %q ist kein /dev/disk/by-id/-Pfad", s)
	}
	name := strings.TrimPrefix(s, ByIDDir)
	if name == "." || name == ".." {
		return "", invalid("Plattenpfad %q ist ungültig", s)
	}
	if partRe.MatchString(name) {
		return "", invalid("Plattenpfad %q zeigt auf eine Partition, erlaubt sind nur ganze Platten", s)
	}
	return ByID(s), nil
}

// Name liefert den Teil nach /dev/disk/by-id/.
func (b ByID) Name() string { return strings.TrimPrefix(string(b), ByIDDir) }

func (b ByID) String() string { return string(b) }

// PoolName ist ein geprüfter ZFS-Poolname (Regel 6).
type PoolName string

var poolRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// Von ZFS reservierte Namen und Namensanfänge (zpool-create(8)).
var poolReservedPrefixes = []string{"mirror", "raidz", "draid", "spare"}

var poolReserved = map[string]bool{
	"log": true, "cache": true, "special": true, "dedup": true,
}

// Namen, die mit Ordnern im Wurzelverzeichnis kollidieren würden.
var poolTopLevel = map[string]bool{
	"bin": true, "boot": true, "dev": true, "etc": true, "home": true,
	"lib": true, "lib32": true, "lib64": true, "libx32": true, "lost-found": true,
	"media": true, "mnt": true, "opt": true, "proc": true, "root": true,
	"run": true, "sbin": true, "srv": true, "sys": true, "tmp": true,
	"usr": true, "var": true,
}

var solarisDevRe = regexp.MustCompile(`^c[0-9]`)

// ParsePoolName prüft einen Poolnamen: Kleinbuchstaben, Ziffern, "_" und "-",
// beginnt mit einem Buchstaben, höchstens 32 Zeichen, kein reservierter Name.
func ParsePoolName(s string) (PoolName, error) {
	if !poolRe.MatchString(s) {
		return "", invalid("Poolname %q: erlaubt sind 1–32 Zeichen a–z, 0–9, _ und -, beginnend mit einem Buchstaben", s)
	}
	for _, p := range poolReservedPrefixes {
		if strings.HasPrefix(s, p) {
			return "", invalid("Poolname %q ist von ZFS reserviert", s)
		}
	}
	if poolReserved[s] || solarisDevRe.MatchString(s) {
		return "", invalid("Poolname %q ist von ZFS reserviert", s)
	}
	if poolTopLevel[s] {
		return "", invalid("Poolname %q kollidiert mit einem Systemordner", s)
	}
	return PoolName(s), nil
}

func (p PoolName) String() string { return string(p) }

// VdevKind ist der Typ einer Plattengruppe im Pool.
type VdevKind string

const (
	VdevSingle VdevKind = "single" // eine einzelne Platte ohne Redundanz
	VdevMirror VdevKind = "mirror"
	VdevRaidZ1 VdevKind = "raidz1"
	VdevRaidZ2 VdevKind = "raidz2"
)

// MinDisks ist die kleinste erlaubte Plattenzahl je Gruppe (ARCHITECTURE.md §8.1).
func (k VdevKind) MinDisks() int {
	switch k {
	case VdevSingle:
		return 1
	case VdevMirror:
		return 2
	case VdevRaidZ1:
		return 3
	case VdevRaidZ2:
		return 4
	}
	return 0
}

// MaxDisksPerVdev begrenzt Gruppen auf eine vernünftige Breite.
const MaxDisksPerVdev = 24

// Vdev ist eine Plattengruppe (ein Top-Level-vdev).
type Vdev struct {
	Kind  VdevKind `json:"kind"`
	Disks []ByID   `json:"disks"`
}

// CreateOptions sind die einstellbaren Teile von zpool create. Alle anderen
// Eigenschaften sind fest (ARCHITECTURE.md §8.1).
type CreateOptions struct {
	Ashift   int  `json:"ashift"`   // 9–16, Standard 12
	Autotrim bool `json:"autotrim"` // an, wenn alle Platten SSDs sind
	// Force setzt "zpool create -f". Nur der Plan setzt es, und nur wenn die
	// Vorschau ausdrücklich einen Löschschritt enthält oder Platten einer
	// Gruppe verschieden groß sind (ZFS verlangt dann -f). Belegte Platten
	// schützt -f nicht – das prüfen Regel 1 und 4 unmittelbar vorher.
	Force bool `json:"force"`
}

// MountRoot ist der Elternordner aller Pool-Einhängepunkte.
const MountRoot = "/mnt/"

func validateVdevs(vdevs []Vdev) error {
	if len(vdevs) == 0 {
		return invalid("keine Plattengruppe angegeben")
	}
	if len(vdevs) > 64 {
		return invalid("zu viele Plattengruppen")
	}
	seen := map[ByID]bool{}
	kind := vdevs[0].Kind
	for i, v := range vdevs {
		if v.Kind != kind {
			return invalid("alle Plattengruppen müssen denselben Typ haben")
		}
		min := v.Kind.MinDisks()
		if min == 0 {
			return invalid("unbekannter Gruppentyp %q", v.Kind)
		}
		if v.Kind == VdevSingle && len(v.Disks) != 1 {
			return invalid("Gruppe %d: Einzelplatte braucht genau eine Platte", i+1)
		}
		if len(v.Disks) < min {
			return invalid("Gruppe %d: %s braucht mindestens %d Platten", i+1, v.Kind, min)
		}
		if len(v.Disks) > MaxDisksPerVdev {
			return invalid("Gruppe %d: höchstens %d Platten", i+1, MaxDisksPerVdev)
		}
		for _, d := range v.Disks {
			if _, err := ParseByID(string(d)); err != nil {
				return err
			}
			if seen[d] {
				return invalid("Platte %s ist doppelt angegeben", d)
			}
			seen[d] = true
		}
	}
	return nil
}
