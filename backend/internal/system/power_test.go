package system

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPowerSensors(t *testing.T) {
	root := t.TempDir()
	s := &Service{SysRoot: root, ProcRoot: root}
	const chip = "class/hwmon/hwmon0/"
	write(t, root, chip+"name", "amdgpu")
	write(t, root, chip+"power1_label", "PPT")
	write(t, root, chip+"power1_average", "18000000")
	write(t, root, chip+"power2_label", "System Power")
	write(t, root, chip+"power2_cap", "250000000")
	sm := NewSampler(s)
	data, err := json.Marshal(sm.Latest())
	if err != nil || strings.Contains(string(data), `"power"`) {
		t.Fatalf("no system sensor: %s (%v)", data, err)
	}

	write(t, root, chip+"power2_average", "43300000")
	write(t, root, chip+"power2_input", "45500000\n")
	checkPower(t, sm.Sample(), "system", 45.5)
	write(t, root, chip+"power2_input", "-1")
	checkPower(t, sm.Sample(), "system", 43.3)
	write(t, root, chip+"power2_average", "bad")
	checkPower(t, sm.Sample(), "", 0)

	// Ein ACPI-Zähler für ein einzelnes Gerät ist kein Systemzähler.
	const meter = "class/hwmon/hwmon1/device/"
	write(t, root, meter+"name", "power_meter")
	write(t, root, meter+"power1_average", "57100000")
	write(t, root, meter+"measures/LNXSYBUS:00/path", `\_SB.PCI0`)
	checkPower(t, sm.Sample(), "", 0)
	write(t, root, meter+"measures/LNXSYBUS:00/path", `\_SB`)
	st := sm.Sample()
	checkPower(t, st, "system", 57.1)
	data, err = json.Marshal(st)
	if err != nil || !strings.Contains(string(data), `"power":{"watts":57.1,"scope":"system"}`) {
		t.Fatalf("power JSON: %s (%v)", data, err)
	}
}

func checkPower(t *testing.T, st Stats, scope string, watts float64) {
	t.Helper()
	if scope == "" && st.Power == nil {
		return
	}
	if st.Power == nil || st.Power.Scope != scope || st.Power.Watts != watts {
		t.Fatalf("power = %+v, want %q %.1f W", st.Power, scope, watts)
	}
}

func TestPowerRAPL(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1000, 0)
	s := &Service{SysRoot: root, ProcRoot: root, nowFn: func() time.Time { return now }}
	zone := func(id, name, energy string) {
		t.Helper()
		base := "class/powercap/intel-rapl" + id
		write(t, root, base+"/name", name)
		write(t, root, base+"/energy_uj", energy)
	}
	zone(":0", "package-0", "10000000")
	zone(":0:0", "core", "1000000")
	zone(":1", "package-1", "8000000")
	zone("-mmio:0", "package-0", "10000000")
	sm := NewSampler(s)
	checkPower(t, sm.Latest(), "", 0)
	now = now.Add(2500 * time.Millisecond)
	zone(":0", "package-0", "60000000")
	zone(":0:0", "core", "40000000")
	zone(":1", "package-1", "23000000")
	zone("-mmio:0", "package-0", "60000000")
	checkPower(t, sm.Latest(), "cpu", 26)
	now = now.Add(2 * time.Second)
	zone(":0", "package-0", "80000000")
	zone(":1", "package-1", "bad")
	zone(":2", "psys", "3000000")
	checkPower(t, sm.Sample(), "", 0)
	now = now.Add(2 * time.Second)
	zone(":0", "package-0", "110000000")
	zone(":1", "package-1", "33000000")
	zone(":2", "psys", "154000000")
	checkPower(t, sm.Sample(), "platform", 75.5)
	now = now.Add(2 * time.Second)
	zone(":0", "package-0", "120000000")
	zone(":1", "package-1", "43000000")
	// Ein stehen gebliebener Plattformzähler darf die CPU-Messung nicht verdecken.
	checkPower(t, sm.Sample(), "cpu", 10)

	// Ein zweiter Zugriff auf dasselbe Paket kann weiterhin lesbar sein.
	now = now.Add(2 * time.Second)
	zone(":0", "package-0", "bad")
	zone("-mmio:0", "package-0", "84000000")
	zone(":1", "package-1", "55000000")
	checkPower(t, sm.Sample(), "cpu", 18)
}

func TestPowerIntervals(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1000, 0)
	s := &Service{SysRoot: root, ProcRoot: root, nowFn: func() time.Time { return now }}
	const dir = "class/powercap/intel-rapl:0/"
	write(t, root, dir+"name", "package-0")
	write(t, root, dir+"max_energy_range_uj", "1000000000")
	write(t, root, dir+"energy_uj", "980000000")
	sm := NewSampler(s)
	for _, tc := range []struct {
		seconds       int
		energy, scope string
		watts         float64
	}{
		{2, "20000000", "cpu", 20}, // Überlauf
		{2, "2000000", "", 0},      // Reset
		{2, "30000000", "cpu", 14},
		{0, "40000000", "", 0},
		{120, "330000000", "", 0}, // lange Pause ohne Abonnenten
		{2, "malformed", "", 0},
		{2, "400000000", "", 0},
		{2, "500000000", "cpu", 50},
	} {
		now = now.Add(time.Duration(tc.seconds) * time.Second)
		write(t, root, dir+"energy_uj", tc.energy)
		checkPower(t, sm.Sample(), tc.scope, tc.watts)
	}
}
