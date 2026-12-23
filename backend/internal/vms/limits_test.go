package vms

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

func setProperty(calls []string) []string {
	return slices.DeleteFunc(slices.Clone(calls), func(c string) bool { return !strings.Contains(c, "set-property") })
}

func TestSetLimits(t *testing.T) {
	s, runner, c := setup(t)
	fixture(t, s, c)
	show, err := sysexec.VMStatus(testID)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	// Ausgeschaltet: nur speichern, nichts am Dienst ändern.
	runner.On(show, status("inactive", ""))
	v, err := s.SetLimits(ctx, boss, testID, Limits{CPULimit: 150, CPUPriority: "high"})
	if err != nil || v.CPULimit != 150 || v.CPUPriority != "high" {
		t.Fatalf("%+v %v", v, err)
	}
	if got := setProperty(runner.Calls()); len(got) != 0 {
		t.Fatalf("Befehle bei ausgeschalteter VM: %v", got)
	}
	if v, err := s.load(testID); err != nil || v.CPULimit != 150 || v.CPUPriority != "high" || v.Memory != c.Memory {
		t.Fatalf("gespeichert: %+v %v", v, err)
	}

	// Laufend: sofort setzen. Ein ausstehender Autostart bleibt gültig, offene
	// Bestätigungen verfallen.
	s, runner, c = setup(t)
	fixture(t, s, c)
	runner.On(show, status("active", strings.Repeat("a", 32)))
	set, err := sysexec.VMLimits(testID, 50, sysexec.CPUWeightLow)
	if err != nil {
		t.Fatal(err)
	}
	runner.On(set, sysexectest.Response{})
	s.pending = map[string]Config{testID: c}
	s.previews["x"] = preview{VM: VM{ID: testID}}
	v, err = s.SetLimits(ctx, boss, testID, Limits{CPULimit: 50, CPUPriority: "low"})
	if err != nil || len(setProperty(runner.Calls())) != 1 {
		t.Fatalf("%v %v", err, runner.Calls())
	}
	if s.pending[testID] != v.Config || len(s.previews) != 0 {
		t.Fatalf("Autostart %+v, Vorschauen %v", s.pending, s.previews)
	}

	// Schlägt das Setzen fehl, gilt weiter der alte Stand.
	if _, err := s.SetLimits(ctx, boss, testID, Limits{CPULimit: 80}); err == nil {
		t.Fatal("Fehler von systemctl verschluckt")
	}
	if v, _ := s.load(testID); v.CPULimit != 50 || v.CPUPriority != "low" {
		t.Fatalf("nach Fehler: %+v", v.Config)
	}

	s.saving = testID
	_, err = s.SetLimits(ctx, boss, testID, Limits{})
	wantCode(t, err, "vm_saving")
	s.saving = ""
	for _, bad := range []Limits{{CPULimit: -1}, {CPULimit: 9}, {CPULimit: 401}, {CPUPriority: "realtime"}} {
		_, err := s.SetLimits(ctx, boss, testID, bad)
		wantCode(t, err, "vm_limits")
	}
}

func TestStartLimits(t *testing.T) {
	s, runner, c := setup(t)
	s.host.control = t.TempDir()
	ctx := t.Context()
	v := VM{Config: c, ID: testID}
	if err := s.startLimits(ctx, v); err != nil || len(runner.Calls()) != 0 {
		t.Fatalf("ohne Grenzen: %v %v", err, runner.Calls())
	}
	// Reste einer früheren Grenze müssen vor dem Start verschwinden.
	if err := os.Mkdir(filepath.Join(s.host.control, "oraos-vm@"+testID+".service.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	reset, _ := sysexec.VMLimits(testID, 0, sysexec.CPUWeightNormal)
	runner.On(reset, sysexectest.Response{})
	if err := s.startLimits(ctx, v); err != nil || len(setProperty(runner.Calls())) != 1 {
		t.Fatalf("zurücksetzen: %v %v", err, runner.Calls())
	}
	v.CPULimit = 200
	if err := s.startLimits(ctx, v); err == nil {
		t.Fatal("Start trotz nicht gesetzter Grenze")
	}
}
