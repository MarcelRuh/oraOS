package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIssue(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "issue.d", "oraos.issue")
	reload := filepath.Join(dir, "agetty.reload")
	exp := time.Date(2026, 1, 2, 14, 30, 0, 0, time.Local)
	if err := writeIssue(path, reload, "ABCD-EFGH", exp); err != nil {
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
	if err := writeIssue(path, reload, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if strings.Contains(string(b), "Code") || !strings.Contains(string(b), "https://") {
		t.Errorf("nach Einrichtung: %q", b)
	}
	if !strings.Contains(issueText("A\\4B", exp), "A4B") {
		t.Error("Backslash im Code nicht entfernt")
	}
}
