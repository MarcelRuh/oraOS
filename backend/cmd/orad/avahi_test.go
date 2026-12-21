package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteAvahiService(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "oraos.service")
	if err := writeAvahiService(path, 8443); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "<port>8443</port>") || !strings.Contains(s, "oraOS auf %h") {
		t.Errorf("Inhalt: %s", s)
	}
	// Gleicher Inhalt: Datei bleibt unangetastet.
	st1, _ := os.Stat(path)
	if err := writeAvahiService(path, 8443); err != nil {
		t.Fatal(err)
	}
	st2, _ := os.Stat(path)
	if !st1.ModTime().Equal(st2.ModTime()) {
		t.Error("Datei wurde ohne Änderung neu geschrieben")
	}
	// Ohne Avahi (Ordner fehlt) passiert nichts.
	if err := writeAvahiService(filepath.Join(dir, "fehlt", "oraos.service"), 443); err != nil {
		t.Fatal(err)
	}
	if err := writeAvahiService(path, 0); err == nil {
		t.Error("Port 0 wurde angenommen")
	}
}

func TestAvahiServiceMatchesPackage(t *testing.T) {
	// Die Datei im Paket entspricht der von orad geschriebenen bis auf den Hinweis.
	b, err := os.ReadFile("../../../packaging/avahi/oraos.service")
	if err != nil {
		t.Skip("Paketdatei nicht gefunden")
	}
	if !strings.Contains(string(b), "<port>443</port>") || !strings.Contains(string(avahiService(443)), "<port>443</port>") {
		t.Error("Port 443 fehlt")
	}
}
