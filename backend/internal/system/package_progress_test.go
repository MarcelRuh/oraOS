package system

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPackageProgressSurvivesRestart(t *testing.T) {
	s, _, admin, dir := newService(t)
	packageRunner(t, s, "failed")
	u := NewUpdater(s, filepath.Join(dir, "updates"))
	st, err := u.StartPackages(t.Context(), admin, "check", "")
	if err != nil || st.Progress == nil || st.Progress.Stage != "refresh" {
		t.Fatal(st, err)
	}

	file := filepath.Join(u.Dir, packageProgressFile)
	write := func(step PackageStep) {
		t.Helper()
		b, err := json.Marshal(step)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	now := st.Progress.StartedAt
	step := PackageStep{Stage: "modules", Kernel: "6.12.57+deb13-amd64", StartedAt: now.Add(-time.Hour), UpdatedAt: now}
	write(step)
	if got := u.PackageStatus(); got.Progress == nil || got.Progress.Stage != "refresh" {
		t.Fatalf("fremder Lauf: %+v", got)
	}
	if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := u.PackageStatus(); got.State != UpdateChecking || got.Progress == nil || got.Progress.Stage != "refresh" {
		t.Fatal(got)
	}
	step.StartedAt = now
	write(step)
	u = NewUpdater(s, u.Dir)
	if got := u.PackageStatus(); got.State != UpdateChecking || got.Progress == nil || got.Progress.Kernel != step.Kernel {
		t.Fatalf("Fortschritt nach Neustart: %+v", got)
	}
	if !u.pollPackages(t.Context(), nil) {
		t.Fatal("Ende des Paketdienstes fehlt")
	}
	got := u.PackageStatus()
	if got.State != UpdateFailed || got.Error != "interrupted" || got.Progress == nil || got.Progress.Stage != "modules" {
		t.Fatal(got)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("alte Fortschrittsdatei: %v", err)
	}
}

func TestPackageProgressDoesNotChangePlan(t *testing.T) {
	s, _, _, dir := newService(t)
	u := NewUpdater(s, filepath.Join(dir, "updates"))
	now := time.Now().UTC()
	st := PackageStatus{
		State: UpdateInstalling, Plan: "confirmed",
		Packages: []PackageChange{{Name: "zfs-dkms", Version: "2.3.9", ZFS: true}},
		Progress: &PackageStep{Stage: "refresh", StartedAt: now, UpdatedAt: now},
	}
	if err := u.savePackages(st); err != nil {
		t.Fatal(err)
	}
	u = NewUpdater(s, u.Dir)
	for _, percent := range []int{0, 52, 100, 101} {
		b, err := json.Marshal(map[string]any{
			"stage": "install", "startedAt": now, "updatedAt": now, "percent": percent,
			"package": "zfs-dkms", "action": "configure", "state": "done", "plan": "other", "packages": []string{},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(u.Dir, packageProgressFile), b, 0600); err != nil {
			t.Fatal(err)
		}
		got := u.PackageStatus()
		if got.State != UpdateInstalling || got.Plan != st.Plan || len(got.Packages) != 1 || got.Progress == nil {
			t.Fatalf("Auftrag geändert: %+v", got)
		}
		p := got.Progress.Percent
		if percent <= 100 && (p == nil || *p != percent) || percent > 100 && p != nil {
			t.Fatalf("Prozent %d: %+v", percent, got.Progress)
		}
	}
}
