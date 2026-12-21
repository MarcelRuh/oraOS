package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// noNIC lässt die Tests unabhängig von den Karten des Testrechners.
func noNIC(t *testing.T, nic string) {
	old := consoleNIC
	consoleNIC = func() string { return nic }
	t.Cleanup(func() { consoleNIC = old })
}

func TestIssue(t *testing.T) {
	noNIC(t, "")
	dir := t.TempDir()
	path := filepath.Join(dir, "issue.d", "oraos.issue")
	reload := filepath.Join(dir, "agetty.reload")
	exp := time.Date(2026, 1, 2, 14, 30, 0, 0, time.Local)
	if err := writeIssue(path, reload, "ABCD-EFGH", exp, 443); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"https://\\4", "https://\\n.local", "ABCD-EFGH", "14:30"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q fehlt in %q", want, s)
		}
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("Rechte: %v %v", fi, err)
	}
	if _, err := os.Stat(reload); err != nil {
		t.Errorf("agetty nicht benachrichtigt: %v", err)
	}
	// Nach der Einrichtung: nur noch die Adresse.
	if err := writeIssue(path, reload, "", time.Time{}, 443); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if strings.Contains(string(b), "Code") || !strings.Contains(string(b), "https://") {
		t.Errorf("nach Einrichtung: %q", b)
	}
	if !strings.Contains(issueText("A\\4B", exp, 443), "A4B") {
		t.Error("Backslash im Code nicht entfernt")
	}
}

func TestIssueNIC(t *testing.T) {
	noNIC(t, "enp1s0")
	if s := issueText("", time.Time{}, 8443); !strings.Contains(s, "https://\\4{enp1s0}:8443   oder   https://\\n.local:8443") {
		t.Errorf("Port fehlt: %q", s)
	}
	if s := issueText("", time.Time{}, 0); !strings.Contains(s, "https://\\4{enp1s0}   oder") {
		t.Errorf("Karte fehlt: %q", s)
	}
	if s := installerIssueText("ABCD-2345", "", 8443); !strings.Contains(s, "https://\\4{enp1s0}:8443") {
		t.Errorf("Installer: %q", s)
	}
}

func TestPickConsoleNIC(t *testing.T) {
	dir := t.TempDir()
	sys := filepath.Join(dir, "net")
	for _, n := range []string{"lo", "docker0", "br-0a1b2c", "veth12ab", "enp2s0", "enp1s0", "wlp3s0"} {
		os.MkdirAll(filepath.Join(sys, n), 0o755)
	}
	for _, n := range []string{"enp2s0", "enp1s0", "wlp3s0"} {
		os.MkdirAll(filepath.Join(sys, n, "device"), 0o755)
	}
	route := filepath.Join(dir, "route")
	ifaces := filepath.Join(dir, "interfaces")
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hdr := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\n"

	// Ohne Route und ohne Eintrag: erste echte Karte (sortiert), nie Docker.
	if got := pickConsoleNIC(sys, route, ifaces); got != "enp1s0" {
		t.Errorf("Fallback: %q", got)
	}
	// Eintrag in /etc/network/interfaces.
	write(ifaces, "auto lo\niface lo inet loopback\n\nallow-hotplug wlp3s0\niface wlp3s0 inet dhcp\n")
	if got := pickConsoleNIC(sys, route, ifaces); got != "wlp3s0" {
		t.Errorf("interfaces: %q", got)
	}
	// Standardroute über Docker zählt nicht, über enp2s0 schon.
	write(route, hdr+"br-0a1b2c\t00000000\t010011AC\t0003\t0\t0\t0\t00000000\n"+
		"enp2s0\t00000000\t01B2A8C0\t0003\t0\t0\t100\t00000000\n")
	if got := pickConsoleNIC(sys, route, ifaces); got != "enp2s0" {
		t.Errorf("Route: %q", got)
	}
	// Keine echte Karte: leer (agetty nimmt dann \4).
	if got := pickConsoleNIC(filepath.Join(dir, "fehlt"), filepath.Join(dir, "x"), filepath.Join(dir, "y")); got != "" {
		t.Errorf("ohne Karten: %q", got)
	}
}
