package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// issueText baut den Text für die Konsole.
func issueText(code string, expires time.Time) string {
	var b strings.Builder
	b.WriteString("\noraOS - Weboberfläche im Browser öffnen:\n")
	b.WriteString("  https://\\4   oder   https://\\n.local\n")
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
func writeIssue(path, reload, code string, expires time.Time) error {
	return writeIssueFile(path, reload, issueText(code, expires))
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
	addr := "https://\\4"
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
