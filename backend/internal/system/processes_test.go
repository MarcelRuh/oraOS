package system

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/svc"
)

// fakeProc ist ein nachgebautes /proc mit steuerbarer Uhr.
type fakeProc struct {
	t   *testing.T
	s   *Service
	now time.Time
}

func newFakeProc(t *testing.T) *fakeProc {
	t.Helper()
	p := &fakeProc{t: t, now: time.Unix(1000, 0)}
	p.s = &Service{ProcRoot: t.TempDir(), nowFn: func() time.Time { return p.now }}
	return p
}

// add schreibt einen Prozess; ticks teilt sich auf utime und stime auf.
func (p *fakeProc) add(pid int, name, state string, ticks, start, vsize, pages uint64) {
	p.t.Helper()
	dir := fmt.Sprintf("%d/", pid)
	write(p.t, p.s.ProcRoot, dir+"stat", fmt.Sprintf(
		"%d (%s) %s 1 1 1 0 -1 4194560 9 8 7 6 %d %d 5000 6000 20 0 1 0 %d %d %d 18446744073709551615 1 1 0\n",
		pid, name, state, ticks-ticks/3, ticks/3, start, vsize, pages))
	// Beides darf nie in der Antwort landen.
	write(p.t, p.s.ProcRoot, dir+"cmdline", "/usr/bin/tool\x00--password=GEHEIM\x00")
	write(p.t, p.s.ProcRoot, dir+"environ", "TOKEN=GEHEIM\x00")
}

func (p *fakeProc) json() string {
	p.t.Helper()
	list, err := p.s.Processes()
	if err != nil {
		p.t.Fatal(err)
	}
	b, err := json.Marshal(list)
	if err != nil {
		p.t.Fatal(err)
	}
	return string(b)
}

func TestProcesses(t *testing.T) {
	p := newFakeProc(t)
	if got := p.json(); got != "[]" {
		t.Fatalf("ohne Prozesse = %s", got)
	}
	p.now = p.now.Add(time.Minute)
	page := uint64(os.Getpagesize())
	p.add(20, "a) S (b c", "R", 300, 77, 4096, 3)
	p.add(3, "kworker/0:1-events", "I", 0, 5, 0, 0)
	p.add(100, "tot", "Z", 9, 5, 0, 0)
	p.add(101, "böse\u202e\x1b\xff", "D", 9, 5, 4096, 0)
	write(t, p.s.ProcRoot, "20/io", "rchar: 1\nwchar: 2\nsyscr: 3\nsyscw: 4\nread_bytes: 4096\nwrite_bytes: 0\ncancelled_write_bytes: 7\n")
	write(t, p.s.ProcRoot, "101/io", "read_bytes: -1\nwrite_bytes: 5\n")
	write(t, p.s.ProcRoot, "50/stat", "50 (kaputt) S 1\n") // unvollständig
	write(t, p.s.ProcRoot, "51/status", "Name: weg\n")     // stat fehlt: beendet
	write(t, p.s.ProcRoot, "sys/stat", "keine Nummer\n")
	want := fmt.Sprintf(`[{"pid":3,"name":"kworker/0:1-events","state":"idle"},`+
		`{"pid":20,"name":"a) S (b c","state":"running","memoryBytes":%d,"readBytes":4096,"writeBytes":0},`+
		`{"pid":100,"name":"tot","state":"zombie"},`+
		`{"pid":101,"name":"böse���","state":"waiting","memoryBytes":0,"writeBytes":5}]`, 3*page)
	if got := p.json(); got != want {
		t.Fatalf("Prozesse = %s\nerwartet  %s", got, want)
	}
}

func TestProcessesCPU(t *testing.T) {
	for _, tt := range []struct {
		name         string
		ticks, start uint64
		wait         time.Duration
		want         string // "" = fehlt
	}{
		{"Anderthalb Kerne", 1300, 77, 2 * time.Second, "150"},
		{"Keine Last", 1000, 77, 2 * time.Second, "0"},
		{"Gerundet", 1001, 77, 3 * time.Second, "0.33"},
		{"Zu früh: letzte Messung gilt", 5000, 77, 999 * time.Millisecond, "100"},
		{"Prozessnummer neu vergeben", 5000, 78, 2 * time.Second, ""},
		{"Zähler kleiner als vorher", 10, 77, 2 * time.Second, ""},
		{"Lange Pause", 5000, 77, time.Minute, ""},
		{"Uhr zurückgestellt", 5000, 77, -time.Minute, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := newFakeProc(t)
			cpu := func() string {
				t.Helper()
				list, err := p.s.Processes()
				if err != nil || len(list) != 1 {
					t.Fatalf("Prozesse = %+v, %v", list, err)
				}
				if list[0].CPUPercent == nil {
					return ""
				}
				return fmt.Sprint(*list[0].CPUPercent)
			}
			p.add(20, "app", "S", 800, 77, 4096, 1)
			if got := cpu(); got != "" {
				t.Fatalf("erste Messung = %q", got)
			}
			p.now = p.now.Add(2 * time.Second)
			p.add(20, "app", "S", 1000, 77, 4096, 1)
			if got := cpu(); got != "100" {
				t.Fatalf("zweite Messung = %q", got)
			}
			p.now = p.now.Add(tt.wait)
			p.add(20, "app", "S", tt.ticks, tt.start, 4096, 1)
			if got := cpu(); got != tt.want {
				t.Fatalf("CPU = %q, erwartet %q", got, tt.want)
			}
		})
	}
}

// Beendete Prozesse verschwinden, auch aus dem gemerkten CPU-Stand.
func TestProcessesGone(t *testing.T) {
	p := newFakeProc(t)
	p.add(20, "app", "S", 800, 77, 4096, 1)
	p.json()
	if err := os.RemoveAll(filepath.Join(p.s.ProcRoot, "20")); err != nil {
		t.Fatal(err)
	}
	p.now = p.now.Add(2 * time.Second)
	if got := p.json(); got != "[]" || len(p.s.processes.cpu) != 0 {
		t.Fatalf("nach dem Ende = %s, gemerkt %v", got, p.s.processes.cpu)
	}
}

func TestProcessesUnavailable(t *testing.T) {
	s := &Service{ProcRoot: filepath.Join(t.TempDir(), "fehlt")}
	var e *svc.Error
	if list, err := s.Processes(); list != nil || !errors.As(err, &e) || e.Code != "processes_unavailable" || e.Status != 503 {
		t.Fatalf("ohne /proc = %v, %v", list, err)
	}
}

// Gleichzeitige Anfragen teilen sich eine Messung.
func TestProcessesParallel(t *testing.T) {
	p := newFakeProc(t)
	p.add(20, "app", "S", 800, 77, 4096, 1)
	first := make([]*Process, 32)
	var wg sync.WaitGroup
	for i := range first {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if list, err := p.s.Processes(); err == nil && len(list) == 1 {
				first[i] = &list[0]
			}
		}()
	}
	wg.Wait()
	for _, f := range first {
		if f == nil || f != first[0] {
			t.Fatal("mehr als eine Messung")
		}
	}
}

// Gegen das echte /proc: Der Test selbst muss mit allen Werten auftauchen.
func TestProcessesReal(t *testing.T) {
	list, err := (&Service{}).Processes()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		if p.PID == os.Getpid() {
			if !strings.HasPrefix(p.Name, "system") || p.MemoryBytes == nil || *p.MemoryBytes == 0 {
				t.Fatalf("eigener Prozess = %+v", p)
			}
			return
		}
	}
	t.Fatal("eigener Prozess fehlt")
}
