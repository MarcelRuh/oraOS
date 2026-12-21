package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Am Bildschirm des Servers (Anmeldeaufforderung der Konsole) zeigt oraOS die
// Adresse der Weboberfläche und – solange noch kein Admin angelegt ist – den
// Einrichtungs-Code. agetty liest /etc/issue.d/*.issue bei jeder Anzeige;
// \4 ist die IPv4-Adresse, \n der Rechnername.
const (
	issuePath    = "/etc/issue.d/oraos.issue"
	agettyReload = "/run/agetty.reload"
)

// consoleNIC liefert die Netzwerkkarte, deren Adresse am Bildschirm steht
// (in Tests ersetzbar). Ein bloßes \4 nimmt die erste Schnittstelle mit
// IPv4 – hat die echte Karte (noch) keine, wäre das z. B. die Brücke eines
// Docker-Netzes (172.x), unter der die Weboberfläche nicht erreichbar ist.
var consoleNIC = func() string {
	return pickConsoleNIC("/sys/class/net", "/proc/net/route", "/etc/network/interfaces")
}

var ifaceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,14}$`)

// virtualIface erkennt Schnittstellen von Docker, Containern und VMs.
func virtualIface(name string) bool {
	for _, p := range []string{"docker", "br-", "veth", "virbr", "vnet", "tap", "tun", "wg", "zt", "tailscale"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return name == "lo"
}

// pickConsoleNIC wählt die Karte für die Anzeige: die mit der Standardroute,
// sonst die erste in /etc/network/interfaces eingetragene echte Karte, sonst
// die erste echte Karte überhaupt. "" = keine gefunden (dann bleibt \4).
func pickConsoleNIC(sysDir, routePath, ifacesPath string) string {
	var phys []string
	if entries, err := os.ReadDir(sysDir); err == nil {
		for _, e := range entries {
			n := e.Name()
			if !ifaceName.MatchString(n) || virtualIface(n) {
				continue
			}
			if _, err := os.Stat(filepath.Join(sysDir, n, "device")); err == nil {
				phys = append(phys, n)
			}
		}
	}
	sort.Strings(phys)
	isPhys := func(n string) bool {
		for _, p := range phys {
			if p == n {
				return true
			}
		}
		return false
	}
	// Standardroute (Ziel 00000000, Flag RTF_UP). Auch eine Brücke wie br0,
	// solange sie nicht zu Docker/VMs gehört.
	if b, err := os.ReadFile(routePath); err == nil {
		for _, line := range strings.Split(string(b), "\n")[1:] {
			f := strings.Fields(line)
			if len(f) < 4 || f[1] != "00000000" {
				continue
			}
			flags, err := strconv.ParseUint(f[3], 16, 32)
			if err != nil || flags&1 == 0 || !ifaceName.MatchString(f[0]) || virtualIface(f[0]) {
				continue
			}
			if _, err := os.Stat(filepath.Join(sysDir, f[0])); err == nil {
				return f[0]
			}
		}
	}
	if b, err := os.ReadFile(ifacesPath); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			switch f[0] {
			case "auto", "allow-hotplug", "iface":
				if isPhys(f[1]) {
					return f[1]
				}
			}
		}
	}
	if len(phys) > 0 {
		return phys[0]
	}
	return ""
}

// ipv4Field ist der agetty-Platzhalter für die IPv4-Adresse der Karte.
func ipv4Field() string {
	if n := consoleNIC(); n != "" {
		return "\\4{" + n + "}"
	}
	return "\\4"
}

// issueText baut den Text für die Konsole; port ist der HTTPS-Port der
// Weboberfläche (443 bzw. 0 = ohne Angabe in der Adresse).
func issueText(code string, expires time.Time, port int) string {
	var b strings.Builder
	suffix := ""
	if port > 0 && port != 443 {
		suffix = ":" + strconv.Itoa(port)
	}
	b.WriteString("\noraOS - Weboberfläche im Browser öffnen:\n")
	fmt.Fprintf(&b, "  https://%s%s   oder   https://\\n.local%s\n", ipv4Field(), suffix, suffix)
	if code != "" {
		// Der Code enthält nur Buchstaben, Ziffern und Bindestriche; Backslashes
		// würden von agetty als Platzhalter gelesen und werden entfernt.
		code = strings.ReplaceAll(code, "\\", "")
		fmt.Fprintf(&b, "\n  Einrichtungs-Code für den ersten Admin: %s\n", code)
		fmt.Fprintf(&b, "  (gültig bis %s Uhr, danach erscheint hier ein neuer Code)\n", expires.Local().Format("15:04"))
	}
	b.WriteString("\n  Nicht erreichbar? Anmelden und Netzwerk auf DHCP zurücksetzen:\n")
	b.WriteString("  sudo /usr/lib/oraos/oraos-network reset\n")
	b.WriteString("\n")
	return b.String()
}

// writeIssue schreibt den Konsolentext atomar und lässt laufende agettys
// die Anzeige erneuern (wie „agetty --reload“, ohne ein Programm zu starten).
func writeIssue(path, reload, code string, expires time.Time, port int) error {
	return writeIssueFile(path, reload, issueText(code, expires, port))
}

// installerIssueText baut den Konsolentext im Installationsmodus: Adresse,
// Zugangscode und Fingerabdruck des Zertifikats (zum Vergleich im Browser).
func installerIssueText(code, fingerprint string, port int) string {
	var b strings.Builder
	b.WriteString("\noraOS-Installer\n")
	if code == "" {
		b.WriteString("  Installation am Bildschirm dieses Geräts (Fernzugriff ist aus).\n\n")
		return b.String()
	}
	addr := "https://" + ipv4Field()
	if port != 0 && port != 443 {
		addr += ":" + strconv.Itoa(port)
	}
	b.WriteString("  Installation am Bildschirm dieses Geräts oder im Browser:\n")
	fmt.Fprintf(&b, "  %s\n\n", addr)
	fmt.Fprintf(&b, "  Zugangscode: %s\n", strings.ReplaceAll(code, "\\", ""))
	if fingerprint != "" {
		// 95 Zeichen passen nicht in eine Konsolenzeile: zwei Hälften.
		b.WriteString("  Zertifikat (SHA-256):\n")
		if len(fingerprint) > 48 {
			fmt.Fprintf(&b, "    %s\n    %s\n", fingerprint[:48], fingerprint[48:])
		} else {
			fmt.Fprintf(&b, "    %s\n", fingerprint)
		}
	}
	b.WriteString("\n")
	return b.String()
}

// writeIssueFile schreibt text atomar nach path und lässt laufende agettys
// die Anzeige erneuern (wie „agetty --reload“, ohne ein Programm zu starten).
func writeIssueFile(path, reload, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".oraos-issue-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	_, err = tmp.WriteString(text)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	if reload == "" {
		return nil
	}
	f, err := os.OpenFile(reload, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil // kein /run (z. B. Tests)
		}
		return err
	}
	f.Close()
	now := time.Now()
	return os.Chtimes(reload, now, now)
}
