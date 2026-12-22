//go:build medialive

package vms

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/plans"
	"oraos/internal/sysexec"
)

// Manueller Netztest mit echtem Download und Wiederherstellung (rund 6 GiB).
func TestLiveDebian(t *testing.T) {
	s, runner, c := setup(t)
	admin := plans.Actor{Admin: true}
	s.probe = func() Overview { return Overview{Available: true, MaxCPUs: 4, MaxMemory: 4096, Free: 8 * gib} }
	c.Template, c.ISO, c.Disk = "debian13", "auto", 4
	vm, err := s.Create(t.Context(), admin, c)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := s.load(vm.ID)
	if err != nil || !strings.HasPrefix(loaded.ISO, "debian-13.") || loaded.ISO != vm.ISO {
		t.Fatalf("Konfiguration %+v %v", loaded, err)
	}
	info, err := os.Stat(filepath.Join(s.dir, vm.ID, "boot.iso"))
	if err != nil || info.Size() == 0 {
		t.Fatal("ISO fehlt", err)
	}
	t.Log(vm.ISO, info.Size())
	// Nur systemd ist simuliert. Die heruntergeladene ISO muss auch dann
	// wiederherstellbar sein, wenn sie keinen Ursprung in „Dateien“ hat.
	cmd, err := sysexec.VMStatus(vm.ID)
	if err != nil {
		t.Fatal(err)
	}
	resp := status("inactive", "")
	resp.Stdout = []byte(strings.ReplaceAll(string(resp.Stdout), testID, vm.ID))
	runner.On(cmd, resp)
	folder := t.TempDir()
	b, err := s.Backup(t.Context(), admin, vm.ID, folder)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.eject(vm); err != nil {
		t.Fatal(err)
	}
	if err := s.remove(vm.ID); err != nil {
		t.Fatal(err)
	}
	copyVM, err := s.RestoreBackup(t.Context(), admin, folder, b.File, vm.Name)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(s.dir, copyVM.ID, "boot.iso"))
	if err != nil || fi.Size() != info.Size() || copyVM.ISO != vm.ISO || copyVM.State != "stopped" || copyVM.ID == vm.ID {
		t.Fatalf("Wiederherstellung %+v %v", copyVM, err)
	}
	t.Log("Archivgröße", b.Size, "ISO wiederhergestellt", fi.Size())
}

// Nur die Verfügbarkeit des Microsoft-Links prüfen, keine Windows-ISO speichern.
func TestLiveWindows(t *testing.T) {
	c := mediaClient()
	m, err := resolveWindows(t.Context(), c, "auto")
	if err != nil {
		t.Fatal(err)
	}
	r, err := fetchMedia(t.Context(), c, m.link)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.ContentLength <= 0 || r.ContentLength > 16*gib {
		t.Fatal("Größe", r.ContentLength)
	}
	t.Log(m.name, r.ContentLength)
}
