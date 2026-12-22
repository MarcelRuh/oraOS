package fakesys

import (
	"context"
	"strings"
	"testing"

	"oraos/internal/disks"
	"oraos/internal/sysexec"
)

func scan(t *testing.T, s *System) *disks.Inventory {
	t.Helper()
	inv, err := s.Scanner(false).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return inv
}

func TestScanClassifiesDisks(t *testing.T) {
	s := New()
	inv := scan(t, s)
	if len(inv.Disks) != 5 {
		t.Fatalf("%d Platten, erwartet 5", len(inv.Disks))
	}
	type want struct {
		role disks.Role
		data bool
	}
	wants := map[string]want{
		"/dev/sda": {disks.RoleSystem, true},
		"/dev/sdb": {disks.RoleAvailable, false},
		"/dev/sdc": {disks.RoleAvailable, false},
		"/dev/sdd": {disks.RoleAvailable, true},
		"/dev/sde": {disks.RoleAvailable, false},
	}
	if inv.FailClosed || !inv.ZFSAvailable {
		t.Fatalf("FailClosed=%v ZFSAvailable=%v %v", inv.FailClosed, inv.ZFSAvailable, inv.Warnings)
	}
	for _, d := range inv.Disks {
		w := wants[d.DevPath]
		if w.role != d.Role || (d.Role == disks.RoleAvailable && w.data != d.HasData) {
			t.Errorf("%s: Rolle %q/Daten %v, erwartet %q/%v (%v)", d.DevPath, d.Role, d.HasData, w.role, w.data, d.Reasons)
		}
		if !strings.HasPrefix(d.ByID, sysexec.ByIDDir) {
			t.Errorf("%s: by-id fehlt: %q", d.DevPath, d.ByID)
		}
	}
}

func TestCreateAndDestroyPool(t *testing.T) {
	s := New()
	b, c := sysexec.ByID(s.Disk("/dev/sdb").ByID()), sysexec.ByID(s.Disk("/dev/sdc").ByID())
	cmd, err := sysexec.ZpoolCreate("tank", []sysexec.Vdev{{Kind: sysexec.VdevMirror, Disks: []sysexec.ByID{b, c}}},
		sysexec.CreateOptions{Ashift: 12})
	if err != nil {
		t.Fatal(err)
	}
	// Ohne Freigabe verweigert (wie der echte Runner).
	if _, err := s.Run(context.Background(), cmd); err == nil {
		t.Fatal("zpool create ohne Freigabe lief durch")
	}
	ctx := sysexec.WithPermit(context.Background(), sysexec.Permit{PlanID: "p1",
		Check: func(context.Context, sysexec.Cmd) error { return nil }})
	if _, err := s.Run(ctx, cmd); err != nil {
		t.Fatalf("zpool create: %v", err)
	}
	if got := s.Pools(); len(got) != 1 || got[0] != "tank" {
		t.Fatalf("Pools = %v", got)
	}
	inv := scan(t, s)
	for _, d := range inv.Disks {
		if (d.DevPath == "/dev/sdb" || d.DevPath == "/dev/sdc") && (d.Role != disks.RoleInUse || d.Pool != "tank") {
			t.Errorf("%s: Rolle %q Pool %q, erwartet in_use/tank", d.DevPath, d.Role, d.Pool)
		}
	}
	// Zweites Mal: Platten belegt.
	if _, err := s.Run(ctx, cmd); err == nil {
		t.Fatal("zweites zpool create lief durch")
	}
	d, _ := sysexec.ZpoolDestroy("tank")
	if _, err := s.Run(ctx, d); err != nil {
		t.Fatalf("destroy: %v", err)
	}
	if len(s.Pools()) != 0 {
		t.Fatal("Pool nicht entfernt")
	}
	if len(s.Destructive()) != 3 { // create, abgelehntes create, destroy
		t.Fatalf("Destructive = %v", s.Destructive())
	}
}

