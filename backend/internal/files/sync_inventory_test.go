package files

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSyncOfflineInventory(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Catalog = true
	s.p.CheckDays = 2
	s.p.Exclude = []string{"*.tmp"}
	s.save()
	write(t, filepath.Join(s.tank, "Grüße.txt"), "abc")
	write(t, filepath.Join(s.tank, "ignored.tmp"), "def")
	s.run()
	lookup := func(q string) Inventory {
		t.Helper()
		inv, err := s.j.Inventory(s.ctx, q)
		if err != nil || len(inv.Routes) != 1 {
			t.Fatal(inv, err)
		}
		return inv
	}
	before := lookup("GRÜ")
	if len(before.Matches) != 1 || before.Matches[0].Path != "Grüße.txt" || !before.Routes[0].Online || before.Routes[0].Files != 2 || before.Routes[0].Bytes != 9 || before.Routes[0].Stamp == 0 || before.Routes[0].Success == 0 {
		t.Fatal(before)
	}
	if err := os.Rename(s.dest, s.dest+".offline"); err != nil {
		t.Fatal(err)
	}
	s.j = &SyncJobs{Folders: s.j.Folders}
	if inv := lookup(".txt"); len(inv.Matches) != 1 || inv.Routes[0].Online {
		t.Fatal(inv)
	}
	if inv := lookup("%"); len(inv.Matches) != 0 {
		t.Fatal(inv)
	}
	if err := os.Rename(s.dest+".offline", s.dest); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(s.tank, s.tank+".offline"); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.dest, "added"), "xyz")
	s.action("verify", "")
	if st := s.wait("done"); !st.Checking || st.Transferred != 0 {
		t.Fatal(st)
	}
	target := filepath.Join(s.dest, "Grüße.txt")
	write(t, target, "xyz")
	s.action("verify", "")
	if st := s.wait("error"); !st.Checking || st.Current != "Grüße.txt" {
		t.Fatal(st)
	}
	s.check(target, "xyz")
	if inv := lookup("grü"); len(inv.Matches) != 1 || inv.Routes[0].Stamp != before.Routes[0].Stamp || inv.Routes[0].Success != before.Routes[0].Success {
		t.Fatal(inv)
	}
	s.p.Catalog = false
	s.p.CheckDays = 0
	s.save()
	if inv := lookup("grü"); len(inv.Matches) > 0 || inv.Routes[0].Stamp != 0 {
		t.Fatal(inv)
	}
	db, err := s.s.Store.SyncHistory(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err = db.QueryRowContext(s.ctx, "SELECT count(*) FROM inventory_files").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestSyncCheckWindow(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Catalog = true
	s.p.CheckDays = 1
	s.p.Time = "22:00"
	s.p.Until = "02:00"
	s.save()
	write(t, filepath.Join(s.tank, "hello"), "hello")
	s.run()
	write(t, filepath.Join(s.dest, "hello"), "other")
	now := time.Now().UTC().AddDate(0, 0, 3)
	now = time.Date(now.Year(), now.Month(), now.Day(), 2, 0, 0, 0, time.UTC)
	if err := s.j.tick(s.ctx, now); err != nil || s.j.Running() || s.view().Status.Checking {
		t.Fatal("outside window", err)
	}
	now = now.Add(23 * time.Hour)
	if err := s.j.tick(s.ctx, now); err != nil {
		t.Fatal(err)
	}
	if st := s.wait("error"); !st.Checking {
		t.Fatal(st)
	}
	s.check(filepath.Join(s.dest, "hello"), "other")
	start, ok := startWindow(time.Date(2026, 12, 28, 1, 59, 0, 0, time.UTC), s.p.Time, s.p.Until)
	if !ok || start.Day() != 27 || validWindow("03:00", "03:00") || validWindow("02:00", "25:00") {
		t.Fatal(start)
	}
}
func TestSyncWatchSuccess(t *testing.T) {
	d := Destination{Since: 10, Success: 20}
	if _, warn := watchSuccess(&d, 1, false, 86421); warn {
		t.Fatal("offline")
	}
	if _, warn := watchSuccess(&d, 1, true, 86419); warn {
		t.Fatal("too soon")
	}
	if changed, warn := watchSuccess(&d, 1, true, 86420); !changed || !warn {
		t.Fatal(d)
	}
	if _, warn := watchSuccess(&d, 1, true, 86421); warn {
		t.Fatal("duplicate")
	}
}

func TestSyncMediaActivity(t *testing.T) {
	for _, c := range []struct {
		entry     string
		nat, want bool
	}{
		{"1: 00000000:1FA0 012A:9999 01", false, true},
		{"1: 00000000:1FA0 012A:9999 0A", false, false},
		{"1: 00000000:1234 012A:1FA0 01", false, false},
		{"tcp 6 22 ESTABLISHED src=ip dport=32400", true, true},
		{"tcp 6 22 ESTABLISHED src=ip dport=443 dport=8920", true, false},
	} {
		if mediaConnections(strings.NewReader(c.entry), c.nat) != c.want {
			t.Fatal(c)
		}
	}
}

func TestSyncEjectGuards(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Eject = true
	if s.p.validate() == nil {
		t.Fatal("local directory")
	}
	s.p.Targets = []string{"@backup:disk"}
	s.p.Quick = true
	if s.p.validate() == nil {
		t.Fatal("quick comparison")
	}
	s.p.Quick = false
	if err := s.p.validate(); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.j.Eject = func(_ context.Context, id string, mount uint64) error {
		calls++
		if id != s.p.Targets[0] || mount != 17 {
			t.Fatal(id, mount)
		}
		if calls == 1 {
			return errors.New("busy")
		}
		return nil
	}
	ctx, cancel := context.WithCancel(s.ctx)
	cancel()
	x := syncRun{jobs: s.j, ctx: ctx, plan: s.p, ejectMount: 17}
	if x.eject() == nil || calls != 0 {
		t.Fatal("cancelled")
	}
	x.ctx = s.ctx
	if x.eject() == nil || s.view().Status.Ejected {
		t.Fatal("busy")
	}
	if err := x.eject(); err != nil || !s.view().Status.Ejected || calls != 2 {
		t.Fatal(err, calls)
	}
	if s.j.Action(s.ctx, s.a, "adopt", s.p.Revision, "invalid") == nil || s.j.Action(s.ctx, s.a, "replace", s.p.Revision, "@backup:new") == nil {
		t.Fatal("unverified replacement")
	}
}
