package vms

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/sysexec"
)

// Die VM-Unit setzt Slice=system.slice. Die Zähler umfassen den gesamten
// Dienst (auch QEMU und ggf. TPM), ohne Einblick in das Gastbetriebssystem.
const systemSlice = "/sys/fs/cgroup/system.slice"

type Usage struct {
	CPUPercent  *float64 `json:"cpuPercent,omitempty"` // 100 % pro logischem Kern
	CPUPending  bool     `json:"cpuPending,omitempty"`
	MemoryBytes *uint64  `json:"memoryBytes,omitempty"` // anonymer Speicher ohne Dateicache
	// Datenträgerzugriffe seit dem Start der VM (nach einem Neustart wieder ab 0).
	ReadBytes  *uint64 `json:"readBytes,omitempty"`
	WriteBytes *uint64 `json:"writeBytes,omitempty"`
}

type cpuSample struct {
	invocation string
	at         time.Time
	micros     uint64
	percent    *float64
}

type usageSampler struct {
	mu   sync.Mutex
	last map[string]cpuSample
	root string
	proc string // für Tests austauschbar ("" = /proc)
	now  func() time.Time
}

// diskBytes zählt die Datenträgerzugriffe aller Prozesse des Dienstes
// zusammen. io.stat der Gruppe taugt dafür nicht: Es fehlt ohne IOAccounting
// und kennt keine Zugriffe auf ZFS. Ist ein Prozess nicht lesbar, fehlen
// beide Werte: Eine zu kleine Zahl wäre falsch.
func diskBytes(root, proc, unit string) (read, write *uint64) {
	data, err := os.ReadFile(filepath.Join(root, unit, "cgroup.procs"))
	if err != nil {
		return nil, nil
	}
	var r, w uint64
	pids := strings.Fields(string(data))
	for _, pid := range pids {
		if _, err := strconv.ParseUint(pid, 10, 32); err != nil {
			return nil, nil
		}
		n, okR := cgroupValue(proc, pid, "io", "read_bytes:")
		m, okW := cgroupValue(proc, pid, "io", "write_bytes:")
		if !okR || !okW {
			return nil, nil
		}
		r, w = r+n, w+m
	}
	if len(pids) == 0 {
		return nil, nil
	}
	return &r, &w
}

func cgroupValue(root, unit, file, key string) (uint64, bool) {
	data, err := os.ReadFile(filepath.Join(root, unit, file))
	if err != nil {
		return 0, false
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, key+" "); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

// Nur bei Abfrage der VM-Liste messen. Gleichzeitige Tabs teilen sich den
// letzten Messpunkt, ohne die Sperre für Start/Stopp zu belegen.
func (s *usageSampler) measure(list []VM) {
	s.measureInterval(list, 30*time.Second)
}

func (s *usageSampler) measureInterval(list []VM, maxGap time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	root := s.root
	if root == "" {
		root = systemSlice
	}
	proc := s.proc
	if proc == "" {
		proc = "/proc"
	}
	now := time.Now()
	if s.now != nil {
		now = s.now()
	}
	next := make(map[string]cpuSample, len(list))
	for i := range list {
		v := &list[i]
		v.Usage = nil
		if v.State != "running" {
			continue
		}
		unit, err := sysexec.VMUnit(v.ID)
		if err != nil {
			continue
		}
		u := &Usage{}
		if n, ok := cgroupValue(root, unit, "memory.stat", "anon"); ok {
			u.MemoryBytes = &n
		}
		u.ReadBytes, u.WriteBytes = diskBytes(root, proc, unit)
		if n, ok := cgroupValue(root, unit, "cpu.stat", "usage_usec"); ok && v.invocation != "" {
			sample := cpuSample{invocation: v.invocation, at: now, micros: n}
			old := s.last[v.ID]
			elapsed := now.Sub(old.at)
			// Nach Neustart, Zählerrücklauf oder längerer Pause von vorn
			// beginnen. Sehr kurze Intervalle verfälschen die Anzeige.
			if old.invocation == v.invocation && n >= old.micros && elapsed <= maxGap {
				if elapsed < time.Second {
					sample = old
				} else {
					p := 100 * float64(n-old.micros) / float64(elapsed.Microseconds())
					sample.percent = &p
				}
			}
			next[v.ID] = sample
			u.CPUPercent = sample.percent
			u.CPUPending = sample.percent == nil
		}
		v.Usage = u
	}
	s.last = next
}
