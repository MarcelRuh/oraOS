package tlsutil

import (
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEnsure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c, err := Ensure(dir, []string{"keller", "keller.local", "Keller.local"}, []net.IP{net.ParseIP("192.168.1.5")}, now)
	if err != nil {
		t.Fatal(err)
	}
	x, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := x.VerifyHostname("keller.local"); err != nil {
		t.Error(err)
	}
	if err := x.VerifyHostname("192.168.1.5"); err != nil {
		t.Error(err)
	}
	if len(x.DNSNames) != 3 || x.NotAfter.Sub(now) < 9*365*24*time.Hour {
		t.Fatalf("DNS %v bis %v", x.DNSNames, x.NotAfter)
	}
	fi, err := os.Stat(filepath.Join(dir, KeyFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("Schlüssel: %v %v", fi.Mode(), err)
	}
	fp := Fingerprint(c)
	if len(fp) != 95 {
		t.Fatalf("Fingerabdruck %q", fp)
	}
	// Zweiter Aufruf: dasselbe Zertifikat.
	c2, err := Ensure(dir, []string{"anders"}, nil, now)
	if err != nil || Fingerprint(c2) != fp {
		t.Fatal("Zertifikat wurde neu erzeugt")
	}
	// Kaputte Datei: beiseitelegen, neu erzeugen.
	if err := os.WriteFile(filepath.Join(dir, CertFile), []byte("kaputt"), 0o644); err != nil {
		t.Fatal(err)
	}
	c3, err := Ensure(dir, nil, nil, now)
	if err != nil || Fingerprint(c3) == fp {
		t.Fatalf("kein neues Zertifikat: %v", err)
	}
	m, _ := filepath.Glob(filepath.Join(dir, "*.kaputt-*"))
	if len(m) != 2 {
		t.Fatalf("beiseitegelegt: %v", m)
	}
}
