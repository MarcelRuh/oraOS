//go:build integration

package sysexec

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
	"testing"
)

// StartTestGuest startet ausschließlich den kleinen TCG-Gast für den QMP-Test.
func StartTestGuest(t testing.TB, dir, run string, windows bool) {
	t.Helper()
	if ok, _ := regexp.MatchString("^/tmp/ovm[0-9]+$", run); !ok {
		t.Fatal("Unerwarteter Testpfad")
	}
	argv := []string{"-nodefaults", "-no-user-config", "-display", "none", "-accel", "tcg", "-m", "64",
		"-qmp", "unix:" + run + "/qmp,server=on,wait=off", "-qmp", "unix:" + run + "/test,server=on,wait=off",
		"-sandbox", "on,obsolete=deny,elevateprivileges=deny,spawn=deny,resourcecontrol=deny"}
	link := func(name string) string {
		if err := os.Link(filepath.Join(dir, name), filepath.Join(run, name)); err != nil {
			if err = os.Symlink(filepath.Join(dir, name), filepath.Join(run, name)); err != nil {
				t.Fatal(err)
			}
		}
		return filepath.Join(run, name)
	}
	argv = append(argv, "-drive", "file="+link("disk.raw")+",if=virtio,format=raw")
	if windows {
		code := "/usr/share/OVMF/OVMF_CODE_4M.fd"
		vars, err := os.ReadFile("/usr/share/OVMF/OVMF_VARS_4M.fd")
		if err != nil {
			t.Skip("OVMF fehlt")
		}
		if err := os.WriteFile(filepath.Join(dir, "uefi.fd"), vars, 0600); err != nil {
			t.Fatal(err)
		}
		argv = append(argv, "-machine", "q35", "-drive", "if=pflash,unit=0,format=raw,readonly=on,file="+code,
			"-drive", "if=pflash,unit=1,format=raw,file="+link("uefi.fd"))
	}
	cmd := exec.CommandContext(t.Context(), "/usr/bin/qemu-system-x86_64", argv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
}
