package system

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestPiStatus(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1800000000, 0)
	s := Service{ProcRoot: filepath.Join(root, "proc"), SysRoot: filepath.Join(root, "sys"), nowFn: func() time.Time { return now }}
	if s.PiStatus().Pi {
		t.Fatal("PC")
	}
	write(t, root, "sys/firmware/devicetree/base/model", "Raspberry Pi 5 Model B\x00")
	now = now.Add(time.Minute)
	if p := s.PiStatus(); !p.Pi || p.Undervoltage != nil || p.Temperature != nil || p.Throttled != nil || p.Total != nil || len(p.Advice) > 0 {
		t.Fatal(p)
	}
	write(t, root, "proc/meminfo", "MemTotal: 1048576 kB\nMemAvailable: 60000 kB\nSwapTotal: 500000 kB\nSwapFree: 4000 kB\n")
	write(t, root, "sys/class/hwmon/hwmon0/name", "rpi_volt")
	write(t, root, "sys/class/hwmon/hwmon0/in0_lcrit_alarm", "1")
	write(t, root, "sys/class/thermal/thermal_zone0/type", "cpu-thermal")
	write(t, root, "sys/class/thermal/thermal_zone0/temp", "81300")
	write(t, root, "sys/block/mmcblk0/device/type", "")
	now = now.Add(time.Minute)
	if p := s.PiStatus(); p.SDCard != nil || p.SDWrite != nil {
		t.Fatal("Unbekannter Kartentyp", p)
	}
	write(t, root, "sys/block/mmcblk0/device/type", "SD")
	stat := "sys/block/mmcblk0/stat"
	write(t, root, stat, "0 0 0 0 0 0 1000 0 0")
	now = now.Add(time.Minute)
	p := s.PiStatus()
	if p.SDWrite != nil || !slices.Equal(p.Advice, []string{"power", "heat", "memory", "swap", "sd"}) || *p.Total != 1024 || *p.Available != 58 {
		t.Fatal(p)
	}
	write(t, root, stat, "0 0 0 0 0 0 123880 0 0")
	if s.PiStatus().SDWrite != nil {
		t.Fatal("uncached")
	}
	now = now.Add(time.Minute)
	p = s.PiStatus()
	if p.SDWrite == nil || *p.SDWrite != 1<<20 || !slices.Contains(p.Advice, "sdBusy") {
		t.Fatal(p)
	}
	write(t, root, stat, "0 0 0 0 0 0 10 0 0")
	now = now.Add(time.Minute)
	if s.PiStatus().SDWrite != nil {
		t.Fatal("counter reset")
	}
	p = PiStatus{}
	p.flags(0xf0000)
	if *p.Undervoltage || *p.Throttled || p.Hot != nil {
		t.Fatal("historical")
	}
	p.flags(13)
	if !*p.Undervoltage || !*p.Throttled || !*p.Hot {
		t.Fatal("current")
	}
}

func TestPiAlert(t *testing.T) {
	now := time.Unix(1800000000, 0)
	var a piAlert
	for _, m := range []int{0, 1, 2, 3, 4, 60, 61, 62, 65} {
		if a.trigger(now.Add(time.Duration(m)*time.Minute), m != 61, 3*time.Minute) != (m == 3 || m == 65) {
			t.Fatal(m)
		}
	}
}

func TestAppSummary(t *testing.T) {
	ctx := t.Context()
	h, err := OpenHistory(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	now := time.Unix(1800000000, 0)
	for i, ago := range []time.Duration{25 * time.Hour, 10 * time.Minute, 5 * time.Minute, 0} {
		v := Measurement{Source: "app:x", Name: "X"}
		if i != 3 {
			v.CPU = new([]float64{999, 90, 10}[i])
		}
		if i > 1 {
			v.RAM = new(float64(i * 100))
		}
		if err = h.Record(ctx, now.Add(-ago), []Measurement{v, {Source: "app:y", CPU: new(1000.)}}); err != nil {
			t.Fatal(err)
		}
	}
	out, err := h.Summary(ctx, now, "app:x")
	if err != nil || out.Samples != 3 || *out.CPUAvg != 50 || *out.CPUPeak != 90 || *out.RAMAvg != 250 || *out.RAMPeak != 300 {
		t.Fatal(err, out)
	}
	out, err = h.Summary(ctx, now, "app:z")
	if err != nil || out.Samples != 0 || out.CPUAvg != nil || out.RAMPeak != nil {
		t.Fatal(err, out)
	}
}
