// Package sysexec ist die einzige Stelle, an der orad Systembefehle startet
// (Regel 6, ARCHITECTURE.md §4).
//
//   - Feste Tabelle Programm-ID → absoluter Pfad; ein Test stellt sicher, dass
//     kein Eintrag eine Shell ist.
//   - Befehle (Cmd) entstehen nur über die Bauer-Funktionen dieses Pakets mit
//     typisierten, geprüften Werten (ByID, PoolName, Vdev …). Es gibt keine
//     Funktion, die eine freie Argumentliste annimmt.
//   - Jedes Argument, das mit /dev/ beginnt, muss ein gültiger by-id-Pfad auf
//     eine ganze Platte sein (Regel 3). Einzige Ausnahme: die Installer-
//     Programme (wipefs, mkfs, mount) dürfen by-id-Partitionen der Zielplatte
//     ansprechen; sie zählen in Devices() als ihre Platte.
//   - Ob ein Befehl Daten verändert, berechnet das Paket selbst aus Programm
//     und Argumenten (nie gespeichert, nie vom Aufrufer gesetzt). Verändernde
//     Befehle laufen nur mit einer Freigabe im Kontext (WithPermit), deren
//     Prüfung unmittelbar vor dem Start erneut läuft (Regel 2 und 4).
//   - Kein Shell-Aufruf, Umgebung nur PATH und LC_ALL=C, Zeitlimit,
//     begrenzte Ausgabe.
package sysexec

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Program ist die ID eines erlaubten Programms.
type Program string

const (
	Lsblk    Program = "lsblk"
	Findmnt  Program = "findmnt"
	Wipefs   Program = "wipefs"
	Zpool    Program = "zpool"
	Zfs      Program = "zfs"
	Smartctl Program = "smartctl"
	Udevadm  Program = "udevadm"

	Useradd     Program = "useradd"
	Userdel     Program = "userdel"
	Smbpasswd   Program = "smbpasswd"
	Smbcontrol  Program = "smbcontrol"
	Systemctl   Program = "systemctl"
	Hostnamectl Program = "hostnamectl"
	Timedatectl Program = "timedatectl"
	Docker      Program = "docker"
	Rclone      Program = "rclone"
	dcmiTool    Program = "ipmitool"
	ssStats     Program = "ss"
	Ethtool     Program = "ethtool"
	arpProbe    Program = "systemd-run"
	Hdparm      Program = "hdparm"

	// Nur im separaten Terminaldienst, kein Cmd für die Verwaltungs-API.
	terminalLogin Program = "login"

	// Nur für den Installer (orad installer, Live-System).
	Sgdisk     Program = "sgdisk"
	MkfsFat    Program = "mkfs.fat"
	Mke2fs     Program = "mke2fs"
	Cryptsetup Program = "cryptsetup"
	Mount      Program = "mount"
	Umount     Program = "umount"
	Unsquashfs Program = "unsquashfs"
	Chroot     Program = "chroot"
)

// programs ist die Whitelist: Programm-ID → absoluter Pfad (Debian 13).
var programs = map[Program]string{
	Lsblk:    "/usr/bin/lsblk",
	Findmnt:  "/usr/bin/findmnt",
	Wipefs:   "/usr/sbin/wipefs",
	Mdadm:    "/usr/sbin/mdadm",
	Zpool:    "/usr/sbin/zpool",
	Zfs:      "/usr/sbin/zfs",
	Smartctl: "/usr/sbin/smartctl",
	Udevadm:  "/usr/bin/udevadm",

	Useradd:     "/usr/sbin/useradd",
	Userdel:     "/usr/sbin/userdel",
	Smbpasswd:   "/usr/bin/smbpasswd",
	Smbcontrol:  "/usr/bin/smbcontrol",
	Systemctl:   "/usr/bin/systemctl",
	Hostnamectl: "/usr/bin/hostnamectl",
	Timedatectl: "/usr/bin/timedatectl",
	Docker:      "/usr/bin/docker",
	Rclone:      "/usr/bin/rclone",
	dcmiTool:    "/usr/bin/ipmitool",
	ssStats:     "/usr/bin/ss",
	Ethtool:     "/usr/sbin/ethtool",
	arpProbe:    "/usr/bin/systemd-run",
	Hdparm:      "/usr/sbin/hdparm",

	terminalLogin: "/usr/bin/login",

	Sgdisk:     "/usr/sbin/sgdisk",
	MkfsFat:    "/usr/sbin/mkfs.fat",
	Mke2fs:     "/usr/sbin/mke2fs",
	dataCopy:   "/usr/bin/rsync",
	Cryptsetup: "/usr/sbin/cryptsetup",
	Mount:      "/usr/bin/mount",
	Umount:     "/usr/bin/umount",
	Unsquashfs: "/usr/bin/unsquashfs",
	Chroot:     "/usr/sbin/chroot",
}

