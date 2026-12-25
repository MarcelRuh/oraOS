package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Dateien des Live-Systems, die im installierten System nichts verloren
// haben (Rettungssystem-Sperren, Installer-Oberfläche, Hinweistext).
var liveFiles = []string{
	"/etc/systemd/system/orad.service.d/oraos-live.conf",
	"/etc/systemd/system/ssh.service.d/oraos-live.conf",
	"/etc/issue.d/zz-oraos-live.issue",
	"/etc/systemd/system/oraos-installer.service",
	"/etc/systemd/system/oraos-kiosk.service",
	"/etc/firefox/policies/policies.json",
}

// Ordner, die nach dem Aufräumen leer sein dürfen (dann weg damit).
var liveDirs = []string{
	"/etc/firefox/policies",
	"/etc/firefox",
	"/etc/systemd/system/orad.service.d",
	"/etc/systemd/system/ssh.service.d",
}

var nicRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,15}$`)

// writeFile schreibt eine Datei im Zielsystem (über eine Zwischendatei, die
// umbenannt wird – ersetzt auch symbolische Verknüpfungen).
func (in *Installer) writeFile(p, content string, mode os.FileMode) error {
	dst := in.path(p)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".oraos-tmp"
	if err := os.WriteFile(tmp, []byte(content), mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (in *Installer) removeFile(p string) error {
	err := os.Remove(in.path(p))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// symlink legt eine Verknüpfung im Zielsystem an (ersetzt Vorhandenes).
func (in *Installer) symlink(target, p string) error {
	dst := in.path(p)
	tmp := dst + ".oraos-tmp"
	os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// espUUID ist die Schreibweise der FAT-Volume-ID in fstab (XXXX-XXXX).
func espUUID(id string) string {
	if len(id) != 8 {
		return id
	}
	return id[:4] + "-" + id[4:]
}

// writeConfig schreibt die Konfiguration des neuen Systems.
func (in *Installer) writeConfig(j *job) error {
	type file struct {
		path, content string
		mode          os.FileMode
	}
	files := []file{
		{"/etc/fstab", fmt.Sprintf(`# /etc/fstab – angelegt vom oraOS-Installer.
# <Dateisystem>  <Einhängepunkt>  <Typ>  <Optionen>  <dump>  <pass>
UUID=%s  /          ext4  errors=remount-ro  0  1
UUID=%s       /boot/efi  vfat  umask=0077         0  1
`, j.rootUUID, espUUID(j.espID)), 0o644},
		{"/etc/hostname", j.hostname + "\n", 0o644},
		{"/etc/hosts", fmt.Sprintf(`127.0.0.1	localhost
127.0.1.1	%s

::1		localhost ip6-localhost ip6-loopback
ff02::1		ip6-allnodes
ff02::2		ip6-allrouters
`, j.hostname), 0o644},
		{"/etc/default/grub", `# Startmenü von oraOS – angelegt vom oraOS-Installer.
# Nach Änderungen: sudo update-grub
GRUB_DEFAULT=0
GRUB_TIMEOUT=3
GRUB_DISTRIBUTOR="oraOS"
GRUB_CMDLINE_LINUX_DEFAULT="quiet"
GRUB_CMDLINE_LINUX=""
GRUB_DISABLE_OS_PROBER=true
`, 0o644},
		{"/etc/network/interfaces", in.interfaces(), 0o644},
		{"/etc/locale.gen", "# Angelegt vom oraOS-Installer.\nde_DE.UTF-8 UTF-8\nen_US.UTF-8 UTF-8\n", 0o644},
		{"/etc/default/locale", "LANG=de_DE.UTF-8\n", 0o644},
		{"/etc/default/keyboard", fmt.Sprintf(`# Tastatur – angelegt vom oraOS-Installer (Hilfe: man keyboard).
XKBMODEL="pc105"
XKBLAYOUT="%s"
XKBVARIANT=""
XKBOPTIONS=""
BACKSPACE="guess"
`, j.keyboard), 0o644},
		{"/etc/timezone", j.timezone + "\n", 0o644},
		{"/etc/apt/sources.list.d/debian.sources", in.debianSources(), 0o644},
		{"/etc/apt/sources.list", "# Die Paketquellen von Debian stehen in /etc/apt/sources.list.d/debian.sources.\n", 0o644},
		// systemd erzeugt beim ersten Start eine eigene Kennung.
		{"/etc/machine-id", "", 0o444},
	}
	for _, f := range files {
		if err := in.writeFile(f.path, f.content, f.mode); err != nil {
			return err
		}
	}
	if err := in.symlink("/usr/share/zoneinfo/"+j.timezone, "/etc/localtime"); err != nil {
		return err
	}
	// Zwischengespeicherte Tastaturbelegung der Konsole neu erzeugen lassen.
	cached, _ := filepath.Glob(in.path("/etc/console-setup/cached_*"))
	for _, c := range cached {
		if err := os.Remove(c); err != nil {
			return err
		}
	}
	remove := append([]string{"/var/lib/dbus/machine-id"}, liveFiles...)
	wants, _ := filepath.Glob(in.path("/etc/systemd/system/*.wants/oraos-installer.service"))
	kiosk, _ := filepath.Glob(in.path("/etc/systemd/system/*.wants/oraos-kiosk.service"))
	for _, w := range append(wants, kiosk...) {
		rel, err := filepath.Rel(in.env.Root, w)
		if err != nil {
			return err
		}
		remove = append(remove, "/"+filepath.ToSlash(rel))
	}
	for _, p := range remove {
		if err := in.removeFile(p); err != nil {
			return err
		}
	}
	for _, d := range liveDirs {
		// Nur leere Ordner verschwinden; sonst bleibt der Ordner stehen.
		_ = os.Remove(in.path(d))
	}
	return nil
}

// interfaces: DHCP auf allen Netzwerkkarten (ifupdown).
func (in *Installer) interfaces() string {
	var b strings.Builder
	b.WriteString(`# Netzwerk – angelegt vom oraOS-Installer (ifupdown).
source /etc/network/interfaces.d/*

auto lo
iface lo inet loopback
`)
	for _, n := range in.env.NICs {
		if !nicRe.MatchString(n) || n == "lo" {
			continue
		}
		fmt.Fprintf(&b, "\nallow-hotplug %s\niface %s inet dhcp\niface %s inet6 auto\n", n, n, n)
	}
	return b.String()
}

// debianSources: Paketquellen von Debian 13 im deb822-Format.
func (in *Installer) debianSources() string {
	signed := ""
	for _, k := range []string{"/usr/share/keyrings/debian-archive-keyring.pgp", "/usr/share/keyrings/debian-archive-keyring.gpg"} {
		if exists(in.path(k)) {
			signed = "Signed-By: " + k + "\n"
			break
		}
	}
	return fmt.Sprintf(`# Paketquellen von Debian 13 (trixie) – angelegt vom oraOS-Installer.
Types: deb
URIs: http://deb.debian.org/debian
Suites: trixie trixie-updates
Components: main contrib non-free-firmware
%s
Types: deb
URIs: http://security.debian.org/debian-security
Suites: trixie-security
Components: main contrib non-free-firmware
%s`, signed, signed)
}