func TestDatasetsAndSnapshots(t *testing.T) {
	s := New()
	ctx := sysexec.WithPermit(context.Background(), sysexec.Permit{PlanID: "p", Op: "t",
		Check: func(context.Context, sysexec.Cmd) error { return nil }})
	run := func(c sysexec.Cmd, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.Run(ctx, c)
		return err
	}
	b := s.Disk("/dev/sdb").ByID()
	if err := run(sysexec.ZpoolCreate("tank", []sysexec.Vdev{{Kind: sysexec.VdevSingle,
		Disks: []sysexec.ByID{sysexec.ByID(b)}}}, sysexec.CreateOptions{})); err != nil {
		t.Fatal(err)
	}
	if err := run(sysexec.ZfsCreate("tank/fotos", 0, "folder")); err != nil {
		t.Fatal(err)
	}
	if err := run(sysexec.ZfsCreate("tank/fotos", 0, "folder")); err == nil {
		t.Fatal("doppeltes create lief durch")
	}
	if err := run(sysexec.ZfsSnapshot("tank/fotos@a")); err != nil {
		t.Fatal(err)
	}
	if err := run(sysexec.ZfsSnapshot("tank/fotos@b")); err != nil {
		t.Fatal(err)
	}
	if err := run(sysexec.ZfsRollback("tank/fotos@a")); err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshots(); len(got) != 1 || got[0] != "tank/fotos@a" {
		t.Fatalf("Schnappschüsse nach Rollback = %v", got)
	}
	res, err := s.Run(ctx, sysexec.ZfsListAll())
	if err != nil || !strings.Contains(string(res.Stdout), `"tank/fotos"`) {
		t.Fatalf("zfs list = %s, %v", res.Stdout, err)
	}
	if err := run(sysexec.ZfsDestroy("tank/fotos")); err != nil {
		t.Fatal(err)
	}
	if got := s.Datasets(); len(got) != 1 || len(s.Snapshots()) != 0 {
		t.Fatalf("nach destroy: %v %v", got, s.Snapshots())
	}
}

func TestContainerUsage(t *testing.T) {
	s := New()
	s.projects["oraos-b"], s.projects["oraos-a"] = "exited", "running"
	res, err := s.Run(context.Background(), sysexec.ContainerList())
	a, b := containerID("oraos-a"), containerID("oraos-b")
	if want := `{"id":"` + a + `","image":"","name":"oraos-a-app-1","networks":"oraos-a_default","project":"oraos-a","state":"running","status":"Up 5 minutes"}` + "\n" +
		`{"id":"` + b + `","image":"","name":"oraos-b-app-1","networks":"oraos-b_default","project":"oraos-b","state":"exited","status":"Exited (0) 1 minute ago"}` + "\n"; err != nil || string(res.Stdout) != want {
		t.Fatalf("docker ps = %s, %v", res.Stdout, err)
	}
	stats := func(ids ...string) (string, error) {
		c, err := sysexec.ContainerStats(ids)
		if err != nil {
			t.Fatal(err)
		}
		res, err := s.Run(context.Background(), c)
		return string(res.Stdout), err
	}
	out, err := stats(a, b)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if err != nil || len(lines) != 2 || !strings.Contains(lines[0], `MiB / 15.5GiB"`) || strings.Contains(lines[0], `"pids":"0"`) ||
		!strings.Contains(lines[0], `"net":"`) || !strings.Contains(lines[0], `"block":"`) || strings.Contains(lines[0], `"0B / 0B"`) {
		t.Fatalf("docker stats = %s, %v", out, err)
	}
	if want := `{"block":"0B / 0B","cpu":"0.00%","id":"` + b + `","mem":"0B / 0B","net":"0B / 0B","pids":"0"}`; lines[1] != want {
		t.Fatalf("beendeter Container = %s", lines[1])
	}
	if _, err := stats(a, strings.Repeat("0", 64)); err == nil {
		t.Fatal("unbekannter Container wurde gemessen")
	}
}
