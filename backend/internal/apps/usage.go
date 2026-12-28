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
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/store"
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
	// MemoryBytes stammt aus Docker oder ersatzweise aus der Prozessmessung.
	MemoryBytes     *int64 `json:"memoryBytes,omitempty"`
	MemoryEstimated bool   `json:"memoryEstimated,omitempty"`
	// Zähler seit dem Start der Container, von Docker auf drei Stellen
	// gerundet. Sie fallen nach einem Neustart zurück. Das Netz fehlt bei Apps
	// im Netz des Rechners: Docker misst es dort nicht.
	RxBytes    *int64 `json:"rxBytes,omitempty"`
	TxBytes    *int64 `json:"txBytes,omitempty"`
	ReadBytes  *int64 `json:"readBytes,omitempty"`
	WriteBytes *int64 `json:"writeBytes,omitempty"`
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
			CPUPercent: m.cpu, MemoryBytes: m.mem, MemoryEstimated: m.estimated,
			RxBytes: m.rx, TxBytes: m.tx, ReadBytes: m.read, WriteBytes: m.write})
	}
	return out, nil
}

// appMeasure sind Container und Messwerte einer App (nil = nicht gemessen).
type appMeasure struct {
	runningIDs     []string
	rxRate, txRate *float64
	containers     []Container
	containerUsage
}

// usageSnapshot ist eine Messung je App-ID. Apps, deren Container nicht
// abgefragt werden konnten, fehlen.
type usageSnapshot map[string]appMeasure

// usageCache hält die letzte Messung und sorgt dafür, dass immer höchstens
// eine läuft. Der Nullwert ist einsatzbereit.
type usageCache struct {
	mu     sync.Mutex
	gen    uint64 // steigt, wenn sich Apps ändern
	at     time.Time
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
			at := now()
			f.snap.rates(c.snap, at.Sub(c.at))
			c.snap, c.at, c.until = f.snap, at, at.Add(usageTTL)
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
	if stats != nil {
		s.watchMemory(ctx, snap)
	}
	return snap
}

// listedContainer ist ein Container aus docker ps.
type listedContainer struct {
	ID      string `json:"id"`
	Names   string `json:"name"`
	Image   string `json:"image"`
	State   string `json:"state"`
	Status  string `json:"status"`
	Project string `json:"project"`
	// Networks sind die eigenen Netze mit Komma getrennt; leer, wenn der
	// Container das Netz eines anderen mitbenutzt (network_mode: service:…).
	Networks string `json:"networks"`
}

func (c listedContainer) running() bool { return c.State == "running" }

// name liefert den eigenen Namen. Docker hängt mit Komma die Namen an, unter
// denen andere Container ihn über "links" kennen ("anderer/alias").
func (c listedContainer) name() string {
	names := strings.Split(c.Names, ",")
	for _, n := range names {
		if !strings.Contains(n, "/") {
			return n
		}
	}
	return names[0]
}

// health liest die Gesundheit aus der Statusangabe, z. B.
// "Up 5 minutes (healthy)" oder "Up 3 seconds (health: starting)".
func (c listedContainer) health() string {
	if !c.running() {
		return ""
	}
	_, h, _ := strings.Cut(strings.TrimSuffix(c.Status, ")"), " (")
	switch h = strings.TrimPrefix(h, "health: "); h {
	case "starting", "healthy", "unhealthy", "none":
		return h
	}
	return ""
}

// viewContainers wandelt die Container in die Form von parsePs um.
func viewContainers(list []listedContainer) []Container {
	cs := make([]Container, 0, len(list))
	for _, c := range list {
		var exitCode int
		if c.State == "exited" {
			if after, ok := strings.CutPrefix(c.Status, "Exited ("); ok {
				if value, _, ok := strings.Cut(after, ")"); ok {
					exitCode, _ = strconv.Atoi(value)
				}
			}
		}
		cs = append(cs, Container{Name: c.name(), State: c.State, Health: c.health(), Image: c.Image, exitCode: exitCode})
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].Name < cs[j].Name })
	return cs
}

// appContainers liefert die Container je installierter App.
func (s *Service) appContainers(ctx context.Context) (map[string][]listedContainer, error) {
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	return s.containersOf(ctx, all)
}