// Programs liefert eine Kopie der Whitelist (für Tests und Diagnose).
func Programs() map[Program]string {
	out := make(map[Program]string, len(programs))
	for k, v := range programs {
		out[k] = v
	}
	return out
}

// Path liefert den festen Pfad eines Programms.
func (p Program) Path() (string, bool) {
	s, ok := programs[p]
	return s, ok
}

// Grenzen für gespeicherte oder übergebene Befehle.
const (
	maxArgs       = 256
	maxArgLen     = 4096
	minTimeout    = time.Second
	maxTimeout    = time.Hour
	defaultTimout = 30 * time.Second
)

// Cmd ist ein vollständig geprüfter Befehl. Der Nullwert ist ungültig.
type Cmd struct {
	prog    Program
	args    []string
	timeout time.Duration
	// stdin wird dem Prozess als Standardeingabe übergeben (nur für
	// vertrauliche Eingaben). Nie in String(), JSON oder Audit.
	stdin []byte
}

// Program liefert die Programm-ID.
func (c Cmd) Program() Program { return c.prog }

// Args liefert eine Kopie der Argumente.
func (c Cmd) Args() []string { return slices.Clone(c.args) }

// Timeout liefert das Zeitlimit.
func (c Cmd) Timeout() time.Duration { return c.timeout }

// Devices liefert alle Platten, die der Befehl anspricht. Partitionen
// (nur beim Installer erlaubt) zählen als ihre Platte.
func (c Cmd) Devices() []ByID {
	if c.prog == Mount && luksMountArgs(c.args) {
		return nil
	}
	var out []ByID
	for _, a := range c.args {
		if !strings.HasPrefix(a, "/dev/") || (c.prog == Mdadm && a == c.args[1]) {
			continue
		}
		if p, err := ParsePart(a); err == nil {
			out = append(out, p.Disk())
			continue
		}
		out = append(out, ByID(a))
	}
	return out
}

// Destructive meldet, ob der Befehl Daten oder Systemzustand verändern kann.
// Unbekannte Formen gelten als verändernd (fail closed).
func (c Cmd) Destructive() bool { return c.Class() != ReadOnly }

// Class liefert die Befehlsklasse (lesend, ändernd, zerstörend).
func (c Cmd) Class() Class { return classify(c.prog, c.args) }

// HasStdin meldet, ob der Befehl Daten über die Standardeingabe erhält.
func (c Cmd) HasStdin() bool { return len(c.stdin) > 0 }

// String zeigt den Befehl so, wie er in der Vorschau erscheint
// (Programm-ID, Argumente bei Bedarf in einfachen Anführungszeichen).
func (c Cmd) String() string {
	var b strings.Builder
	b.WriteString(string(c.prog))
	for _, a := range c.args {
		b.WriteByte(' ')
		b.WriteString(quote(a))
	}
	return b.String()
}

