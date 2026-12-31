package system

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"oraos/internal/plans"
	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

func packageRunner(t *testing.T, s *Service, states ...string) *sysexectest.Fake {
	t.Helper()
	start, err := sysexec.SystemctlUnit("start", packageUnit)
	if err != nil || start.String() != "systemctl start --no-block oraos-packages.service" {
		t.Fatal(start, err)
	}
	probe, err := sysexec.SystemctlIsActive(packageUnit)
	if err != nil {
		t.Fatal(err)
	}
	f := sysexectest.New().On(start, sysexectest.Response{})
	for _, state := range states {
		f.On(probe, sysexectest.Response{Stdout: []byte(state + "\n"), ExitCode: 3})
	}
	s.Run = f
	return f
}

func TestPackageUpdateConfirmation(t *testing.T) {
	ctx := t.Context()
	s, _, admin, dir := newService(t)
	f := packageRunner(t, s, "activating", "inactive")
	u := NewUpdater(s, filepath.Join(dir, "updates"))
	n := &fakeNotifier{}
	plan := strings.Repeat("a", 64)
	if _, err := u.StartPackages(ctx, plans.Actor{}, "check", ""); status(err) != 403 {
		t.Fatalf("Mitglied: %v", err)
	}
	if _, err := u.StartPackages(ctx, admin, "upgrade", ""); status(err) != 400 {
		t.Fatalf("Aktion: %v", err)
	}
	if _, err := u.StartPackages(ctx, admin, "check", plan); status(err) != 400 {
		t.Fatalf("Plan bei Suche: %v", err)
	}
	if _, err := u.StartPackages(ctx, admin, "install", plan); status(err) != 409 {
		t.Fatalf("ohne Suche: %v", err)
	}
	if len(f.Calls()) != 0 {
		t.Fatal(f.Calls())
	}
	if st, err := u.StartPackages(ctx, admin, "check", ""); err != nil || st.State != UpdateChecking {
		t.Fatal(st, err)
	}
	if _, err := u.StartCheck(admin); status(err) != 409 {
		t.Fatalf("parallele oraOS-Suche: %v", err)
	}
	if _, err := u.StartInstall(ctx, admin); status(err) != 409 {
		t.Fatalf("paralleles oraOS-Update: %v", err)
	}
	if _, err := u.StartPackages(ctx, admin, "check", ""); status(err) != 409 {
		t.Fatalf("Doppelstart: %v", err)
	}
	if u.pollPackages(ctx, n) || !u.PackagesRunning() {
		t.Fatal("zu früh beendet")
	}
	ready := PackageStatus{State: "ready", Packages: []PackageChange{{Name: "zfs-dkms", Current: "2.3.8", Version: "2.3.9", ZFS: true}}, Plan: plan}
	if err := u.savePackages(ready); err != nil {
		t.Fatal(err)
	}
	if !u.pollPackages(ctx, n) || u.PackageStatus().Plan != plan || n.count() != 1 {
		t.Fatal(u.PackageStatus(), n.count())
	}
	for _, bad := range []string{"", strings.Repeat("b", 64), "--remove"} {
		if _, err := u.StartPackages(ctx, admin, "install", bad); status(err) != 409 {
			t.Fatal("alter oder falscher Plan akzeptiert", err)
		}
	}
	u.Busy = func(context.Context) string { return "Sicherung läuft." }
	if _, err := u.StartPackages(ctx, admin, "install", plan); status(err) != 409 {
		t.Fatal(err)
	}
	u.Busy = nil
	if st, err := u.StartPackages(ctx, admin, "install", plan); err != nil || st.State != UpdateInstalling {
		t.Fatal(st, err)
	}
	// Neustart von orad mitten in der Installation.
	before := len(f.Calls())
	u = NewUpdater(s, u.Dir)
	if !u.PackagesRunning() || len(f.Calls()) != before || len(u.packageWake) != 1 {
		t.Fatal("Autostart oder Sperre falsch", f.Calls())
	}
	if err := u.savePackages(PackageStatus{State: UpdateDone, Packages: []PackageChange{}}); err != nil {
		t.Fatal(err)
	}
	if !u.pollPackages(ctx, n) || u.PackagesRunning() || u.PackageStatus().State != UpdateDone {
		t.Fatal(u.PackageStatus())
	}
	if _, err := u.StartPackages(ctx, admin, "install", plan); status(err) != 409 {
		t.Fatal("Plan wiederverwendbar", err)
	}
}

func TestPackageUpdateInterrupted(t *testing.T) {
	s, _, admin, dir := newService(t)
	f := packageRunner(t, s, "", "failed")
	u := NewUpdater(s, filepath.Join(dir, "updates"))
	u.st.State = UpdateDownloading
	if _, err := u.StartPackages(t.Context(), admin, "check", ""); status(err) != 409 {
		t.Fatal("parallel zu oraOS", err)
	}
	u.st.State = UpdateIdle
	if _, err := u.StartPackages(t.Context(), admin, "check", ""); err != nil {
		t.Fatal(err)
	}
	if u.pollPackages(t.Context(), nil) {
		t.Fatal("D-Bus-Fehler als Ende behandelt")
	}
	if !u.pollPackages(t.Context(), nil) || u.PackageStatus().Error != "interrupted" {
		t.Fatal(u.PackageStatus(), f.Calls())
	}
	if err := os.WriteFile(filepath.Join(u.Dir, packageFile), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if NewUpdater(s, u.Dir).PackageStatus().State != UpdateFailed {
		t.Error("defektes Ergebnis akzeptiert")
	}
}

func TestPackageScheduleNeverInstalls(t *testing.T) {
	a, c, n, _ := newAuto(t, &atomic.Bool{})
	ctx := t.Context()
	f := packageRunner(t, a.U.S, "inactive")
	for _, mode := range []string{"off", "install"} {
		if err := a.U.S.Store.SetSetting(ctx, keyAutoSettings, "{\"mode\":\""+mode+"\",\"time\":\"04:00\"}"); err != nil {
			t.Fatal(err)
		}
		a.Disabled = "off"
		a.checkPackagesDue(ctx)
		if len(f.Calls()) != 0 {
			t.Fatal(f.Calls())
		}
		a.Disabled = ""
		if mode == "off" {
			a.checkPackagesDue(ctx)
			if len(f.Calls()) != 0 {
				t.Fatal(f.Calls())
			}
		}
	}
	a.U.packages = PackageStatus{State: UpdateFailed, Error: "module"}
	a.checkPackagesDue(ctx)
	if len(f.Calls()) != 0 {
		t.Fatal("DKMS-Fehler automatisch überschrieben")
	}
	a.U.packages = PackageStatus{State: UpdateIdle}
	for day := 0; day < 2; day++ {
		c.set(c.now().Add(time.Duration(day) * 24 * time.Hour))
		a.checkPackagesDue(ctx)
		if a.U.readPackages().State != UpdateChecking {
			t.Fatal("keine Suche", a.U.readPackages())
		}
		ready := PackageStatus{State: "ready", Plan: strings.Repeat("b", 64), Packages: []PackageChange{{Name: "apt"}}}
		if err := a.U.savePackages(ready); err != nil {
			t.Fatal(err)
		}
		if !a.U.pollPackages(ctx, n) {
			t.Fatal("Suche nicht beendet")
		}
		a.checkPackagesDue(ctx)
		if a.U.PackagesRunning() || n.count() != 1 {
			t.Fatal("doppelte Suche/Meldung", f.Calls(), n.count())
		}
	}
}