// containersOf fragt Docker einmal nach den Containern aller genannten Apps.
// Apps ohne Compose-Datei fehlen im Ergebnis (Zustand unbekannt), Apps ohne
// Container haben eine leere Liste. Fremde Compose-Projekte fallen heraus.
func (s *Service) containersOf(ctx context.Context, all []store.App) (map[string][]listedContainer, error) {
	out := make(map[string][]listedContainer, len(all))
	byProject := make(map[string]string, len(all))
	for _, a := range all {
		p, err := s.project(a.ID)
		if err != nil {
			continue
		}
		// Ohne Compose-Datei gilt der gespeicherte Zustand.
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
	list, err := parseLines[listedContainer](res.Stdout)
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
func (s *Service) containerStats(ctx context.Context, list map[string][]listedContainer) (map[string]containerUsage, error) {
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
		// Nur angeforderte, validierte IDs verwenden, nie einen Pfad aus
		// der Ausgabe bilden. Eine echte Docker-Null bleibt eine Null.
		for _, id := range part {
			if u, ok := out[id]; ok && u.mem == nil {
				u.mem = s.containerMemory(ctx, id)
				u.estimated = u.mem != nil
				out[id] = u
			}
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
// mem "512.3MiB / 7.6GiB", pids "17", net "1.2MB / 34kB" (empfangen/gesendet),
// block "5.1MB / 0B" (gelesen/geschrieben). Ohne Messung steht dort "--".
type statsEntry struct {
	ID    string `json:"id"`
	CPU   string `json:"cpu"`
	Mem   string `json:"mem"`
	PIDs  string `json:"pids"`
	Net   string `json:"net"`
	Block string `json:"block"`
}

// containerUsage sind Messwerte eines Containers oder einer App (nil = nicht gemessen).
type containerUsage struct {
	cpu         *float64
	mem         *int64
	estimated   bool
	rx, tx      *int64
	read, write *int64
}

func (e statsEntry) usage() containerUsage {
	var u containerUsage
	used, limit, _ := strings.Cut(e.Mem, "/")
	mem, memOK := parseSize(used)
	limitB, limitOK := parseSize(limit)
	// Beendete Container meldet Docker mit lauter Nullen: "0B / 0B", 0 Prozesse.
	// Ohne Speichercontroller können auch laufende Container 0B / 0B melden.
	if limitOK && limitB == 0 && e.PIDs == "0" {
		return u
	}
	if cpu, ok := parsePercent(e.CPU); ok {
		u.cpu = &cpu
	}
	if memOK && limitOK && limitB > 0 {
		u.mem = &mem
	}
	u.rx, u.tx = parseCounters(e.Net)
	u.read, u.write = parseCounters(e.Block)
	return u
}

// sumUsage zählt die laufenden Container einer App zusammen. Fehlt der Wert
// auch nur eines Containers, fehlt die Summe: Eine zu kleine Zahl wäre falsch.
func sumUsage(cs []listedContainer, stats map[string]containerUsage) appMeasure {
	m := appMeasure{containers: make([]Container, 0, len(cs))}
	var cpu total[float64]
	var mem, rx, tx, read, write total[int64]
	for _, c := range cs {
		m.containers = append(m.containers, Container{State: c.State})
		if !c.running() {
			continue
		}
		m.runningIDs = append(m.runningIDs, c.ID)
		u := stats[c.ID]
		cpu.add(u.cpu)
		mem.add(u.mem)
		m.estimated = m.estimated || u.estimated
		read.add(u.read)
		write.add(u.write)
		switch c.Networks {
		case "":
			// Docker meldet hier die Zähler des mitbenutzten Containers. Der
			// gehört zur selben App und zählt schon selbst.
		case "host":
			// Docker meldet hier immer 0, gemessen wird nichts.
			rx.add(nil)
			tx.add(nil)
		default:
			rx.add(u.rx)
			tx.add(u.tx)
		}
	}
	slices.Sort(m.runningIDs)
	if m.cpu = cpu.value(); m.cpu != nil {
		*m.cpu = math.Round(*m.cpu*100) / 100 // Docker liefert zwei Nachkommastellen
	}
	m.mem, m.rx, m.tx = mem.value(), rx.value(), tx.value()
	m.estimated = m.mem != nil && m.estimated
	// Kann der Kernel die Datenträgerzugriffe nicht zuordnen (z. B. bei ZFS),
	// meldet Docker ebenfalls 0. Ganz ohne Zugriffe gilt daher: nicht gemessen.
	if read.sum != 0 || write.sum != 0 {
		m.read, m.write = read.value(), write.value()
	}
	return m
}

// total ist eine Summe, die nur mit allen Einzelwerten gilt.
type total[T int64 | float64] struct {
	sum     T
	n       int
	missing bool
}

func (t *total[T]) add(v *T) {
	if v == nil {
		t.missing = true
		return
	}
	t.sum += *v
	t.n++
}

func (t *total[T]) value() *T {
	if t.missing || t.n == 0 {
		return nil
	}
	return &t.sum
}

var (
	percentRe = regexp.MustCompile(`^([0-9]{1,9}(?:\.[0-9]{1,9})?)%$`)
	sizeRe    = regexp.MustCompile(`^([0-9]{1,9}(?:\.[0-9]{1,9})?)(B|KiB|MiB|GiB|TiB|PiB)$`)
	sizeUnits = map[string]float64{"B": 1, "KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40, "PiB": 1 << 50}
	// Zähler gibt Docker mit drei Stellen und in Tausenderschritten aus: "12.3kB",
	// auch "1e+03kB".
	counterRe    = regexp.MustCompile(`^([0-9]{1,9}(?:\.[0-9]{1,9})?(?:e\+[0-9]{2})?)(B|kB|MB|GB|TB|PB|EB)$`)
	counterUnits = map[string]float64{"B": 1, "kB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12, "PB": 1e15, "EB": 1e18}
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
func parseSize(v string) (int64, bool) { return parseBytes(v, sizeRe, sizeUnits) }

// parseCounters liest ein Zählerpaar wie "1.2MB / 34kB" (nil = nicht gemessen).
func parseCounters(v string) (a, b *int64) {
	first, second, _ := strings.Cut(v, "/")
	x, okX := parseBytes(first, counterRe, counterUnits)
	y, okY := parseBytes(second, counterRe, counterUnits)
	if !okX || !okY {
		return nil, nil
	}
	return &x, &y
}

func parseBytes(v string, re *regexp.Regexp, units map[string]float64) (int64, bool) {
	g := re.FindStringSubmatch(strings.TrimSpace(v))
	if g == nil {
		return 0, false
	}
	f, err := strconv.ParseFloat(g[1], 64)
	f = math.Round(f * units[g[2]])
	if err != nil || f >= math.MaxInt64 {
		return 0, false
	}
	return int64(f), true
}