func quote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			strings.ContainsRune("-_./:=,+@%", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func dcmiArgs() []string { return []string{"-I", "open", "dcmi", "power", "reading"} }
func DCMIPower() Cmd     { return mustCmd(dcmiTool, 4*time.Second, dcmiArgs()...) }

func tcpArgs() []string { return []string{"-H", "-n", "-t", "-i", "-O", "-e", "state", "established"} }

// TCPStats liest die Zähler bestehender Verbindungen ohne DNS-Auflösung.
func TCPStats() Cmd { return mustCmd(ssStats, 2*time.Second, tcpArgs()...) }

func newCmd(p Program, timeout time.Duration, args ...string) (Cmd, error) {
	c := Cmd{prog: p, args: args, timeout: timeout}
	return c, c.validate()
}

func mustCmd(p Program, timeout time.Duration, args ...string) Cmd {
	c, err := newCmd(p, timeout, args...)
	if err != nil {
		panic(err) // nur für feste Argumentlisten ohne Eingaben
	}
	return c
}

// validate prüft die Grundregeln, die für jeden Befehl gelten – auch für
// Befehle, die aus der Datenbank geladen werden.
func (c Cmd) validate() error {
	if _, ok := programs[c.prog]; !ok {
		return invalid("Programm %q steht nicht auf der Whitelist", c.prog)
	}
	if c.prog == dcmiTool && !slices.Equal(c.args, dcmiArgs()) {
		return invalid("Ungültige Leistungsmessung")
	}
	if c.prog == Mdadm && !validMDArgs(c.args) {
		return invalid("Ungültiger RAID-Befehl")
	}
	if c.prog == Cryptsetup && !luksArgs(c.args) {
		return invalid("Ungültiger LUKS-Befehl")
	}
	if len(c.args) > maxArgs {
		return invalid("zu viele Argumente")
	}
	for _, a := range c.args {
		if len(a) > maxArgLen || strings.ContainsRune(a, 0) || !validUTF8Printable(a) {
			return invalid("unzulässiges Argument")
		}
		if strings.HasPrefix(a, "/dev/") {
			if c.prog == Mdadm && a == c.args[1] {
				continue
			}
			if c.prog == Mount && luksMountArgs(c.args) && a == c.args[4] {
				continue
			}
			if partitionPrograms[c.prog] || c.prog == Cryptsetup {
				if _, err := ParsePart(a); err == nil {
					continue
				}
			}
			if _, err := ParseByID(a); err != nil {
				return err
			}
		}
	}
	if c.prog == arpProbe && !validARPProbe(c.args) {
		return invalid("Ungültige IPv4-Prüfung")
	}
	if c.prog == Chroot {
		if err := validateChroot(c.args); err != nil {
			return err
		}
	}
	limit := maxTimeout
	if c.prog == dataCopy {
		if !validDataArgs(c.args) {
			return invalid("Unzulässiger Datenumzug")
		}
		limit = 24 * time.Hour
	}
	if c.timeout < minTimeout || c.timeout > limit {
		return invalid("Zeitlimit außerhalb von %s–%s", minTimeout, maxTimeout)
	}
	return nil
}

func validUTF8Printable(s string) bool {
	for _, r := range s {
		if r == '�' || r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// MarshalJSON speichert Programm, Argumente und Zeitlimit (für Pläne).
func (c Cmd) MarshalJSON() ([]byte, error) {
	return json.Marshal(cmdJSON{Program: c.prog, Args: c.args, TimeoutMS: c.timeout.Milliseconds()})
}

// UnmarshalJSON lädt einen gespeicherten Befehl und prüft ihn erneut.
func (c *Cmd) UnmarshalJSON(b []byte) error {
	var j cmdJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	n := Cmd{prog: j.Program, args: j.Args, timeout: time.Duration(j.TimeoutMS) * time.Millisecond}
	if n.prog == dataCopy || n.prog == Cryptsetup || n.prog == Mount && luksMountArgs(n.args) {
		return invalid("Kein speicherbarer Befehl")
	}
	if n.args == nil {
		n.args = []string{}
	}
	if err := n.validate(); err != nil {
		return err
	}
	*c = n
	return nil
}

type cmdJSON struct {
	Program   Program  `json:"program"`
	Args      []string `json:"args"`
	TimeoutMS int64    `json:"timeoutMs"`
}

// Equal vergleicht zwei Befehle vollständig.
func (c Cmd) Equal(o Cmd) bool {
	return c.prog == o.prog && c.timeout == o.timeout && slices.Equal(c.args, o.args)
}

// ---- Bauer: lesende Befehle ----

// Spalten für lsblk (ARCHITECTURE.md §8.3).
const lsblkColumns = "NAME,KNAME,PATH,MAJ:MIN,TYPE,SIZE,RO,RM,ROTA,HOTPLUG,TRAN,SERIAL,WWN,MODEL,VENDOR,PTTYPE,FSTYPE,LABEL,UUID,MOUNTPOINTS,PKNAME"

// LsblkJSON listet alle Blockgeräte als Baum (Größen in Bytes, volle Pfade).
func LsblkJSON() Cmd {
	return mustCmd(Lsblk, defaultTimout, "--json", "--bytes", "--paths", "--tree", "--output", lsblkColumns)
}

// FindmntJSON listet alle Einhängepunkte flach.
func FindmntJSON() Cmd {
	return mustCmd(Findmnt, defaultTimout, "--json", "--list", "--output", "TARGET,SOURCE,FSTYPE,MAJ:MIN")
}

func ZpoolDiscover() Cmd { return mustCmd(Zpool, time.Minute, "import") }

// ZpoolStatusJSON liefert den Status aller importierten Pools.
func ZpoolStatusJSON() Cmd {
	return mustCmd(Zpool, time.Minute, "status", "--json", "--json-int", "-P")
}

// ZpoolListJSON liefert Größe und Belegung aller importierten Pools.
func ZpoolListJSON() Cmd {
	return mustCmd(Zpool, time.Minute, "list", "--json", "--json-int", "-p")
}

// ZfsListJSON liefert die Dateisysteme aller Pools mit den Eigenschaften,
// die orad braucht.
func ZfsListJSON() Cmd {
	return mustCmd(Zfs, time.Minute, "list", "--json", "--json-int", "-p", "-t", "filesystem",
		"-o", "name,used,available,referenced,mountpoint,compression,org.oraos:managed")
}

// ZpoolVersion meldet die ZFS-Version (Werkzeuge und Kernelmodul).
func ZpoolVersion() Cmd {
	return mustCmd(Zpool, defaultTimout, "version")
}

// WipefsScan listet Signaturen einer Platte, ohne etwas zu verändern (Regel 5).
func WipefsScan(d ByID) (Cmd, error) {
	return newCmd(Wipefs, defaultTimout, "--no-act", "--json", string(d))
}

// SmartctlAll liest SMART-Daten als JSON, ohne schlafende Platten zu wecken.
func SmartctlAll(d ByID) (Cmd, error) {
	return newCmd(Smartctl, time.Minute, "--json=c", "--all", "--nocheck=standby", string(d))
}

// UdevSettle wartet, bis udev alle Ereignisse verarbeitet hat.
func UdevSettle() Cmd {
	return mustCmd(Udevadm, 2*time.Minute, "settle", "--timeout=90")
}

// ---- Bauer: verändernde Befehle (nur mit Freigabe ausführbar) ----

// WipefsAll löscht alle Signaturen (Partitionstabelle, Dateisystem- und
// RAID-Kennungen) einer ganzen Platte (Regel 5, expliziter Löschschritt).
func WipefsAll(d ByID) (Cmd, error) {
	return newCmd(Wipefs, 5*time.Minute, "--all", string(d))
}

// ZpoolCreate legt einen Pool mit den festen oraOS-Eigenschaften an
// (ARCHITECTURE.md §8.1): ashift, autotrim, lz4, xattr=sa, POSIX-ACLs,
// atime=off, Einhängepunkt /mnt/<pool>, Kennzeichnung org.oraos:managed=yes.
func ZpoolCreate(pool PoolName, vdevs []Vdev, o CreateOptions) (Cmd, error) {
	if _, err := ParsePoolName(string(pool)); err != nil {
		return Cmd{}, err
	}
	if err := validateVdevs(vdevs); err != nil {
		return Cmd{}, err
	}
	if o.Ashift == 0 {
		o.Ashift = 12
	}
	if o.Ashift < 9 || o.Ashift > 16 {
		return Cmd{}, invalid("ashift muss zwischen 9 und 16 liegen")
	}
	trim := "off"
	if o.Autotrim {
		trim = "on"
	}
	args := []string{"create"}
	if o.Force {
		args = append(args, "-f")
	}
	args = append(args,
		"-o", "ashift="+strconv.Itoa(o.Ashift),
		"-o", "autotrim="+trim,
		"-O", "compression=lz4",
		"-O", "xattr=sa",
		"-O", "acltype=posixacl",
		"-O", "atime=off",
		"-O", "org.oraos:managed=yes",
		"-m", MountRoot+string(pool),
		string(pool),
	)
	for _, v := range vdevs {
		if v.Kind != VdevSingle {
			args = append(args, string(v.Kind))
		}
		for _, d := range v.Disks {
			args = append(args, string(d))
		}
	}
	return newCmd(Zpool, 10*time.Minute, args...)
}

// ZpoolDestroy zerstört einen Pool. Nur für Integrationstests und spätere
// Phasen; läuft wie jeder verändernde Befehl nur mit Freigabe.
func ZpoolDestroy(pool PoolName) (Cmd, error) {
	if _, err := ParsePoolName(string(pool)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Zpool, 5*time.Minute, "destroy", string(pool))
}

// GoString verhindert, dass %#v interne Felder als scheinbar freie Liste zeigt.
func (c Cmd) GoString() string { return fmt.Sprintf("sysexec.Cmd(%s)", c.String()) }
