package vms

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/files"
	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

const testID = "0123456789abcdef"

func setup(t *testing.T) (*Service, *sysexectest.Fake, Config) {
	t.Helper()
	runner := sysexectest.New()
	s := New(runner, nil, &files.Service{SystemRoot: t.TempDir()}, false)
	s.dir = t.TempDir()
	s.probe = func() Overview { return Overview{Available: true, MaxCPUs: 4, MaxMemory: 4096, Free: 3 * gib} }
	c := Config{Name: "Gäste 1", CPUs: 2, Memory: 512, Disk: 1, ISO: "/DATA/Linux.ISO"}
	return s, runner, c
}

func fixture(t *testing.T, s *Service, c Config) string {
	t.Helper()
	dir := filepath.Join(s.dir, testID)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := config(dir, c); err != nil {
		t.Fatal(err)
	}
	return dir
}

func status(state, inv string) sysexectest.Response {
	return sysexectest.Response{Stdout: []byte("Id=oraos-vm@" + testID + ".service\nLoadState=loaded\nActiveState=" + state + "\nInvocationID=" + inv + "\n")}
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var se *svc.Error
	if !errors.As(err, &se) || se.Code != code {
		t.Fatalf("Fehler %v, erwartet %q", err, code)
	}
}

func TestCreateChecks(t *testing.T) {
	s, _, c := setup(t)
	ctx := t.Context()
	if err := c.validate(s.probe()); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.Name = "../disk" },
		func(c *Config) { c.Name = "VM\nRAM=8192" },
		func(c *Config) { c.Name = strings.Repeat("Ü", 41) },
		func(c *Config) { c.Memory = 255 },
		func(c *Config) { c.Memory = 4097 },
		func(c *Config) { c.CPUs = 0 },
		func(c *Config) { c.CPUs = 5 },
		func(c *Config) { c.Disk = 2049 },
		func(c *Config) { c.Disk = 0 },
		func(c *Config) { c.ISO = "/DATA/../Linux.iso" },
		func(c *Config) { c.ISO = "/DATA/Linux.img" },
	} {
		bad := c
		change(&bad)
		if _, err := s.Create(ctx, plans.Actor{}, bad); err == nil {
			t.Errorf("Akzeptiert: %+v", bad)
		}
	}
	iso := filepath.Join(s.files.SystemRoot, "Linux.ISO")
	if err := unix.Mkfifo(iso, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := s.Create(ctx, plans.Actor{}, c)
	wantCode(t, err, "not_a_file")
	if err := os.Remove(iso); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(iso, []byte("keine ISO"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.Create(ctx, plans.Actor{}, c)
	wantCode(t, err, "vm_iso")
	data := make([]byte, 17*2048)
	copy(data[16*2048+1:], "CD001")
	if err := os.WriteFile(iso, data, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.Create(ctx, plans.Actor{}, c)
	wantCode(t, err, "vm_space")
	if entries, err := os.ReadDir(s.dir); err != nil || len(entries) > 0 {
		t.Fatalf("Reste nach Abbruch: %v, %v", entries, err)
	}
	fixture(t, s, c)
	c.Name = "GÄSTE 1"
	_, err = s.Create(ctx, plans.Actor{}, c)
	wantCode(t, err, "vm_exists")
}

func TestPrivateCopyAndEject(t *testing.T) {
	s, runner, c := setup(t)
	dir := fixture(t, s, c)
	src := filepath.Join(s.files.SystemRoot, "Linux.ISO")
	if err := os.WriteFile(src, []byte("Original"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := copyISO(ctx, f, fi, filepath.Join(dir, "cancel")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "boot.iso")
	if err := copyISO(t.Context(), f, fi, dest); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "Original" {
		t.Fatalf("Kopie: %v %v", data, err)
	}
	cmd, _ := sysexec.VMStatus(testID)
	runner.On(cmd, status("active", "1")).On(cmd, status("inactive", ""))
	req := Request{Action: "eject"}
	wantCode(t, s.Action(t.Context(), plans.Actor{}, testID, req), "vm_state")
	if err := s.Action(t.Context(), plans.Actor{}, testID, req); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Kopie noch da: %v", err)
	}
	if data, err := os.ReadFile(src); err != nil || string(data) != "Original" {
		t.Errorf("Original verändert: %v", err)
	}
	v, err := s.load(testID)
	if err != nil || v.ISO != "" || strings.Contains(v.hardware(false, ""), "cdrom") {
		t.Fatalf("ISO noch eingelegt: %+v %v", v, err)
	}
}

func TestStopRequiresSameRunAndSingleConfirmation(t *testing.T) {
	s, runner, c := setup(t)
	fixture(t, s, c)
	ctx := t.Context()
	cmd, _ := sysexec.VMStatus(testID)
	stop, _ := sysexec.VMCommand(testID, "stop")
	runner.On(cmd, status("active", "alt")).On(cmd, status("active", "neu")).On(stop, sysexectest.Response{})
	a := plans.Actor{SessionID: 55}
	preview := func() Request {
		p, err := s.Preview(ctx, a, testID, "stop")
		if err != nil {
			t.Fatal(err)
		}
		return Request{Action: "stop", Token: p.Token, Confirm: c.Name}
	}
	wantCode(t, s.Action(ctx, a, testID, preview()), "vm_preview")
	r := preview()
	wantCode(t, s.Action(ctx, plans.Actor{SessionID: 56}, testID, r), "vm_preview")
	wrong := r
	wrong.Confirm = "andere Maschine"
	wantCode(t, s.Action(ctx, a, testID, wrong), "vm_preview")
	p := s.previews[r.Token]
	p.Until = time.Now().Add(-time.Second)
	s.previews[r.Token] = p
	wantCode(t, s.Action(ctx, a, testID, r), "vm_preview")
	r = preview()
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- s.Action(ctx, a, testID, r) }()
	}
	e1, e2 := <-done, <-done
	if (e1 == nil) == (e2 == nil) {
		t.Fatalf("Einmalige Bestätigung: %v %v", e1, e2)
	}
	if ops := runner.Destructive(); len(ops) != 1 || ops[0] != stop.String() {
		t.Fatalf("Befehle: %v", ops)
	}
}

func TestDeleteOnlyStoppedAndConfirmed(t *testing.T) {
	s, runner, c := setup(t)
	dir := fixture(t, s, c)
	ctx := t.Context()
	a := plans.Actor{SessionID: 10}
	cmd, _ := sysexec.VMStatus(testID)
	runner.On(cmd, sysexectest.Response{Err: errors.New("systemd fehlt")}).On(cmd, status("active", "eins")).On(cmd, status("inactive", ""))
	_, err := s.Preview(ctx, a, testID, "delete")
	wantCode(t, err, "vm_unknown")
	_, err = s.Preview(ctx, a, testID, "delete")
	wantCode(t, err, "vm_state")
	r := Request{Action: "delete", Confirm: c.Name}
	wantCode(t, s.Action(ctx, a, testID, r), "vm_preview")
	p, err := s.Preview(ctx, a, testID, "delete")
	if err != nil {
		t.Fatal(err)
	}
	r.Token = p.Token
	if err := s.Action(ctx, a, testID, r); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Ordner nicht entfernt: %v", err)
	}
}

func TestHardware(t *testing.T) {
	_, _, c := setup(t)
	c.ISO = "/DATA/Linux.iso\nCORES=45"
	v := VM{ID: testID, Config: c}
	for _, kvm := range []bool{false, true} {
		env := v.hardware(kvm, "")
		if strings.Contains(env, "Linux") || strings.Contains(env, c.Name) || strings.Count(env, "CORES=") != 1 || !strings.Contains(env, "readonly=on") || strings.Contains(env, "ACCEL=kvm") != kvm {
			t.Fatalf("Unerwartete Umgebung: %q", env)
		}
	}
}

func TestCleanupInterrupted(t *testing.T) {
	dir := t.TempDir()
	keep := []string{testID, ".create-backup", ".delete-kopie"}
	discard := []string{".create-1234567", ".delete-" + testID}
	for _, name := range append(keep, discard...) {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	other := t.TempDir()
	if err := os.Symlink(other, filepath.Join(dir, ".create-999")); err != nil {
		t.Fatal(err)
	}
	cleanupInterrupted(dir)
	for _, name := range append(keep, ".create-999") {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s verändert: %v", name, err)
		}
	}
	for _, name := range discard {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s noch da: %v", name, err)
		}
	}
}

