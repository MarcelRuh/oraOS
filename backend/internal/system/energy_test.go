package system

import (
	"bufio"
	"context"
	"strings"
	"testing"
	"time"

	"oraos/internal/disks"
	"oraos/internal/plans"
	"oraos/internal/sysexec"
)

func TestEnergySchedule(t *testing.T) {
	s, fs, a, _ := newService(t)
	ctx := t.Context()
	e := &Energy{S: s}
	in := EnergyInput{Action: "schedule", Time: "21:35"}
	if status(e.Change(ctx, a, in)) != 400 {
		t.Fatal("ohne Bestätigung")
	}
	in.Confirm = true
	if status(e.Change(ctx, plans.Actor{}, in)) != 403 {
		t.Fatal("ohne Rechte")
	}
	if err := e.Change(ctx, a, in); err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation(s.Timezone(ctx))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 21, 35, 0, 0, zone)
	e.Busy = func(context.Context) string { return "Sicherung" }
	if status(e.step(ctx, at)) != 409 {
		t.Fatal("Sicherung nicht berücksichtigt")
	}
	e.Busy = nil
	calls := 0
	s.BeforePower = func(context.Context) error { calls++; return nil }
	for _, now := range []time.Time{at.Add(time.Second), at.AddDate(0, 0, 1), at.AddDate(0, 0, 1).Add(time.Second)} {
		if err := e.step(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("%d statt einer Anforderung", calls)
	}
	for deadline := time.Now().Add(time.Second); fs.Power() != "poweroff"; {
		if time.Now().After(deadline) {
			t.Fatal("kein Ausschalten")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestEnergyHardware(t *testing.T) {
	s, _, a, _ := newService(t)
	s.Dev = true
	d := &disks.Disk{Role: disks.RoleAvailable, ByID: "/dev/disk/by-id/ata-X", Serial: "X", Rotational: true, Transport: "sata"}
	inv := &disks.Inventory{Disks: []*disks.Disk{d}}
	locked := false
	e := Energy{S: s, LockDisk: func(id string, run func() error) error {
		if id != d.ByID {
			t.Fatal("falsche Platte")
		}
		locked = true
		defer func() { locked = false }()
		return run()
	}, Identify: func(context.Context) (*disks.Inventory, error) {
		if !locked {
			t.Fatal("keine Sperre")
		}
		return inv, nil
	}}
	in := EnergyInput{Action: "standby", ID: d.ByID, Minutes: 30, Confirm: true}
	if err := e.Change(t.Context(), a, in); err != nil {
		t.Fatal(err)
	}
	d.Role = disks.RoleSystem
	if status(e.Change(t.Context(), a, in)) != 409 {
		t.Fatal("Systemplatte")
	}
	d.Role = disks.RoleAvailable
	d.Rotational = false
	if status(e.Change(t.Context(), a, in)) != 409 {
		t.Fatal("SSD")
	}
	d.Rotational = true
	inv.FailClosed = true
	e.restore(t.Context())
	if !e.failed[d.ByID] {
		t.Fatal("unsichere Erkennung beim Start")
	}
	if _, err := sysexec.Standby("/dev/sdb", 30); err == nil {
		t.Fatal("Kernelname")
	}
	if _, err := sysexec.WakeOnLAN("-h", true); err == nil {
		t.Fatal("Option")
	}
	c, err := sysexec.Standby(d.ByID, 30)
	if err != nil || c.Class() != sysexec.Change || c.Args()[1] != "241" {
		t.Fatal(c, err)
	}
}
func TestNUT(t *testing.T) {
	const reply = "VAR home ups.status \"OB LB\"\nVAR home battery.charge \"14\"\n"
	var out strings.Builder
	state, pct := nutValues(bufio.NewReader(strings.NewReader(reply)), &out, "home")
	if !isLow(state) || pct == nil || *pct != 14 || out.String() != "GET VAR home ups.status\nGET VAR home battery.charge\n" {
		t.Fatal(state, pct, out.String())
	}
	if isLow("OL LB") || isLow("OB") || !isLow("FSD") || upsName.MatchString("home\nSET") {
		t.Fatal("USV-Zustand")
	}
	if status, _ := nutValues(bufio.NewReader(strings.NewReader(reply)), &out, "wrong"); status != "" {
		t.Fatal(status)
	}
}

type upsNotifications []string

func (n *upsNotifications) Notify(_ context.Context, level, _, _, _ string) { *n = append(*n, level) }

func TestUPSMonitor(t *testing.T) {
	var messages upsNotifications
	e := Energy{Notify: &messages}
	for _, status := range []string{"OL", "OB", "OL", "OB", "OB", "OB", "OB LB", "OB LB", "", "", ""} {
		if e.observeUPS(t.Context(), status, false) {
			t.Fatal("Abschaltung trotz reiner Überwachung")
		}
	}
	if strings.Join(messages, ",") != "warning,critical,warning" {
		t.Fatal(messages)
	}
	for i, status := range []string{"OB LB", "", "OB LB", "OB LB", "OB LB", "OB LB", "FSD", "FSD", "OL", "OL", "OB"} {
		if stop := e.observeUPS(t.Context(), status, true); stop != (i == 3 || i == 7) {
			t.Fatalf("Messung %d: abschalten=%t", i, stop)
		}
	}
}
