package rules

import (
	"strings"
	"testing"
)

// Der echte Backend-Code muss Regel 6 einhalten.
func TestBackendFollowsRule6(t *testing.T) {
	violations, err := CheckRule6("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Errorf("Regel 6 verletzt: %s", v)
	}
}

// Zulässige Beispiele dürfen keinen Alarm auslösen.
func TestRule6AllowsValidCode(t *testing.T) {
	violations, err := CheckRule6("testdata/ok")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Errorf("Fehlalarm: %s", v)
	}
}

// Jeder unzulässige Fall muss erkannt werden.
func TestRule6DetectsViolations(t *testing.T) {
	violations, err := CheckRule6("testdata/bad")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ file, kind, contains string }{
		{"internal/disks/exec.go", "paketgrenze", `"os/exec"`},
		{"internal/apps/proc.go", "paketgrenze", "os.StartProcess"},
		{"internal/apps/proc.go", "paketgrenze", "syscall.Exec"},
		{"internal/sysexec/shell.go", "shell", "/bin/sh"},
		{"internal/jobs/alias.go", "paketgrenze", `"C"`},
		{"internal/jobs/alias.go", "paketgrenze", `"os/exec"`},
		{"internal/jobs/alias.go", "shell", "bash -c true"},
		{"internal/netcfg/raw.go", "paketgrenze", "Punkt-Import"},
		{"internal/netcfg/raw.go", "paketgrenze", "unix.SYS_EXECVE"},
		{"internal/sysexec/helper/run.go", "paketgrenze", `"os/exec"`},
		{"internal/smart/concat.go", "shell", "/bin/bash"},
		{"internal/smart/concat.go", "shell", "zsh -c"},
		{"internal/itest/helper.go", "paketgrenze", `"os/exec"`},
		{"internal/itest/notag_test.go", "paketgrenze", `"os/exec"`},
		{"internal/itest/ortag_test.go", "paketgrenze", `"os/exec"`},
		{"internal/itest/shell_test.go", "shell", "/bin/sh"},
	}
	for _, w := range want {
		found := false
		for _, v := range violations {
			if v.File == w.file && v.Kind == w.kind && strings.Contains(v.What, w.contains) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("nicht erkannt: %s [%s] %s", w.file, w.kind, w.contains)
		}
	}
	if len(violations) != len(want) {
		for _, v := range violations {
			t.Logf("gefunden: %s", v)
		}
		t.Errorf("%d Verstöße gefunden, erwartet %d", len(violations), len(want))
	}
}

func TestIsShell(t *testing.T) {
	for _, s := range []string{"sh", "/bin/sh", "/usr/bin/bash", " dash ", "busybox", "zsh -c x"} {
		if !IsShell(s) {
			t.Errorf("IsShell(%q) = false", s)
		}
	}
	for _, s := range []string{"", "-c", "shell", "/usr/sbin/zpool", "smartctl", "share"} {
		if IsShell(s) {
			t.Errorf("IsShell(%q) = true", s)
		}
	}
}
