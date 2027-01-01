package system

import (
	"context"
	"slices"
	"testing"
	"time"

	"oraos/internal/plans"
)

type saverNotes []string

func (n *saverNotes) Notify(_ context.Context, _, title, _, _ string) { *n = append(*n, title) }

func TestSaver(t *testing.T) {
	ctx := t.Context()
	s, _, admin, root := newService(t)
	s.ProcRoot, s.SysRoot = root+"/proc", root+"/sys"
	t.Cleanup(func() { saverOn.Store(false); backgroundBusy.Store(false) })
	write(t, root, "proc/stat", "cpu  1 0 1 8\ncpu0 1 0 1 8\ncpu1 1 0 1 8\nintr 5\n")
	now := time.Unix(1800000000, 0)
	var notes saverNotes
	sample := func(n int) {
		for range n {
			now = now.Add(saverInterval)
			s.sampleSaver(ctx, &notes, now)
		}
	}
	calm := func() { write(t, root, "proc/loadavg", "0.50 0.25 0.10 1/100 42\n") }
	hot := func() { write(t, root, "proc/loadavg", "3.00 0.25 0.10 1/100 42\n") }

	// Ausgeschaltet drosselt oraOS nie.
	hot()
	if sample(5); BackgroundBusy() || SaverEnabled() {
		t.Fatal("ohne Sparmodus gedrosselt")
	}
	on := SaverOptions{Enabled: true, LoadPercent: 85, Temperature: 75}
	if _, err := s.SetSaver(ctx, plans.Actor{}, on); err == nil {
		t.Fatal("ohne Rechte geändert")
	}
	for _, bad := range []SaverOptions{{LoadPercent: 85, Temperature: 75, MemoryMiB: 513}, {LoadPercent: 10, Temperature: 75}, {LoadPercent: 85, Temperature: 20}, {LoadPercent: 85, Temperature: 75, MemoryMiB: -1}} {
		if _, err := s.SetSaver(ctx, admin, bad); err == nil {
			t.Fatal("ungültig", bad)
		}
	}
	st, err := s.SetSaver(ctx, admin, on)
	if err != nil || !st.Enabled || st.Active || !SaverEnabled() || st.Load != 150 {
		t.Fatal(st, err)
	}
	// Eine einzelne Spitze reicht nicht.
	if sample(1); BackgroundBusy() {
		t.Fatal("Spitze")
	}
	sample(1)
	st, _ = s.Saver(ctx)
	if !BackgroundBusy() || !st.Active || st.Since == nil || !slices.Equal(st.Reasons, []string{"load"}) {
		t.Fatal(st)
	}
	// Knapp unter der Grenze bleibt die Drosselung bestehen.
	write(t, root, "proc/loadavg", "1.60 0.25 0.10 1/100 42\n")
	if sample(6); !BackgroundBusy() {
		t.Fatal("ohne Abstand freigegeben")
	}
	hot()
	if sample(int(saverPatience/saverInterval) + 5); len(notes) != 1 {
		t.Fatal("Hinweis", notes)
	}
	calm()
	if sample(3); !BackgroundBusy() {
		t.Fatal("zu früh")
	}
	if sample(1); BackgroundBusy() {
		t.Fatal("nicht freigegeben")
	}
	// Temperatur und Speicher.
	write(t, root, "sys/class/hwmon/hwmon0/temp1_input", "80000\n")
	write(t, root, "proc/meminfo", "MemTotal: 4000000 kB\nMemAvailable: 100000 kB\n")
	sample(2)
	if st, _ = s.Saver(ctx); !slices.Equal(st.Reasons, []string{"heat", "memory"}) {
		t.Fatal(st)
	}
	on.Enabled = false
	if _, err = s.SetSaver(ctx, admin, on); err != nil || BackgroundBusy() || SaverEnabled() {
		t.Fatal("Ausschalten", err)
	}
	// Ein Neustart liest die gespeicherten Grenzen.
	on.Enabled, on.LoadPercent = true, 120
	if _, err = s.SetSaver(ctx, admin, on); err != nil {
		t.Fatal(err)
	}
	s.saver = saverMonitor{}
	if st, err = s.Saver(ctx); err != nil || !st.Enabled || st.LoadPercent != 120 {
		t.Fatal(st, err)
	}
}

func TestCapacity(t *testing.T) {
	root := t.TempDir()
	s := &Service{ProcRoot: root + "/proc", SysRoot: root + "/sys"}
	if c := s.Capacity(); c.Level != "unknown" {
		t.Fatal(c)
	}
	write(t, root, "proc/stat", "cpu 1\ncpu0 1\ncpu1 1\ncpu2 1\ncpu3 1\n")
	write(t, root, "proc/loadavg", "0.5 0.5 0.4 1/1 1\n")
	write(t, root, "proc/meminfo", "MemTotal: 4194304 kB\nMemAvailable: 2097152 kB\n")
	c := s.Capacity()
	if c.Cores != 4 || c.LoadPercent != 10 || c.Small != 6 || c.Medium != 2 || c.Large != 0 || c.Level != "good" {
		t.Fatalf("%+v", c)
	}
	// Die Hälfte des freigebbaren ZFS-Speichers zählt mit.
	write(t, root, "proc/spl/kstat/zfs/arcstats", "13 1 0x01\nname type data\nsize 4 1610612736\nc_min 4 536870912\n")
	if v := s.Capacity(); v.FreeBytes != 2560<<20 {
		t.Fatalf("%+v", v)
	}
	write(t, root, "proc/spl/kstat/zfs/arcstats", "")
	write(t, root, "proc/meminfo", "MemTotal: 4194304 kB\nMemAvailable: 1048576 kB\n")
	if c = s.Capacity(); c.Level != "tight" || !slices.Contains(c.Limits, "memory") {
		t.Fatalf("%+v", c)
	}
	write(t, root, "proc/meminfo", "MemTotal: 4194304 kB\nMemAvailable: 400000 kB\n")
	if c = s.Capacity(); c.Level != "full" || c.UsableBytes != 0 || c.Small != 0 {
		t.Fatalf("%+v", c)
	}
}

func TestCPUTemp(t *testing.T) {
	v := cpuTemp([]Temp{{"nvme Composite", 82}, {"cpu_thermal", 55}, {"coretemp Core 1", 58}})
	if v == nil || *v != 58 {
		t.Fatal(v)
	}
	if v = cpuTemp([]Temp{{"acpitz", 40}}); v == nil || *v != 40 {
		t.Fatal(v)
	}
	if v = cpuTemp([]Temp{{"SSD (NVMe)", 70}, {"Prozessor", 46}}); v == nil || *v != 46 {
		t.Fatal(v)
	}
	if cpuTemp(nil) != nil {
		t.Fatal("ohne Fühler")
	}
}
