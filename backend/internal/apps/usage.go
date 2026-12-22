package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/sysexec"
)

const (
	// usageTTL: So lange gilt eine Messung. Mehrere offene Tabs teilen sich
	// damit eine Docker-Abfrage; Home fragt etwa alle 8 Sekunden.
	usageTTL = 5 * time.Second
	// usageTimeout begrenzt eine Messung (docker stats braucht etwa 2 Sekunden).
	usageTimeout = 15 * time.Second
)

// AppUsage ist der aktuelle Verbrauch einer App: alle laufenden Container
// zusammen. Fehlende Werte heißen „nicht gemessen“, 0 ist eine echte Null.
type AppUsage struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	// CPUPercent: 100 = ein logischer Kern voll ausgelastet (wie docker stats).
	CPUPercent *float64 `json:"cpuPercent,omitempty"`
	// MemoryBytes ist der belegte Arbeitsspeicher ohne Dateicache.
	MemoryBytes *int64 `json:"memoryBytes,omitempty"`
}

// Usage liefert den Verbrauch aller installierten Apps. Docker wird für alle
// Apps gemeinsam gefragt; ist es nicht erreichbar, fehlen nur die Messwerte.
func (s *Service) Usage(ctx context.Context) ([]AppUsage, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AppUsage, 0, len(all))
	if len(all) == 0 {
		return out, nil
	}
	snap, err := s.usage.get(ctx, s.now, s.measure)
	if err != nil {
		return nil, err
	}
	for _, a := range all {
		m, known := snap[a.ID]
		out = append(out, AppUsage{ID: a.ID, Name: a.Name, State: deriveState(a.State, m.containers, known),
			CPUPercent: m.cpu, MemoryBytes: m.mem})
	}
	return out, nil
}

// appMeasure sind Container und Messwerte einer App (nil = nicht gemessen).
type appMeasure struct {
	containers []Container
	cpu        *float64
	mem        *int64
}

// usageSnapshot ist eine Messung je App-ID. Apps, deren Container nicht
// abgefragt werden konnten, fehlen.
type usageSnapshot map[string]appMeasure

// usageCache hält die letzte Messung und sorgt dafür, dass immer höchstens
// eine läuft. Der Nullwert ist einsatzbereit.
type usageCache struct {
	mu     sync.Mutex
	gen    uint64 // steigt, wenn sich Apps ändern
	snap   usageSnapshot
	until  time.Time // snap gilt bis dahin (Nullwert = keine Messung)
	flight *usageFlight
}

type usageFlight struct {
	gen  uint64
	done chan struct{}
	snap usageSnapshot // erst nach done lesen
}

// invalidate verwirft die Messung, weil sich eine App geändert hat. Eine
// gerade laufende Messung gilt für spätere Anfragen nicht mehr.
func (c *usageCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	c.until = time.Time{}
}

// get liefert die gültige Messung, wartet auf die laufende oder startet eine
// neue. Die Messung hängt nicht an ctx: Schließt jemand den Tab, warten die
// anderen trotzdem nicht umsonst.
func (c *usageCache) get(ctx context.Context, now func() time.Time, measure func(context.Context) usageSnapshot) (usageSnapshot, error) {
	c.mu.Lock()
	want := c.gen
	for {
		if now().Before(c.until) {
			defer c.mu.Unlock()
			return c.snap, nil
		}
		f := c.flight
		if f == nil {
			f = &usageFlight{gen: c.gen, done: make(chan struct{})}
			c.flight = f
			go c.fly(context.WithoutCancel(ctx), f, now, measure)
		}
		c.mu.Unlock()
		select {
		case <-f.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if f.gen >= want {
			return f.snap, nil
		}
		c.mu.Lock()
	}
}

func (c *usageCache) fly(ctx context.Context, f *usageFlight, now func() time.Time, measure func(context.Context) usageSnapshot) {
	ctx, cancel := context.WithTimeout(ctx, usageTimeout)
	defer cancel()
	// Auch wenn measure abbricht, darf niemand ewig warten.
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.gen == f.gen {
			c.snap, c.until = f.snap, now().Add(usageTTL)
		}
		c.flight = nil
		close(f.done)
	}()
	f.snap = measure(ctx)
}

// measure fragt Docker nach allen Containern der installierten Apps. Das sind
// zwei Befehle, egal wie viele Apps es gibt (mehr nur bei sehr vielen Containern).
func (s *Service) measure(ctx context.Context) usageSnapshot {
	list, err := s.appContainers(ctx)
	if err != nil {
		s.log().Debug("Container-Abfrage für den Verbrauch fehlgeschlagen", "err", err)
		return nil
	}
	stats, err := s.containerStats(ctx, list)
	var gone *sysexec.ExitError
	if errors.As(err, &gone) {
		// Verschwindet ein Container zwischen den beiden Befehlen, scheitert
		// docker stats für alle. Einmal mit frischer Liste wiederholen.
		if list, err = s.appContainers(ctx); err != nil {
			s.log().Debug("Container-Abfrage für den Verbrauch fehlgeschlagen", "err", err)
			return nil
		}
		stats, err = s.containerStats(ctx, list)
	}
	if err != nil {
		s.log().Debug("Verbrauch der Apps nicht messbar", "err", err)
		stats = nil
	}
	snap := make(usageSnapshot, len(list))
	for id, cs := range list {
		snap[id] = sumUsage(cs, stats)
	}
	return snap
}

// usageContainer ist ein Container aus docker ps.
type usageContainer struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Project string `json:"project"`
}

func (c usageContainer) running() bool { return c.State == "running" }

