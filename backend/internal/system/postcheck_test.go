package system

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"oraos/internal/disks"
	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

func TestPostUpdateChecks(t *testing.T) {
	s, _, _, dir := newService(t)
	fake := sysexectest.New()
	s.Run = fake
	fake.On(sysexec.DockerVersion(), sysexectest.Response{Stdout: []byte("28.0")})
	web := fstest.MapFS{"index.html": {Data: []byte(`<script type="module" src="/assets/app.js"></script>`)}, "assets/app.js": {Data: []byte("test")}}
	calls := 0
	storage := func(context.Context) (*disks.Inventory, error) {
		calls++
		return &disks.Inventory{FailClosed: true, Warnings: []string{"/dev/private"}}, nil
	}
	run := func() *PostCheck {
		u := NewUpdater(s, dir)
		u.RunPostCheck(t.Context(), storage, web)
		return u.Status().PostCheck
	}
	if run() != nil {
		t.Fatal("no update")
	}
	write(t, dir, ResultFile, `{"state":"done","version":"0.2.0"}`)
	if run() != nil || calls != 0 {
		t.Fatal("old service")
	}
	write(t, dir, ResultFile, `{"state":"done","version":"0.1.0"}`)
	p := run()
	if p == nil || p.Version != "0.1.0" || p.At <= 0 || len(p.Items) != 4 {
		t.Fatal(p)
	}
	for _, item := range p.Items {
		if (item.ID == "storage" && item.State != "warning") || (item.ID != "storage" && item.State != "ok") {
			t.Fatal(p)
		}
	}
	if saved := run(); saved == nil || calls != 1 || !slices.Equal(saved.Items[1].Reasons, []string{"drive_lock"}) {
		t.Fatal("report missing after restart or repeated test")
	}
	s.Version = "0.2.0"
	if run() != nil {
		t.Fatal("stale check")
	}
	delete(web, "assets/app.js")
	write(t, dir, ResultFile, `{"state":"done","version":"0.2.0"}`)
	p = run()
	if p == nil || p.Items[len(p.Items)-1].State != "warning" {
		t.Fatal(p)
	}
}

func TestStorageCheck(t *testing.T) {
	for _, tc := range []struct {
		inv     *disks.Inventory
		err     error
		state   string
		reasons []string
	}{
		{nil, errors.New("private output"), "warning", []string{"inventory"}},
		{nil, nil, "warning", []string{"inventory"}},
		{&disks.Inventory{}, nil, "unknown", []string{"no_disks"}},
		{&disks.Inventory{Warnings: []string{"private path"}}, nil, "warning", nil},
		{&disks.Inventory{Disks: []*disks.Disk{{}}}, nil, "ok", nil},
	} {
		got := storageCheck(tc.inv, tc.err)
		if got.ID != "storage" || got.State != tc.state || !slices.Equal(got.Reasons, tc.reasons) {
			t.Errorf("unexpected result %+v", got)
		}
	}
}

func TestPostUpdateHandoff(t *testing.T) {
	s, _, _, dir := newService(t)
	old := NewUpdater(s, dir)
	old.st.State = UpdateInstalling
	write(t, dir, ResultFile, `{"state":"done","version":"0.2.0"}`)
	old.loadResult() // Last poll while the old service is shutting down.
	s.Version = "v0.2.0"
	first := NewUpdater(s, dir)
	if !first.postPending {
		t.Fatal("previous service consumed result before restart")
	}
	// The pending marker survives a second restart before the checks finish.
	next := NewUpdater(s, dir)
	if !next.postPending {
		t.Fatal("lost pending check")
	}
	next.RunPostCheck(t.Context(), nil, nil)
	if p := next.Status().PostCheck; p == nil || p.Version != s.Version {
		t.Fatal(p)
	}
}

func TestPostUpdatePiCard(t *testing.T) {
	s, _, _, dir := newService(t)
	for _, tc := range []struct{ advice, want string }{{"sd", "ok"}, {"sdBusy", "warning"}} {
		s.pi.at = time.Now()
		s.pi.status = PiStatus{Pi: true, Temperature: new(40.0), Undervoltage: new(false), Throttled: new(false), Advice: []string{tc.advice}}
		write(t, dir, ResultFile, `{"state":"done","version":"0.1.0"}`)
		u := NewUpdater(s, dir)
		u.RunPostCheck(t.Context(), nil, nil)
		p := u.Status().PostCheck
		if p == nil || len(p.Items) != 5 || p.Items[3].ID != "pi" || p.Items[3].State != tc.want || slices.Contains(p.Items[3].Reasons, tc.advice) != (tc.want == "warning") {
			t.Fatalf("%s: %+v", tc.advice, p)
		}
	}
}
