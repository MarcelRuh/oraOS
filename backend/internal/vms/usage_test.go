package vms

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oraos/internal/sysexec"
)

func writeCounter(t *testing.T, dir, file, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestListUsage(t *testing.T) {
	s, runner, c := setup(t)
	fixture(t, s, c)
	cmd, _ := sysexec.VMStatus(testID)
	runner.On(cmd, status("active", "a")).On(cmd, status("active", "a")).On(cmd, status("inactive", ""))
	unit, _ := sysexec.VMUnit(testID)
	s.usage.root = t.TempDir()
	dir := filepath.Join(s.usage.root, unit)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(500, 0)
	s.usage.now = func() time.Time { return now }
	writeCounter(t, dir, "memory.stat", "file 789\nanon_thp 345\nanon 1048576\n")
	writeCounter(t, dir, "cpu.stat", "usage_usec 1250000\nuser_usec 30000\n")
	list := func() VM {
		t.Helper()
		h, err := s.List(t.Context())
		if err != nil || len(h.Items) != 1 {
			t.Fatalf("Liste %+v, Fehler %v", h, err)
		}
		return h.Items[0]
	}
	u := list().Usage
	if u == nil || !u.CPUPending || u.CPUPercent != nil || u.MemoryBytes == nil || *u.MemoryBytes != 1048576 {
		t.Fatalf("Erste Messung %+v", u)
	}
	now = now.Add(2 * time.Second)
	writeCounter(t, dir, "cpu.stat", "usage_usec 4250000\n")
	writeCounter(t, dir, "memory.stat", "anon 0\n")
	data, err := json.Marshal(list())
	if err != nil || !strings.Contains(string(data), `"cpuPercent":150`) || !strings.Contains(string(data), `"memoryBytes":0`) || strings.Contains(string(data), "cpuPending") {
		t.Fatalf("Zweite Messung %s, Fehler %v", data, err)
	}
	if v := list(); v.State != "stopped" || v.Usage != nil {
		t.Fatalf("Gestoppte VM: %+v", v)
	}
}

func TestHistoryCPUWithoutDesktop(t *testing.T) {
	s, runner, c := setup(t)
	fixture(t, s, c)
	cmd, _ := sysexec.VMStatus(testID)
	runner.On(cmd, status("active", "a")).On(cmd, status("active", "a")).On(cmd, status("active", "b"))
	unit, _ := sysexec.VMUnit(testID)
	s.history.root = t.TempDir()
	dir := filepath.Join(s.history.root, unit)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(500, 0)
	s.history.now = func() time.Time { return now }
	sample := func(value string) *Usage {
		t.Helper()
		writeCounter(t, dir, "cpu.stat", "usage_usec "+value+"\n")
		list, err := s.HistorySample(t.Context())
		if err != nil || len(list.Items) != 1 || list.Items[0].Usage == nil {
			t.Fatalf("Verlauf fehlt: %+v %v", list, err)
		}
		now = now.Add(5 * time.Minute)
		return list.Items[0].Usage
	}
	if !sample("1000000").CPUPending {
		t.Fatal("Erste Messung muss den Zähler vormerken")
	}
	if u := sample("151000000"); u.CPUPercent == nil || *u.CPUPercent != 50 {
		t.Fatalf("Erwarte 50 Prozent nach fünf Minuten, erhalten %+v", u)
	}
	if !sample("301000000").CPUPending {
		t.Fatal("Neue Instanz braucht eigenen Anfangswert")
	}
}

func TestUsageIntervals(t *testing.T) {
	for _, tt := range []struct {
		name, invocation, counter string
		wait                      time.Duration
		pending                   bool
		wantCPU                   string
	}{
		{"Schnelle zweite Abfrage", "a", "4100000", time.Millisecond, false, "100"},
		{"Keine Last", "a", "4000000", 2 * time.Second, false, "0"},
		{"Neustart", "b", "5000000", 2 * time.Second, true, ""},
		{"Zurückgesetzter Zähler", "a", "0", 2 * time.Second, true, ""},
		{"Lange Pause", "a", "6000000", time.Minute, true, ""},
		{"Fehlerhafter Zähler", "a", "-1", 2 * time.Second, false, ""},
		{"Unbekannter Start", "", "5000000", 2 * time.Second, false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Unix(500, 0)
			s := usageSampler{root: t.TempDir(), now: func() time.Time { return now }}
			unit, _ := sysexec.VMUnit(testID)
			dir := filepath.Join(s.root, unit)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			list := []VM{{ID: testID, State: "running", invocation: "a"}}
			writeCounter(t, dir, "cpu.stat", "usage_usec 2000000")
			s.measure(list)
			now = now.Add(2 * time.Second)
			writeCounter(t, dir, "cpu.stat", "usage_usec 4000000")
			s.measure(list)
			now = now.Add(tt.wait)
			list[0].invocation = tt.invocation
			writeCounter(t, dir, "cpu.stat", "usage_usec "+tt.counter)
			s.measure(list)
			u := list[0].Usage
			if u == nil || u.MemoryBytes != nil || u.CPUPending != tt.pending {
				t.Fatalf("Messung %+v", u)
			}
			if tt.wantCPU == "" {
				if u.CPUPercent != nil {
					t.Fatalf("Unerwartete CPU-Last %v", *u.CPUPercent)
				}
			} else if b, err := json.Marshal(u.CPUPercent); err != nil || string(b) != tt.wantCPU {
				t.Fatalf("CPU %s, erwartet %s", b, tt.wantCPU)
			}
		})
	}
}

func TestUsageDisk(t *testing.T) {
	for _, tt := range []struct {
		name, procs string
		io          map[string]string
		want        string
	}{
		{"Ein Prozess", "42\n", map[string]string{"42": "rchar: 9\nread_bytes: 4096\nwrite_bytes: 0\ncancelled_write_bytes: 1\n"}, `{"readBytes":4096,"writeBytes":0}`},
		{"Alle Prozesse des Dienstes", "42\n43\n", map[string]string{"42": "read_bytes: 1\nwrite_bytes: 2\n", "43": "read_bytes: 10\nwrite_bytes: 20\n"},
			`{"readBytes":11,"writeBytes":22}`},
		{"Ein Prozess nicht lesbar", "42\n43\n", map[string]string{"42": "read_bytes: 1\nwrite_bytes: 2\n"}, `{}`},
		{"Unvollständig", "42\n", map[string]string{"42": "read_bytes: 1\n"}, `{}`},
		{"Kein Prozess", "", nil, `{}`},
		{"Keine Prozessnummer", "../42\n", map[string]string{"42": "read_bytes: 1\nwrite_bytes: 2\n"}, `{}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := usageSampler{root: t.TempDir(), proc: t.TempDir()}
			unit, _ := sysexec.VMUnit(testID)
			dir := filepath.Join(s.root, unit)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			writeCounter(t, dir, "cgroup.procs", tt.procs)
			for pid, v := range tt.io {
				if err := os.Mkdir(filepath.Join(s.proc, pid), 0700); err != nil {
					t.Fatal(err)
				}
				writeCounter(t, filepath.Join(s.proc, pid), "io", v)
			}
			list := []VM{{ID: testID, State: "running"}}
			s.measure(list)
			if b, err := json.Marshal(list[0].Usage); err != nil || string(b) != tt.want {
				t.Fatalf("Verbrauch %s, Fehler %v, erwartet %s", b, err, tt.want)
			}
		})
	}
}