// appContainers liefert die Container je installierter App. Fremde
// Compose-Projekte fallen hier heraus und werden auch nicht gemessen.
func (s *Service) appContainers(ctx context.Context) (map[string][]usageContainer, error) {
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]usageContainer, len(all))
	byProject := make(map[string]string, len(all))
	for _, a := range all {
		p, err := s.project(a.ID)
		if err != nil {
			continue
		}
		// Wie in der App-Liste: ohne Compose-Datei gilt der gespeicherte Zustand.
		if _, err := os.Stat(p.File()); err != nil {
			continue
		}
		byProject[p.Name] = a.ID
		out[a.ID] = nil
	}
	if len(byProject) == 0 {
		return out, nil
	}
	res, err := s.Run.Run(ctx, sysexec.ContainerList())
	if err != nil {
		return nil, err
	}
	list, err := parseLines[usageContainer](res.Stdout)
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		if id, ok := byProject[c.Project]; ok {
			c.State = strings.ToLower(c.State)
			out[id] = append(out[id], c)
		}
	}
	return out, nil
}

// containerStats misst alle laufenden Container aus list.
func (s *Service) containerStats(ctx context.Context, list map[string][]usageContainer) (map[string]containerUsage, error) {
	var ids []string
	for _, cs := range list {
		for _, c := range cs {
			if c.running() {
				ids = append(ids, c.ID)
			}
		}
	}
	slices.Sort(ids)
	out := make(map[string]containerUsage, len(ids))
	for part := range slices.Chunk(ids, sysexec.MaxStatsContainers) {
		cmd, err := sysexec.ContainerStats(part)
		if err != nil {
			return nil, err
		}
		res, err := s.Run.Run(ctx, cmd)
		if err != nil {
			return nil, err
		}
		stats, err := parseLines[statsEntry](res.Stdout)
		if err != nil {
			return nil, err
		}
		for _, e := range stats {
			out[e.ID] = e.usage()
		}
	}
	return out, nil
}

// parseLines liest eine JSON-Zeile je Eintrag.
func parseLines[T any](out []byte) ([]T, error) {
	var list []T
	for line := range bytes.Lines(out) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var e T
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, err
		}
		list = append(list, e)
	}
	return list, nil
}

// statsEntry ist eine Zeile aus docker stats, z. B. cpu "12.34%",
// mem "512.3MiB / 7.6GiB", pids "17". Ohne Messung steht dort "--".
type statsEntry struct {
	ID   string `json:"id"`
	CPU  string `json:"cpu"`
	Mem  string `json:"mem"`
	PIDs string `json:"pids"`
}

// containerUsage sind die Messwerte eines Containers (nil = nicht gemessen).
type containerUsage struct {
	cpu *float64
	mem *int64
}

func (e statsEntry) usage() containerUsage {
	var u containerUsage
	used, limit, _ := strings.Cut(e.Mem, "/")
	mem, memOK := parseSize(used)
	limitB, limitOK := parseSize(limit)
	// Beendete Container meldet Docker mit lauter Nullen: "0B / 0B", 0 Prozesse.
	// Ein laufender hat immer eine Speichergrenze (notfalls den ganzen Rechner).
	if limitOK && limitB == 0 && e.PIDs == "0" {
		return u
	}
	if cpu, ok := parsePercent(e.CPU); ok {
		u.cpu = &cpu
	}
	if memOK && limitOK && limitB > 0 {
		u.mem = &mem
	}
	return u
}

// sumUsage zählt die laufenden Container einer App zusammen. Fehlt der Wert
// auch nur eines Containers, fehlt die Summe: Eine zu kleine Zahl wäre falsch.
func sumUsage(cs []usageContainer, stats map[string]containerUsage) appMeasure {
	m := appMeasure{containers: make([]Container, 0, len(cs))}
	running, cpuN, memN := 0, 0, 0
	var cpu float64
	var mem int64
	for _, c := range cs {
		m.containers = append(m.containers, Container{State: c.State})
		if !c.running() {
			continue
		}
		running++
		u := stats[c.ID]
		if u.cpu != nil {
			cpu += *u.cpu
			cpuN++
		}
		if u.mem != nil {
			mem += *u.mem
			memN++
		}
	}
	if running > 0 && cpuN == running {
		cpu = math.Round(cpu*100) / 100 // Docker liefert zwei Nachkommastellen
		m.cpu = &cpu
	}
	if running > 0 && memN == running {
		m.mem = &mem
	}
	return m
}

var (
	percentRe = regexp.MustCompile(`^([0-9]{1,9}(?:\.[0-9]{1,9})?)%$`)
	sizeRe    = regexp.MustCompile(`^([0-9]{1,9}(?:\.[0-9]{1,9})?)(B|KiB|MiB|GiB|TiB|PiB)$`)
	sizeUnits = map[string]float64{"B": 1, "KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40, "PiB": 1 << 50}
)

func parsePercent(v string) (float64, bool) {
	g := percentRe.FindStringSubmatch(strings.TrimSpace(v))
	if g == nil {
		return 0, false
	}
	f, err := strconv.ParseFloat(g[1], 64)
	return f, err == nil
}

// parseSize liest eine Größe von Docker (1 KiB = 1024 Bytes).
func parseSize(v string) (int64, bool) {
	g := sizeRe.FindStringSubmatch(strings.TrimSpace(v))
	if g == nil {
		return 0, false
	}
	f, err := strconv.ParseFloat(g[1], 64)
	f = math.Round(f * sizeUnits[g[2]])
	if err != nil || f >= math.MaxInt64 {
		return 0, false
	}
	return int64(f), true
}
