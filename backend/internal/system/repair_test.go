package system

import (
	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
	"testing"
)

func TestRepair(t *testing.T) {
	s, _, admin, _ := newService(t)
	ctx := t.Context()
	stop, err := sysexec.SystemctlUnit("stop", "smbd")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Do(ctx, s.Run, "test.stop", stop); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, confirm string
		actor         plans.Actor
		want          int
	}{
		{"smbd", "smbd", plans.Actor{}, 403},
		{"orad", "orad", admin, 400},
		{"smbd", "docker", admin, 400},
		{"smbd", "smbd", admin, 0},
		{"smbd", "smbd", admin, 409},
	} {
		err := s.Repair(ctx, test.actor, test.name, test.confirm)
		if status(err) != test.want || (test.want == 0 && err != nil) {
			t.Fatalf("%+v: %v", test, err)
		}
	}
}

func TestServiceOutage(t *testing.T) {
	w := serviceWatch{}
	for i, active := range []bool{false, false, true, false, true, false, false, false, true, false, false} {
		if alert := w.down(ServiceState{Name: "smbd", Active: active}); alert != (i == 6 || i == 10) {
			t.Fatalf("Messung %d: Meldung=%t", i, alert)
		}
		if w.down(ServiceState{Name: "zfs-zed"}) {
			t.Fatal("Meldung für nie gestarteten Dienst")
		}
	}
}
