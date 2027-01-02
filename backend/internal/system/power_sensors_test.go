package system

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestExtraPowerChannels(t *testing.T) {
	root := t.TempDir()
	write := func(key, value string) {
		t.Helper()
		path := filepath.Join(root, "class", "hwmon", key)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("hwmon0/name", "amdgpu")
	write("hwmon0/power1_input", "12300000")
	write("hwmon0/power1_average", "8000000")
	write("hwmon0/power2_label", "System Power")
	write("hwmon0/power2_cap", "42000000")
	write("hwmon1/name", "corsairpsu")
	write("hwmon1/power1_average", "67800000")
	write("hwmon1/power2_input", "9000000")
	write("hwmon2/power1_label", "Motherboard Power")
	write("hwmon2/power1_input", "NaN")
	write("hwmon2/power2_label", "DIMM Power")
	write("hwmon2/power2_input", "9000000")
	write("hwmon2/power3_label", "firmware-private")
	write("hwmon2/power3_input", "10000000")
	got := powerChannels(root)
	if len(got) != 4 || got[0].Kind != "gpu" || *got[0].Watts != 12.3 ||
		got[1].Kind != "psu" || *got[1].Watts != 67.8 ||
		got[2].Kind != "board" || got[2].Watts != nil ||
		got[3].Kind != "ram" || *got[3].Watts != 9 {
		t.Fatalf("sensors %+v", got)
	}
	if selectPower(got, nil) != nil {
		t.Fatal("components mistaken for whole system")
	}
}

func TestExtraPowerZones(t *testing.T) {
	root := t.TempDir()
	write := func(id, name, energy string) {
		t.Helper()
		dir := filepath.Join(root, "class", "powercap", id)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "name"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "energy_uj"), []byte(energy), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := &Sampler{}
	for _, prefix := range []string{"intel-rapl", "intel-rapl-mmio"} {
		write(prefix+":0", "package-0", "10000")
		write(prefix+":0:0", "dram", "10000")
		write(prefix+":0:1", "core", "10000")
	}
	if _, cpu := m.powerZones(root, 0); cpu != nil {
		t.Fatal("no baseline")
	}
	for _, prefix := range []string{"intel-rapl", "intel-rapl-mmio"} {
		write(prefix+":0", "package-0", "20010000")
		write(prefix+":0:0", "dram", "4010000")
		write(prefix+":0:1", "core", "6010000")
	}
	got, cpu := m.powerZones(root, 2)
	if len(got) != 2 || cpu == nil || cpu.Watts != 10 || got[1].Kind != "ram" || *got[1].Watts != 2 {
		t.Fatalf("RAPL %+v %+v", got, cpu)
	}
	got = append(got, powerSensor("system", "hwmon", 60))
	if v := selectPower(got, cpu); v == nil || v.Scope != "system" || v.Watts != 60 {
		t.Fatal(v)
	}
}

func TestStopDCMI(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sm := &Sampler{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		sm.pollDCMI(ctx, func(c context.Context) (string, error) {
			cancel()
			<-c.Done()
			return "", c.Err()
		})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("IPMI-Abfrage lief weiter")
	}
}

func TestLocalDCMI(t *testing.T) {
	line := " Instantaneous power reading: 118 Watts\n"
	active := " Power reading state is: activated\n"
	if parseDCMI(line+active) != 118 {
		t.Fatal("valid reading rejected")
	}
	for _, bad := range []string{
		"Maximum during sampling period: 986 Watts\n" + active,
		line + "Power reading state is: deactivated\n",
		line, "Instantaneous power reading: NaN Watts\n" + active,
	} {
		if parseDCMI(bad) != 0 {
			t.Fatal(bad)
		}
	}
	now := time.Now()
	c := dcmiCache{present: true, at: now, watts: 118}
	if selectPower(c.add(nil, now.Add(time.Minute)), nil) != nil {
		t.Fatal("stale IPMI reading")
	}
	if v := selectPower(c.add(nil, now), nil); v == nil || v.Scope != "system" || v.Watts != 118 {
		t.Fatal(v)
	}
}
