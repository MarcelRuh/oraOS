package sysexec

// Befehle des oraOS-Installers (orad installer). Er läuft nur im
// Live-System der ISO und schreibt oraOS auf genau eine Zielplatte.
//
// Grenzen, die hier festgelegt sind (nicht beim Aufrufer):
//   - Partitionen nur als by-id-Pfad (…-partN); in Devices() zählen sie als
//     ihre Platte, damit die Freigabe-Prüfung „nur die gewählte Platte“
//     greift.
//   - mount/umount und unsquashfs schreiben nur unterhalb von TargetRoot.
//   - chroot nur nach TargetRoot und nur mit einer festen Liste von
//     Programmen (keine Shell, kein freier Befehl).

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// TargetRoot ist der Einhängepunkt des neuen Systems während der
	// Installation.
	TargetRoot = "/run/oraos-installer/target"
	// LiveMedium ist der Einhängepunkt des Installationsmediums (live-boot).
	LiveMedium = "/run/live/medium"
	// LiveSquashfs ist das Systemabbild auf dem Medium.
	LiveSquashfs = LiveMedium + "/live/filesystem.squashfs"
	// KioskUser ist das Konto der Installer-Oberfläche im Live-System; es
	// wird im installierten System entfernt.
	KioskUser = "oraos-kiosk"
)

// Programme, die nur Partitionen der Zielplatte bekommen dürfen.
// wipefs bleibt bewusst draußen: Pläne dürfen nur ganze Platten löschen.
var partitionPrograms = map[Program]bool{
	MkfsFat: true, Mke2fs: true, Mount: true,
}

var partPathRe = regexp.MustCompile(`^(/dev/disk/by-id/[A-Za-z0-9._:+-]+)-part([1-9][0-9]?)$`)

// Part ist ein geprüfter by-id-Pfad auf eine Partition (…-partN).
type Part string

// ParsePart prüft die Form eines Partitionspfads. Die Platte davor muss ein
// gültiger by-id-Pfad auf eine ganze Platte sein.
func ParsePart(s string) (Part, error) {
	if len(s) > 255 {
		return "", invalid("Partitionspfad zu lang")
	}
	m := partPathRe.FindStringSubmatch(s)
	if m == nil {
		return "", invalid("Partitionspfad %q ist kein /dev/disk/by-id/…-partN-Pfad", s)
	}
	if _, err := ParseByID(m[1]); err != nil {
		return "", err
	}
	return Part(s), nil
}

// PartOf bildet den Pfad der Partition n auf Platte d.
func PartOf(d ByID, n int) (Part, error) {
	if n < 1 || n > 99 {
		return "", invalid("Partitionsnummer %d", n)
	}
	return ParsePart(string(d) + "-part" + strconv.Itoa(n))
}

// Disk liefert die Platte, zu der die Partition gehört.
func (p Part) Disk() ByID {
	m := partPathRe.FindStringSubmatch(string(p))
	if m == nil {
		return ""
	}
	return ByID(m[1])
}

// Number liefert die Partitionsnummer (0 bei ungültigem Wert).
func (p Part) Number() int {
	m := partPathRe.FindStringSubmatch(string(p))
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[2])
	return n
}

func (p Part) String() string { return string(p) }

// Programme, die im Zielsystem per chroot laufen dürfen (absolute Pfade im
// Zielsystem). Keine Shell – ein Test prüft das mit rules.IsShell.
var chrootPrograms = map[string]bool{
	"/usr/bin/apt-get":           true,
	"/usr/sbin/update-initramfs": true,
	"/usr/sbin/locale-gen":       true,
	"/usr/bin/ssh-keygen":        true,
	"/usr/sbin/grub-install":     true,
	"/usr/sbin/update-grub":      true,
	"/usr/sbin/useradd":          true,
	"/usr/sbin/chpasswd":         true,
	"/usr/sbin/userdel":          true,
	"/usr/sbin/dkms":             true,
}

const (
	chrootEnv     = "/usr/bin/env"
	aptNonInterac = "DEBIAN_FRONTEND=noninteractive"
	aptGet        = "/usr/bin/apt-get"
)

