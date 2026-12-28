package files

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Sample system counters at most once per two seconds per active job.
// Missing counters are unknown and never imply a busy or idle system.
type loadSample struct {
	heat               uint64
	at                 time.Time
	ticks, idle        uint64
	ramLow, ioPressure bool
	disk               map[string]uint64
}

func number(s string) uint64 { n, _ := strconv.ParseUint(s, 10, 64); return n }
func processorTemp(base string) uint64 {
	var peak uint64
	dirs, _ := filepath.Glob(filepath.Join(base, "thermal_zone*"))
	for _, p := range dirs {
		switch strings.ToLower(usbAttr(p, "type")) {
		case "cpu-thermal", "cpu_thermal", "x86_pkg_temp", "soc-thermal", "cpu", "cpu-therm":
			if n := number(usbAttr(p, "temp")); n < 150000 {
				peak = max(peak, n)
			}
		}
	}
	return peak
}
func sampleLoad(disks map[string]bool) loadSample {
	s := loadSample{heat: processorTemp("/sys/class/thermal"), at: time.Now(), disk: map[string]uint64{}}
	data, _ := os.ReadFile("/proc/stat")
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) >= 9 && fields[0] == "cpu" {
		for _, v := range fields[1:9] {
			s.ticks += number(v)
		}
		s.idle = number(fields[4]) + number(fields[5])
	}
	var total, avail uint64
	availableKnown := false
	data, _ = os.ReadFile("/proc/meminfo")
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = number(f[1])
		case "MemAvailable:":
			v, err := strconv.ParseUint(f[1], 10, 64)
			avail, availableKnown = v, err == nil
		}
	}
	s.ramLow = availableKnown && total > 0 && avail*100 < total*10
	data, _ = os.ReadFile("/proc/pressure/io")
	if v, ok := strings.CutPrefix(string(data), "some avg10="); ok {
		v, _, _ = strings.Cut(v, " ")
		avg, _ := strconv.ParseFloat(v, 64)
		s.ioPressure = avg >= 20
	}
	if len(disks) > 0 {
		data, _ = os.ReadFile("/proc/diskstats")
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) >= 13 && disks[f[2]] {
				s.disk[f[2]] = number(f[12])
			}
		}
	}
	return s
}
func (s loadSample) cap(prev loadSample) (int, string) {
	if s.heat >= 80000 {
		return 2, "heat"
	}
	if s.ramLow {
		return 4, "ram"
	}
	if s.heat >= 75000 {
		return 8, "heat"
	}
	if s.ioPressure {
		return 8, "io"
	}
	if prev.at.IsZero() {
		return 0, ""
	}
	ms := s.at.Sub(prev.at).Milliseconds()
	if ms < 500 || ms > 15000 {
		return 0, ""
	}
	for name, n := range s.disk {
		if last, ok := prev.disk[name]; ok && n >= last && (n-last)*100 >= uint64(ms)*90 {
			return 8, "io"
		}
	}
	if prev.ticks > 0 && s.ticks > prev.ticks && s.idle >= prev.idle && (s.idle-prev.idle)*100 < 15*(s.ticks-prev.ticks) {
		return 12, "cpu"
	}
	return 0, ""
}

func (x *syncRun) adaptive(limit int) int {
	if time.Since(x.sample.at) >= 2*time.Second {
		if x.devices == nil {
			x.devices = map[string]bool{}
			for _, roots := range x.blockDevices() {
				for _, dev := range roots {
					for p := range backingDisks(dev) {
						if filepath.IsAbs(p) {
							x.devices[filepath.Base(p)] = true
						}
					}
				}
			}
		}
		now := sampleLoad(x.devices)
		cap, reason := now.cap(x.sample)
		x.sample = now
		if cap > 0 && limit > 0 && limit <= cap {
			cap, reason = 0, ""
		}
		x.autoLimit = cap
		x.jobs.mu.Lock()
		x.jobs.status.LoadReason = reason
		x.jobs.status.AutoMiB = cap
		x.jobs.mu.Unlock()
	}
	if x.autoLimit > 0 && (limit == 0 || limit > x.autoLimit) {
		return x.autoLimit
	}
	return limit
}