func TestHostPower(t *testing.T) {
	s, runner, c := setup(t)
	fixture(t, s, c)
	cmd, _ := sysexec.VMStatus(testID)
	runner.On(cmd, status("active", "1")).On(cmd, status("activating", "1")).On(cmd, status("unknown", "")).On(cmd, status("inactive", ""))
	ctx := t.Context()
	s.create.Lock()
	wantCode(t, s.PreparePower(ctx), "vm_busy")
	s.create.Unlock()
	wantCode(t, s.PreparePower(ctx), "vm_running")
	wantCode(t, s.PreparePower(ctx), "vm_running")
	wantCode(t, s.PreparePower(ctx), "vm_unknown")
	if err := s.PreparePower(ctx); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.Action(ctx, plans.Actor{}, testID, Request{Action: "start"}), "vm_power")
	_, err := s.Create(ctx, plans.Actor{}, c)
	wantCode(t, err, "vm_power")
}

func TestGuestMemory(t *testing.T) {
	guest := VM{State: "running", Config: Config{Memory: 4096}}
	for _, tt := range []struct {
		free, used int
		ok         bool
	}{
		{6144, 0, false},   // 10 GiB für Apps belegt, der erste Gast hat seinen RAM nur zugesagt
		{6144, 4096, true}, // belegten Gast-RAM nicht doppelt zählen
		{6144, 512, false},
		{10240, 0, true},
		{4096, 4096, false}, // Platz für den Host lassen
	} {
		err := checkRAM([]VM{guest}, 4096, 15360, func(string) int { return tt.used }, func() (int, int) { return 16384, tt.free })
		if (err == nil) != tt.ok {
			t.Errorf("%+v: %v", tt, err)
		}
	}
}

func TestBrokenGuest(t *testing.T) {
	s, runner, c := setup(t)
	fixture(t, s, c)
	const bad = "1111222233334444"
	if err := os.Mkdir(filepath.Join(s.dir, bad), 0700); err != nil {
		t.Fatal(err)
	}
	cmd, _ := sysexec.VMStatus(bad, testID)
	r := status("inactive", "")
	r.Stdout = append(r.Stdout, []byte("\n"+strings.Replace(string(r.Stdout), testID, bad, 1))...)
	runner.On(cmd, r)
	l, err := s.List(t.Context())
	if err != nil || len(l.Items) != 2 || l.Items[0].State != "broken" || l.Items[1].State != "stopped" {
		t.Fatalf("Liste %+v: %v", l, err)
	}
	if err := s.PreparePower(t.Context()); err != nil {
		t.Fatal(err)
	}
}
