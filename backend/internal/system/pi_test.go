package system

import (
	"path/filepath"
	"slices"
	"strings"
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
	write(t, root, "sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq", "2400000\n")
	now = now.Add(time.Minute)
	if p := s.PiStatus(); p.Model != "Raspberry Pi 5 Model B" || p.FrequencyMHz != 2400 || p.ThrottleHistory != nil {
		t.Fatal(p)
	}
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

func TestPiUSBHistory(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1800000000, 0)
	s := Service{SysRoot: root}
	var m piMonitor
	p := PiStatus{Temperature: new(78.1)}
	p.flags(1<<16 | 1<<18)
	if p.ThrottleHistory == nil || !*p.ThrottleHistory || *p.Throttled {
		t.Fatal(p)
	}
	write(t, root, "bus/usb/devices/1-2/devnum", "4")
	write(t, root, "bus/usb/devices/1-2:1.0/devnum", "9")
	p.connections(&s, &m, now)
	if p.PowerHistory == nil || !*p.PowerHistory || *p.Undervoltage || *p.USBDisconnects != 0 || p.ObservedSince != now.Unix() {
		t.Fatal(p)
	}
	write(t, root, "bus/usb/devices/1-2/devnum", "5")
	write(t, root, "bus/usb/devices/1-2:1.0/devnum", "10")
	p = PiStatus{Temperature: new(64.3)}
	p.connections(&s, &m, now.Add(time.Minute))
	p.connections(&s, &m, now.Add(2*time.Minute))
	if *p.USBDisconnects != 1 || p.USBLast != now.Unix()+60 || *p.PeakC != 78.1 || p.ObservedSince != now.Unix() {
		t.Fatal(p)
	}
}

// Wiederholte Ausfälle eines Anschlusses zählen, ein einzelner Hub-Ausfall mit
// mehreren Geräten oder Umstecken an verschiedenen Anschlüssen nicht.
func TestPiUSBUnstable(t *testing.T) {
	root := t.TempDir()
	now := time.Unix(1800000000, 0)
	s := Service{SysRoot: root}
	var m piMonitor
	read := func(after time.Duration, ids map[string]string) PiStatus {
		for k, id := range ids {
			write(t, root, "bus/usb/devices/"+k+"/devnum", id)
		}
		var p PiStatus
		p.connections(&s, &m, now.Add(after))
		return p
	}
	read(0, map[string]string{"1-1": "2", "1-1.1": "3", "1-1.2": "4", "1-1.3": "5", "2-1": "2"})
	if p := read(time.Minute, map[string]string{"1-1": "6", "1-1.1": "7", "1-1.2": "8", "1-1.3": "9"}); p.usbUnstable || *p.USBDisconnects != 4 || len(m.drops) != 1 {
		t.Fatal("Hub-Ausfall zählt einmal", m.drops)
	}
	read(2*time.Minute, map[string]string{"2-1": "3"})
	if p := read(3*time.Minute, map[string]string{"1-1.2": "10"}); p.usbUnstable {
		t.Fatal("verschiedene Anschlüsse", m.drops)
	}
	read(10*time.Minute, map[string]string{"2-1": "4"})
	if p := read(20*time.Minute, map[string]string{"2-1": "5"}); !p.usbUnstable {
		t.Fatal("dreimal derselbe Anschluss", m.drops)
	}
	if p := read(63*time.Minute, nil); p.usbUnstable {
		t.Fatal("nach einer Stunde Ruhe", m.drops)
	}
	if read(3*time.Hour, nil); len(m.drops) != 0 {
		t.Fatal("alte Ausfälle bleiben liegen", m.drops)
	}
}

func TestPiNotices(t *testing.T) {
	now := time.Unix(1800000000, 0)
	status := func(bits uint32) PiStatus {
		var p PiStatus
		p.flags(bits)
		if *p.Undervoltage {
			p.Advice = append(p.Advice, "power")
		} else if *p.Throttled {
			p.Advice = append(p.Advice, "heat")
		}
		return p
	}
	check := func(name string, w *piWatch, after time.Duration, p PiStatus, booted bool, want ...string) {
		t.Helper()
		var got []string
		for _, v := range w.due(now.Add(after), p, booted) {
			got = append(got, v.key)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: %v statt %v", name, got, want)
		}
	}
	var w piWatch
	check("ruhig", &w, 0, status(0), false)
	check("kurz zwischen Messungen", &w, time.Minute, status(1<<16), false, "powerHistory")
	check("Merker bleibt", &w, 2*time.Hour, status(1<<16|1<<18), false)
	w = piWatch{}
	check("Dienst neu gestartet", &w, 0, status(1<<16|1<<18), false)
	check("weiter bekannt", &w, 2*time.Hour, status(1<<16|1<<18), false)
	w = piWatch{}
	check("Gerät neu gestartet", &w, 0, status(1<<16), true, "powerHistory")
	w = piWatch{}
	check("akut", &w, 0, status(0x50005), true, "power")
	check("akut vorbei", &w, 2*time.Hour, status(0x50000), true)
	w = piWatch{}
	check("ruhig", &w, 0, status(0), false)
	check("kurz gedrosselt", &w, time.Minute, status(1<<18), false, "heatHistory")
	w = piWatch{}
	check("gedrosselt", &w, 0, status(1<<18|1<<2), true, "heat")
	check("wieder normal", &w, 2*time.Hour, status(1<<18), true)
	w = piWatch{}
	check("keine Werte", &w, 0, PiStatus{Pi: true}, true)
	check("USB", &w, time.Minute, PiStatus{usbUnstable: true}, true, "usb")

	p := status(1 << 2)
	p.Temperature = new(84.6)
	p.usbUnstable, p.PowerHistory = true, new(true)
	all := map[string]string{}
	for _, v := range p.notices() {
		all[v.key] = v.msg
	}
	if !strings.Contains(all["heat"], "gedrosselt (85 °C)") || !strings.Contains(all["usb"], "Unterspannung") {
		t.Fatal(all)
	}
}
