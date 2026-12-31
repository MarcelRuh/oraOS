// Package disks erkennt die Platten des Systems und setzt dabei die Regeln
// 1 (Systemplatte gesperrt), 3 (nur /dev/disk/by-id), 4 (Fingerabdruck)
// und 5 („enthält Daten“) durch. Im Zweifel ist eine Platte gesperrt.
package disks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"oraos/internal/sysexec"
)

// Role sagt, ob eine Platte für neue Pools verwendet werden darf.
type Role string

const (
	RoleAvailable Role = "available" // frei verwendbar (ggf. mit Löschschritt)
	RoleSystem    Role = "system"    // trägt das Betriebssystem – nie verwendbar
	RoleInUse     Role = "in_use"    // eingehängt, in einem Pool oder RAID/LVM
	RoleBlocked   Role = "blocked"   // nicht eindeutig prüfbar – gesperrt
)

// Disk ist eine erkannte ganze Platte.
type Disk struct {
	Encrypted  []USBVolume `json:"-"`
	USB        []USBVolume `json:"-"`
	ByID       string      `json:"byId"`    // gewählter /dev/disk/by-id/…-Pfad, leer wenn keiner
	DevPath    string      `json:"devPath"` // Kernel-Pfad, nur zur Anzeige (/dev/sda)
	Serial     string      `json:"serial"`  // Hersteller-Seriennummer
	WWN        string      `json:"wwn,omitempty"`
	Model      string      `json:"model"`
	Vendor     string      `json:"vendor,omitempty"`
	SizeBytes  uint64      `json:"sizeBytes"`
	Rotational bool        `json:"rotational"`
	Transport  string      `json:"transport,omitempty"` // sata, nvme, usb, …
	Removable  bool        `json:"removable"`
	Role       Role        `json:"role"`
	// Reasons erklärt in Alltagssprache, warum die Platte nicht frei ist.
	Reasons []string `json:"reasons,omitempty"`
	// HasData: Partitionstabelle, Dateisystem, RAID- oder ZFS-Kennung gefunden.
	HasData   bool     `json:"hasData"`
	DataHints []string `json:"dataHints,omitempty"`
	// LayoutID binds a local plan to the device tree and detected signatures.
	// Empty unless the full signature scan succeeded. Never supplied by clients.
	LayoutID string `json:"-"`
	// Pool ist der importierte Pool, zu dem die Platte gehört.
	Pool string `json:"pool,omitempty"`
	// DevIdentity: Entwicklungsmodus, WWN ersetzt die fehlende Seriennummer.
	DevIdentity bool `json:"devIdentity,omitempty"`

	kname string
}

// Available meldet, ob die Platte für einen neuen Pool gewählt werden darf.
func (d *Disk) Available() bool { return d.Role == RoleAvailable }

// SSD meldet, ob die Platte nicht rotierend ist.
func (d *Disk) SSD() bool { return !d.Rotational }

// Identity ist der Text, den Nutzer zur Bestätigung eintippen (Regel 2):
// die Seriennummer, im Entwicklungsmodus ersatzweise die WWN.
func (d *Disk) Identity() string {
	if d.Serial != "" {
		return d.Serial
	}
	if d.DevIdentity {
		return d.WWN
	}
	return ""
}

// Label ist eine kurze Beschreibung für Vorschau und Audit-Log.
func (d *Disk) Label() string {
	model := strings.TrimSpace(d.Model)
	if model == "" {
		model = "Platte"
	}
	id := d.Identity()
	if id == "" {
		return model
	}
	return model + " (" + id + ")"
}

// Fingerprint ist die Identität einer Platte zum Zeitpunkt der Vorschau
// (Regel 4).
type Fingerprint struct {
	ByID      string `json:"byId"`
	Serial    string `json:"serial"`
	SizeBytes uint64 `json:"sizeBytes"`
	WWN       string `json:"wwn,omitempty"`
}

// Fingerprint liefert den Fingerabdruck der Platte.
func (d *Disk) Fingerprint() Fingerprint {
	return Fingerprint{ByID: d.ByID, Serial: d.Serial, SizeBytes: d.SizeBytes, WWN: d.WWN}
}

