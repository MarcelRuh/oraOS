package system

import (
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"oraos/internal/svc"
)

const (
	// processInterval ist der kürzeste Abstand zweier Messungen. Mehrere
	// offene Tabs teilen sich eine; kürzer würde auch die CPU-Anzeige ungenau.
	processInterval = time.Second
	// processMaxGap: Nach einer längeren Pause beginnt die CPU-Messung neu,
	// sonst stünde dort der Durchschnitt seit dem letzten Öffnen.
	processMaxGap = 30 * time.Second
	// clockTicks: Einheit der CPU-Zeiten in /proc/<pid>/stat (USER_HZ, unter
	// Linux auf allen unterstützten Geräten 100 je Sekunde).
	clockTicks = 100
)

// Process ist ein laufender Prozess. Fehlende Werte heißen „nicht gemessen“,
// 0 ist eine echte Null. Befehlszeile und Umgebung werden bewusst nie
// gelesen: Dort stehen oft Passwörter.
type Process struct {
	PID int `json:"pid"`
	// Name ist der Kurzname des Kernels (höchstens 15 Zeichen, bei Kernel-Threads mehr).
	Name string `json:"name"`
	// State: running, sleeping, waiting (auf Datenträger), stopped, idle, zombie oder unknown.
	State string `json:"state"`
	// CPUPercent: 100 = ein logischer Kern voll ausgelastet. Fehlt bei der
	// ersten Messung eines Prozesses.
	CPUPercent *float64 `json:"cpuPercent,omitempty"`
	// MemoryBytes ist der belegte Arbeitsspeicher samt gemeinsam genutzter
	// Teile (RSS). Fehlt bei Kernel-Threads und beendeten Prozessen.
	MemoryBytes *uint64 `json:"memoryBytes,omitempty"`
	// ReadBytes und WriteBytes zählen seit dem Start des Prozesses, was von
	// Datenträgern gelesen bzw. dorthin geschrieben wurde.
	ReadBytes  *uint64 `json:"readBytes,omitempty"`
	WriteBytes *uint64 `json:"writeBytes,omitempty"`
}

// processSampler hält die letzte Messung. Der Nullwert ist einsatzbereit.
type processSampler struct {
	mu   sync.Mutex
	at   time.Time
	list []Process // nach außen gegeben, daher nie mehr ändern
	cpu  map[int]processCPU
}

// processCPU ist der letzte CPU-Stand eines Prozesses. Erst mit der Startzeit
// ist er eindeutig: Linux vergibt Prozessnummern neu.
type processCPU struct {
	start, ticks uint64
	at           time.Time
}

// Processes liefert alle Prozesse nach Nummer sortiert (nur lesend). Das
// Ergebnis teilen sich mehrere Aufrufer und darf nicht verändert werden.
func (s *Service) Processes() ([]Process, error) {
	now := time.Now
	if s.nowFn != nil {
		now = s.nowFn
	}
	p := &s.processes
	p.mu.Lock()
	defer p.mu.Unlock()
	if age := now().Sub(p.at); p.list != nil && age >= 0 && age < processInterval {
		return p.list, nil
	}
	pids, err := s.pids()
	if err != nil {
		return nil, svc.Unavailable("processes_unavailable", "Die Prozesse sind gerade nicht lesbar.", err)
	}
	list := make([]Process, 0, len(pids))
	cpu := make(map[int]processCPU, len(pids))
	for _, pid := range pids {
		dir := strconv.Itoa(pid)
		b, err := os.ReadFile(s.proc(dir + "/stat"))
		if err != nil {
			continue // inzwischen beendet
		}
		st, ok := parseProcessStat(string(b))
		if !ok {
			continue
		}
		cur := processCPU{start: st.start, ticks: st.ticks, at: now()}
		e := Process{PID: pid, Name: st.name, State: st.state, CPUPercent: cur.percentSince(p.cpu[pid]), MemoryBytes: st.memory}
		if b, err := os.ReadFile(s.proc(dir + "/io")); err == nil {
			e.ReadBytes, e.WriteBytes = parseProcessIO(string(b))
		}
		list, cpu[pid] = append(list, e), cur
	}
	p.at, p.list, p.cpu = now(), list, cpu
	return list, nil
}

// pids liefert die Nummern aller Prozesse aufsteigend.
func (s *Service) pids() ([]int, error) {
	dir, err := os.Open(s.proc(""))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, n := range names {
		if pid, err := strconv.Atoi(n); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	slices.Sort(pids)
	return pids, nil
}

// percentSince rechnet die CPU-Last seit old aus (nil = kein passender Stand).
func (c processCPU) percentSince(old processCPU) *float64 {
	elapsed := c.at.Sub(old.at)
	if old.at.IsZero() || old.start != c.start || c.ticks < old.ticks || elapsed <= 0 || elapsed > processMaxGap {
		return nil
	}
	v := 100 * float64(c.ticks-old.ticks) / clockTicks / elapsed.Seconds()
	v = math.Round(v*100) / 100
	return &v
}

type processStat struct {
	name, state  string
	ticks, start uint64
	memory       *uint64
}

// parseProcessStat liest /proc/<pid>/stat: "1 (name) S 0 ...". Der Name darf
// selbst Leerzeichen und Klammern enthalten, daher zählt die letzte Klammer.
func parseProcessStat(line string) (processStat, bool) {
	var st processStat
	_, rest, ok := strings.Cut(line, "(")
	end := strings.LastIndexByte(rest, ')')
	if !ok || end < 0 {
		return st, false
	}
	f := strings.Fields(rest[end+1:]) // f[0] ist Feld 3 in proc(5)
	if len(f) < 22 {
		return st, false
	}
	user, err1 := strconv.ParseUint(f[11], 10, 64)
	kernel, err2 := strconv.ParseUint(f[12], 10, 64)
	start, err3 := strconv.ParseUint(f[19], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return st, false
	}
	st = processStat{name: processName(rest[:end]), state: processState(f[0]), ticks: user + kernel, start: start}
	// Ohne eigenen Adressraum (Kernel-Threads, beendete Prozesse) gibt es
	// keinen messbaren Speicher.
	if pages, err := strconv.ParseUint(f[21], 10, 40); err == nil && f[20] != "0" {
		n := pages * uint64(os.Getpagesize())
		st.memory = &n
	}
	return st, true
}

// processName macht den Namen anzeigbar. Jeder Prozess, auch in einem
// Container, darf ihn frei wählen, also auch Steuerzeichen.
func processName(v string) string {
	return or(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return unicode.ReplacementChar
	}, v), "?")
}

func processState(v string) string {
	switch v {
	case "R":
		return "running"
	case "S":
		return "sleeping"
	case "D":
		return "waiting"
	case "T", "t":
		return "stopped"
	case "I":
		return "idle"
	case "Z", "X", "x":
		return "zombie"
	}
	return "unknown"
}

// parseProcessIO liest read_bytes und write_bytes aus /proc/<pid>/io.
func parseProcessIO(data string) (read, write *uint64) {
	for line := range strings.Lines(data) {
		key, value, _ := strings.Cut(line, ":")
		n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		if err != nil {
			continue
		}
		switch key {
		case "read_bytes":
			read = &n
		case "write_bytes":
			write = &n
		}
	}
	return read, write
}