// ChrootPrograms liefert die erlaubten Programme im Zielsystem (für Tests).
func ChrootPrograms() []string {
	out := make([]string, 0, len(chrootPrograms))
	for p := range chrootPrograms {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// validateChroot: chroot nur nach TargetRoot, nur mit einem Programm aus
// chrootPrograms (apt-get zusätzlich über env mit festem
// DEBIAN_FRONTEND). Gilt auch für Befehle aus JSON.
func validateChroot(args []string) error {
	if len(args) < 2 || args[0] != TargetRoot {
		return invalid("chroot nur nach %s", TargetRoot)
	}
	if chrootPrograms[args[1]] {
		return nil
	}
	if len(args) >= 4 && args[1] == chrootEnv && args[2] == aptNonInterac && args[3] == aptGet {
		return nil
	}
	return invalid("Programm %q ist im Zielsystem nicht erlaubt", args[1])
}

// Ordner des Live-Systems, die für chroot ins Ziel gebunden werden.
var bindDirs = map[string]bool{"/dev": true, "/proc": true, "/sys": true}

// classifyMount erkennt die festen mount-Formen des Installers als
// ändernd; alles andere bleibt zerstörend.
func classifyMount(args []string) Class {
	switch {
	case len(args) == 4 && args[0] == "-t" && args[1] == "ext4" && isPart(args[2]) && args[3] == TargetRoot:
		return Change
	case len(args) == 6 && args[0] == "-t" && args[1] == "vfat" && args[2] == "-o" && args[3] == "umask=0077" &&
		isPart(args[4]) && args[5] == TargetRoot+"/boot/efi":
		return Change
	case len(args) == 3 && args[0] == "--rbind" && bindDirs[args[1]] && args[2] == TargetRoot+args[1]:
		return Change
	case len(args) == 2 && args[0] == "--make-rslave" && strings.HasPrefix(args[1], TargetRoot+"/") &&
		bindDirs[strings.TrimPrefix(args[1], TargetRoot)]:
		return Change
	}
	return Destroy
}

// classifyUmount: nur „umount -R [-l] TargetRoot“ ist ändernd.
func classifyUmount(args []string) Class {
	switch {
	case len(args) == 2 && args[0] == "-R" && args[1] == TargetRoot:
		return Change
	case len(args) == 3 && args[0] == "-R" && args[1] == "-l" && args[2] == TargetRoot:
		return Change
	}
	return Destroy
}

func isPart(s string) bool {
	_, err := ParsePart(s)
	return err == nil
}

// ---- Bauer: Partitionieren und Formatieren (alle zerstörend) ----

// SgdiskZap löscht GPT und MBR der Platte.
func SgdiskZap(d ByID) (Cmd, error) {
	if _, err := ParseByID(string(d)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Sgdisk, time.Minute, "--zap-all", string(d))
}

// SgdiskLayout legt die oraOS-Partitionen an: 1 = BIOS-Boot (1 MiB),
// 2 = EFI-Systempartition (512 MiB), 3 = Systempartition (Rest).
func SgdiskLayout(d ByID) (Cmd, error) {
	if _, err := ParseByID(string(d)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Sgdisk, time.Minute,
		"-n", "1:0:+1M", "-t", "1:EF02", "-c", "1:bios",
		"-n", "2:0:+512M", "-t", "2:EF00", "-c", "2:EFI",
		"-n", "3:0:0", "-t", "3:8304", "-c", "3:oraos-root",
		string(d))
}

var fatIDRe = regexp.MustCompile(`^[0-9A-F]{8}$`)

// MkfsFatESP formatiert die EFI-Systempartition (FAT32) mit fester
// Volume-ID (8 Hex-Ziffern, groß), damit fstab sie per UUID findet.
func MkfsFatESP(p Part, volID string) (Cmd, error) {
	if _, err := ParsePart(string(p)); err != nil {
		return Cmd{}, err
	}
	if !fatIDRe.MatchString(volID) {
		return Cmd{}, invalid("Volume-ID %q", volID)
	}
	return newCmd(MkfsFat, 2*time.Minute, "-F", "32", "-n", "EFI", "-i", volID, string(p))
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ValidUUID prüft eine UUID in Kleinbuchstaben.
func ValidUUID(s string) bool { return uuidRe.MatchString(s) }

// Mke2fsRoot formatiert die Systempartition (ext4) mit fester UUID.
func Mke2fsRoot(p Part, uuid string) (Cmd, error) {
	if _, err := ParsePart(string(p)); err != nil {
		return Cmd{}, err
	}
	if !ValidUUID(uuid) {
		return Cmd{}, invalid("UUID %q", uuid)
	}
	return newCmd(Mke2fs, 10*time.Minute, "-t", "ext4", "-F", "-q", "-L", "oraos-root", "-U", uuid, string(p))
}

// ---- Bauer: Einhängen (ändernd, nur unter TargetRoot) ----

// MountTargetRoot hängt die Systempartition unter TargetRoot ein.
func MountTargetRoot(p Part) (Cmd, error) {
	if _, err := ParsePart(string(p)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Mount, time.Minute, "-t", "ext4", string(p), TargetRoot)
}

// MountTargetESP hängt die EFI-Partition unter TargetRoot/boot/efi ein.
func MountTargetESP(p Part) (Cmd, error) {
	if _, err := ParsePart(string(p)); err != nil {
		return Cmd{}, err
	}
	return newCmd(Mount, time.Minute, "-t", "vfat", "-o", "umask=0077", string(p), TargetRoot+"/boot/efi")
}

// MountTargetBind bindet /dev, /proc oder /sys rekursiv ins Zielsystem.
func MountTargetBind(dir string) (Cmd, error) {
	if !bindDirs[dir] {
		return Cmd{}, invalid("Ordner %q darf nicht ins Zielsystem gebunden werden", dir)
	}
	return newCmd(Mount, time.Minute, "--rbind", dir, TargetRoot+dir)
}

// MountTargetSlave macht eine Bindung einseitig (Aushängen im Ziel wirkt
// nicht zurück aufs Live-System).
func MountTargetSlave(dir string) (Cmd, error) {
	if !bindDirs[dir] {
		return Cmd{}, invalid("Ordner %q", dir)
	}
	return newCmd(Mount, time.Minute, "--make-rslave", TargetRoot+dir)
}

// UmountTarget hängt das Zielsystem samt allem darunter aus; lazy für das
// Aufräumen nach einem Fehler.
func UmountTarget(lazy bool) Cmd {
	if lazy {
		return mustCmd(Umount, 2*time.Minute, "-R", "-l", TargetRoot)
	}
	return mustCmd(Umount, 2*time.Minute, "-R", TargetRoot)
}

// UnsquashfsTarget entpackt das Systemabbild des Mediums nach TargetRoot.
func UnsquashfsTarget() Cmd {
	return mustCmd(Unsquashfs, 55*time.Minute, "-f", "-d", TargetRoot, "-no-progress", LiveSquashfs)
}

// ---- Bauer: Befehle im Zielsystem (chroot, zerstörend) ----

func chrootCmd(timeout time.Duration, args ...string) (Cmd, error) {
	return newCmd(Chroot, timeout, append([]string{TargetRoot}, args...)...)
}

func aptCmd(timeout time.Duration, args ...string) (Cmd, error) {
	return chrootCmd(timeout, append([]string{chrootEnv, aptNonInterac, aptGet, "-q", "-y",
		"-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold"}, args...)...)
}

var debPkgRe = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+$`)

// AptPurge entfernt Pakete samt Konfiguration im Zielsystem.
func AptPurge(pkgs ...string) (Cmd, error) {
	if len(pkgs) == 0 || len(pkgs) > 64 {
		return Cmd{}, invalid("Paketliste")
	}
	for _, p := range pkgs {
		if !debPkgRe.MatchString(p) || len(p) > 128 {
			return Cmd{}, invalid("Paketname %q", p)
		}
	}
	return aptCmd(15*time.Minute, append([]string{"purge"}, pkgs...)...)
}

// AptAutoremove entfernt nicht mehr gebrauchte Abhängigkeiten.
func AptAutoremove() (Cmd, error) {
	return aptCmd(15*time.Minute, "autoremove", "--purge")
}

var kverRe = regexp.MustCompile(`^[0-9]+\.[0-9]+[A-Za-z0-9.+~_-]*$`)

// ValidKernelVersion prüft eine Kernel-Version (z. B. 6.12.48+deb13-amd64).
func ValidKernelVersion(s string) bool { return len(s) <= 128 && kverRe.MatchString(s) }

// UpdateInitramfs erzeugt (create) oder erneuert die Initramfs eines Kernels.
func UpdateInitramfs(kver string, create bool) (Cmd, error) {
	if !ValidKernelVersion(kver) {
		return Cmd{}, invalid("Kernel-Version %q", kver)
	}
	mode := "-u"
	if create {
		mode = "-c"
	}
	return chrootCmd(15*time.Minute, "/usr/sbin/update-initramfs", mode, "-k", kver)
}

// DkmsAutoinstall übersetzt alle DKMS-Module (ZFS) für den Kernel.
func DkmsAutoinstall(kver string) (Cmd, error) {
	if !ValidKernelVersion(kver) {
		return Cmd{}, invalid("Kernel-Version %q", kver)
	}
	return chrootCmd(40*time.Minute, "/usr/sbin/dkms", "autoinstall", "-k", kver)
}

// LocaleGen erzeugt die Sprachdaten aus /etc/locale.gen.
func LocaleGen() (Cmd, error) {
	return chrootCmd(10*time.Minute, "/usr/sbin/locale-gen")
}

// SSHKeygenHost erzeugt neue SSH-Hostschlüssel im Zielsystem.
func SSHKeygenHost() (Cmd, error) {
	return chrootCmd(2*time.Minute, "/usr/bin/ssh-keygen", "-A")
}

// GrubInstallBIOS schreibt GRUB für BIOS-Start auf die Platte.
func GrubInstallBIOS(d ByID) (Cmd, error) {
	if _, err := ParseByID(string(d)); err != nil {
		return Cmd{}, err
	}
	return chrootCmd(5*time.Minute, "/usr/sbin/grub-install", "--target=i386-pc", "--recheck", string(d))
}

// GrubInstallEFI legt GRUB als Standard-Startdatei auf die
// EFI-Partition (ohne NVRAM-Eintrag, damit es auch nach Plattenwechsel
// startet).
func GrubInstallEFI() (Cmd, error) {
	return chrootCmd(5*time.Minute, "/usr/sbin/grub-install", "--target=x86_64-efi",
		"--efi-directory=/boot/efi", "--removable", "--no-nvram")
}

// UpdateGrub erzeugt /boot/grub/grub.cfg.
func UpdateGrub() (Cmd, error) {
	return chrootCmd(5*time.Minute, "/usr/sbin/update-grub")
}

var loginShellRe = regexp.MustCompile(`^/[A-Za-z0-9._/-]{1,127}$`)

// AdminComment ist der Kommentar des Konsolen-Kontos.
const AdminComment = "oraOS Konsole"

// ChrootUseradd legt das Konsolen-Konto (Gruppe sudo) im Zielsystem an.
// loginShell kommt aus der passwd des Zielsystems (Konto root) und wurde
// vom Aufrufer gegen dessen /etc/shells geprüft; leer heißt: Vorgabe von
// useradd (/etc/default/useradd des Zielsystems).
func ChrootUseradd(name, loginShell string) (Cmd, error) {
	if !ValidAccountName(name) || name == "root" || name == KioskUser {
		return Cmd{}, invalid("ungültiger Benutzername")
	}
	args := []string{"/usr/sbin/useradd", "-m", "-G", "sudo", "-c", AdminComment}
	if loginShell != "" {
		if !loginShellRe.MatchString(loginShell) || strings.Contains(loginShell, "..") || strings.Contains(loginShell, "//") {
			return Cmd{}, invalid("Anmelde-Programm %q", loginShell)
		}
		args = append(args, "-s", loginShell)
	}
	return chrootCmd(time.Minute, append(args, name)...)
}

// ChrootChpasswd setzt das Passwort eines Kontos im Zielsystem (über die
// Standardeingabe, nie als Argument).
func ChrootChpasswd(name, password string) (Cmd, error) {
	if !ValidAccountName(name) {
		return Cmd{}, invalid("ungültiger Benutzername")
	}
	if password == "" || len(password) > 256 || !validUTF8Printable(password) {
		return Cmd{}, invalid("ungültiges Passwort")
	}
	c, err := chrootCmd(time.Minute, "/usr/sbin/chpasswd")
	if err != nil {
		return Cmd{}, err
	}
	c.stdin = []byte(name + ":" + password + "\n")
	return c, nil
}

// ChrootUserdelKiosk entfernt das Konto der Installer-Oberfläche.
func ChrootUserdelKiosk() (Cmd, error) {
	return chrootCmd(time.Minute, "/usr/sbin/userdel", "-r", KioskUser)
}