// Inventory ist das Ergebnis einer Inventur.
type Inventory struct {
	Disks     []*Disk   `json:"disks"`
	ScannedAt time.Time `json:"scannedAt"`
	// SystemPools sind ZFS-Pools, auf denen das System selbst liegt.
	SystemPools []string `json:"systemPools,omitempty"`
	// FailClosed: Die Systemprüfung war nicht vollständig möglich, alle
	// Platten sind gesperrt. Warnings nennt den Grund.
	FailClosed bool     `json:"failClosed"`
	Warnings   []string `json:"warnings,omitempty"`
	// ZFSAvailable: zpool ist installiert und antwortet.
	ZFSAvailable bool `json:"zfsAvailable"`
	// ZFSDataBytes ist die Rohkapazität der Datengeräte aller importierten
	// Pools, einschließlich Spiegelung und Parität. 0 heißt: kein Pool oder
	// nicht verlässlich bestimmbar. Nur intern, nicht in der API.
	ZFSDataBytes uint64 `json:"-"`
	// Container ist die Container-Art (z. B. "lxc"), wenn oraOS in einem
	// Container läuft. Dann verwaltet der Host die Platten: alle gesperrt.
	Container string `json:"container,omitempty"`
	// Stable codes for the update report. Warnings can include device paths
	// and command errors and must never be copied into that report.
	checkReasons []string
}

// CheckReasons puts safety locks first, even if an optional tool is missing.
func (inv *Inventory) CheckReasons() []string {
	if inv.Container != "" {
		return []string{"container"}
	}
	if inv.FailClosed && len(inv.checkReasons) == 0 {
		return []string{"drive_lock"}
	}
	return inv.checkReasons
}

// ContainerReason steht an jeder Platte, wenn oraOS im Container läuft.
const ContainerReason = "oraOS läuft in einem Container – diese Platte verwaltet der Host."

// Lookup sucht eine Platte über ihren by-id-Pfad.
func (inv *Inventory) Lookup(byID string) (*Disk, bool) {
	for _, d := range inv.Disks {
		if d.ByID != "" && d.ByID == byID {
			return d, true
		}
	}
	return nil, false
}

// Fehler, die Pläne und Freigaben auswerten.
var (
	// ErrChanged ist die Meldung aus Regel 4.
	ErrChanged = errors.New("Die Platte wurde in der Zwischenzeit getauscht oder abgezogen.")
	// ErrNotAvailable: Die Platte ist (inzwischen) gesperrt oder belegt.
	ErrNotAvailable = errors.New("Die Platte ist nicht (mehr) frei verwendbar.")
	// ErrUnknownDisk: Kein Gerät mit diesem by-id-Pfad bekannt.
	ErrUnknownDisk = errors.New("Diese Platte ist nicht bekannt.")
)

// Match prüft, ob alle Fingerabdrücke noch auf dieselben Platten passen
// (Regel 4): gleicher by-id-Pfad, gleiche Seriennummer, Größe und WWN.
func (inv *Inventory) Match(fps []Fingerprint) error {
	if len(fps) == 0 {
		return errors.New("keine Platten im Plan")
	}
	for _, fp := range fps {
		d, ok := inv.Lookup(fp.ByID)
		if !ok {
			return fmt.Errorf("%w (%s fehlt)", ErrChanged, fp.ByID)
		}
		if d.Serial != fp.Serial || d.SizeBytes != fp.SizeBytes || d.WWN != fp.WWN {
			return fmt.Errorf("%w (%s)", ErrChanged, fp.ByID)
		}
	}
	return nil
}

// RequireAvailable prüft, dass alle Platten frei verwendbar sind (Regel 1).
func (inv *Inventory) RequireAvailable(byIDs []string) error {
	if inv.Container != "" {
		return fmt.Errorf("%w oraOS läuft in einem Container (%s) – Platten verwaltet der Host", ErrNotAvailable, inv.Container)
	}
	if inv.FailClosed {
		return fmt.Errorf("%w Systemprüfung unvollständig: %s", ErrNotAvailable, strings.Join(inv.Warnings, "; "))
	}
	for _, id := range byIDs {
		d, ok := inv.Lookup(id)
		if !ok {
			return fmt.Errorf("%w (%s)", ErrUnknownDisk, id)
		}
		if !d.Available() {
			why := strings.Join(d.Reasons, "; ")
			return fmt.Errorf("%w %s: %s", ErrNotAvailable, d.Label(), why)
		}
	}
	return nil
}

// PermitCheck baut die Prüfung, die sysexec vor jedem verändernden Befehl
// aufruft (zweite Sicherung, Regel 1 und 4): Platten neu einlesen,
// Fingerabdrücke vergleichen, und jede Platte im Befehl muss zum Plan
// gehören und frei sein.
func (s *Scanner) PermitCheck(fps []Fingerprint) func(ctx context.Context, c sysexec.Cmd) error {
	allowed := map[string]bool{}
	for _, fp := range fps {
		allowed[fp.ByID] = true
	}
	return func(ctx context.Context, c sysexec.Cmd) error {
		inv, err := s.Identify(ctx)
		if err != nil {
			return err
		}
		if err := inv.Match(fps); err != nil {
			return err
		}
		var ids []string
		for _, d := range c.Devices() {
			if !allowed[string(d)] {
				return fmt.Errorf("Platte %s gehört nicht zu diesem Plan", d)
			}
			ids = append(ids, string(d))
		}
		return inv.RequireAvailable(ids)
	}
}
