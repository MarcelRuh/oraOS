package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"oraos/internal/sysexec"
)

func TestInstallerScannerLiveMedium(t *testing.T) {
	if s := installerScanner(sysexec.NewExec(nil), nil); s.LiveMedium != sysexec.LiveMedium || s.DevMode {
		t.Fatalf("installerScanner: LiveMedium=%q DevMode=%v", s.LiveMedium, s.DevMode)
	}
}

func TestParseCmdline(t *testing.T) {
	o := parseCmdline("BOOT_IMAGE=/live/vmlinuz boot=live oraos.install oraos.code=abcd-2345 quiet\n")
	if o.code != "abcd-2345" || o.noRemote {
		t.Errorf("parseCmdline = %+v", o)
	}
	o = parseCmdline("boot=live oraos.install oraos.noremote")
	if o.code != "" || !o.noRemote {
		t.Errorf("noremote: %+v", o)
	}
	if o := parseCmdline(""); o != (bootOptions{}) {
		t.Errorf("leer: %+v", o)
	}
}

func TestInstallerCode(t *testing.T) {
	// Vorgabe wird übernommen und einheitlich geschrieben.
	code, warn, err := installerCode(bootOptions{code: "abcd2345"})
	if err != nil || warn != "" || code != "ABCD-2345" {
		t.Errorf("Vorgabe: %q %q %v", code, warn, err)
	}
	// Fernzugriff aus: kein Code.
	code, _, err = installerCode(bootOptions{code: "ABCD-2345", noRemote: true})
	if err != nil || code != "" {
		t.Errorf("noremote: %q %v", code, err)
	}
	// Ohne Vorgabe: zufällig, ohne Warnung.
	code, warn, err = installerCode(bootOptions{})
	if err != nil || warn != "" || len(code) != 9 || code[4] != '-' {
		t.Errorf("zufällig: %q %q %v", code, warn, err)
	}
	// Unbrauchbare Vorgaben: zu kurz, Sonderzeichen, zu lang → zufällig + Warnung.
	for _, bad := range []string{"abc", "ABCD-23\\4", "ABCD.2345", strings.Repeat("A", 33)} {
		code, warn, err := installerCode(bootOptions{code: bad})
		if err != nil || warn == "" || len(code) != 9 || code[4] != '-' {
			t.Errorf("%q: %q %q %v", bad, code, warn, err)
		}
	}
}

func TestInstallerIssueText(t *testing.T) {
	noNIC(t, "")
	fp := strings.Repeat("AB:", 31) + "AB" // 95 Zeichen wie tlsutil.Fingerprint
	s := installerIssueText("ABCD-2345", fp, 443)
	for _, want := range []string{"oraOS-Installer", "https://\\4\n", "Zugangscode: ABCD-2345", fp[:48] + "\n", fp[48:] + "\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q fehlt in %q", want, s)
		}
	}
	if s := installerIssueText("ABCD-2345", "", 8443); !strings.Contains(s, "https://\\4:8443") || strings.Contains(s, "Zertifikat") {
		t.Errorf("Port 8443: %q", s)
	}
	s = installerIssueText("", fp, 443)
	if strings.Contains(s, "https://") || strings.Contains(s, "Zugangscode") || !strings.Contains(s, "Fernzugriff ist aus") {
		t.Errorf("ohne Code: %q", s)
	}
	if !strings.Contains(installerIssueText("AB\\4CD", "", 443), "AB4CD") {
		t.Error("Backslash im Code nicht entfernt")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "issue.d", "oraos.issue")
	if err := writeIssueFile(path, filepath.Join(dir, "fehlt", "agetty.reload"), s); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != s {
		t.Errorf("Datei: %q %v", b, err)
	}
}

func TestCheckLoopbackListen(t *testing.T) {
	for _, ok := range []string{"127.0.0.1:8090", "[::1]:8090", "localhost:8090", "127.0.0.2:1"} {
		if err := checkLoopbackListen(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{":8090", "0.0.0.0:8090", "192.168.1.5:8090", "[::]:8090", "example.org:80", "127.0.0.1"} {
		if err := checkLoopbackListen(bad); err == nil {
			t.Errorf("%s: kein Fehler", bad)
		}
	}
}

func TestAccessURLs(t *testing.T) {
	ips := []net.IP{
		net.ParseIP("2001:db8::5"), net.ParseIP("192.0.2.10"), net.ParseIP("fe80::1"),
		net.ParseIP("127.0.0.1"), net.ParseIP("198.51.100.7"),
	}
	got := accessURLs(":443", ips)
	want := []string{"https://192.0.2.10", "https://198.51.100.7", "https://[2001:db8::5]"}
	if !slices.Equal(got, want) {
		t.Errorf(":443 = %v, erwartet %v", got, want)
	}
	if got := accessURLs(":8443", ips[1:2]); !slices.Equal(got, []string{"https://192.0.2.10:8443"}) {
		t.Errorf(":8443 = %v", got)
	}
	// Feste Adresse (z. B. Entwicklung auf Loopback): nur diese.
	if got := accessURLs("127.0.0.1:8443", ips); !slices.Equal(got, []string{"https://127.0.0.1:8443"}) {
		t.Errorf("fest = %v", got)
	}
	if got := accessURLs("kaputt", ips); got == nil || len(got) != 0 {
		t.Errorf("kaputt = %#v", got)
	}
	if got := accessURLs(":443", nil); got == nil {
		t.Error("nil statt leerer Liste")
	}
}

func TestUniqueNames(t *testing.T) {
	got := uniqueNames("oraos", "oraos.local", "oraos", "oraos.local")
	if !slices.Equal(got, []string{"oraos", "oraos.local"}) {
		t.Errorf("%v", got)
	}
	if got := uniqueNames("", ".local", "nas"); !slices.Equal(got, []string{"nas"}) {
		t.Errorf("leerer Rechnername: %v", got)
	}
}

func TestPhysicalNICs(t *testing.T) {
	dir := t.TempDir()
	mk := func(name string, device, wireless bool) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if device {
			os.Mkdir(filepath.Join(p, "device"), 0o755)
		}
		if wireless {
			os.Mkdir(filepath.Join(p, "wireless"), 0o755)
		}
	}
	mk("lo", false, false)
	mk("enp2s0", true, false)
	mk("eno1", true, false)
	mk("wlp3s0", true, true)
	mk("docker0", false, false)
	mk("veth12", false, false)
	if got := physicalNICs(dir); !slices.Equal(got, []string{"eno1", "enp2s0"}) {
		t.Errorf("physicalNICs = %v", got)
	}
	if got := physicalNICs(filepath.Join(dir, "fehlt")); got != nil {
		t.Errorf("fehlender Ordner: %v", got)
	}
}

func TestStatfsUsed(t *testing.T) {
	if _, err := statfsUsed(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := statfsUsed(filepath.Join(t.TempDir(), "fehlt")); err == nil {
		t.Error("kein Fehler für fehlenden Pfad")
	}
}

func TestWaitParts(t *testing.T) {
	d, err := sysexec.ParseByID("/dev/disk/by-id/oraos-test-gibt-es-nicht")
	if err != nil {
		t.Fatal(err)
	}
	// Fehlende Partitionen: Zeitlimit mit verständlicher Meldung.
	err = waitParts(context.Background(), d, 300*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "nicht erschienen") {
		t.Errorf("Zeitlimit: %v", err)
	}
	// Abbruch wird durchgereicht.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitParts(ctx, d, time.Minute); !errors.Is(err, context.Canceled) {
		t.Errorf("Abbruch: %v", err)
	}
}
