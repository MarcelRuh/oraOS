package system

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"oraos/internal/plans"
	"oraos/internal/svc"
)

const (
	saverKey      = "system.saver"
	saverInterval = 30 * time.Second
	// Zwei Messungen über der Grenze schalten ein, vier darunter wieder aus.
	saverOver, saverUnder = 2, 4
	// So lange dürfen Aufgaben warten, bevor oraOS einmal Bescheid gibt.
	saverPatience = 6 * time.Hour

	saverDefaultLoad, saverDefaultTemp = 85, 75
)

// Beide Werte gelten für den ganzen Prozess, damit andere Pakete sie ohne
// Verdrahtung und ohne Sperre abfragen können.
var saverOn, backgroundBusy atomic.Bool

// BackgroundBusy meldet, ob aufwendige Hintergrundarbeit gerade warten soll.
// Nur wahr, wenn der Sparmodus eingeschaltet ist und CPU-Last, Temperatur oder
// freier Arbeitsspeicher die Grenze anhaltend überschreiten. Vom Benutzer
// gestartete Aktionen sollen sich davon nicht aufhalten lassen.
func BackgroundBusy() bool { return backgroundBusy.Load() }

// SaverEnabled meldet, ob der Sparmodus eingeschaltet ist.
func SaverEnabled() bool { return saverOn.Load() }

// SaverOptions sind die einstellbaren Grenzen des Sparmodus.
type SaverOptions struct {
	Enabled bool `json:"enabled"`
	// LoadPercent ist die Last je Prozessorkern (1-Minuten-Mittel).
	LoadPercent int `json:"loadPercent"`
	Temperature int `json:"temperature"`
	// MemoryMiB ist der freie Arbeitsspeicher, unter dem Aufgaben warten
	// (0 = automatisch, 10 % des Speichers, höchstens 512 MiB).
	MemoryMiB int `json:"memoryMiB"`
}

// SaverStatus ist der Sparmodus samt aktuellem Zustand.
type SaverStatus struct {
	SaverOptions
	Active bool `json:"active"`
	// Reasons: load, heat, memory.
	Reasons []string   `json:"reasons"`
	Since   *time.Time `json:"since"`
	// Recommended: wenig RAM oder Systemdatenträger ist eine SD-Karte.
	Recommended bool     `json:"recommended"`
	Load        float64  `json:"load"`
	Celsius     *float64 `json:"celsius"`
	FreeMiB     *uint64  `json:"freeMiB"`
	LimitMiB    uint64   `json:"limitMiB"`
}

type saverMonitor struct {
	mu          sync.Mutex
	opts        SaverOptions
	loaded      bool
	over, under int
	reasons     []string
	since       time.Time
	told        bool
}

func (o SaverOptions) valid() error {
	if o.LoadPercent < 50 || o.LoadPercent > 200 {
		return svc.Bad("load", "Wähle eine Last zwischen 50 und 200 %.")
	}
	if o.Temperature < 50 || o.Temperature > 95 {
		return svc.Bad("temperature", "Wähle eine Temperatur zwischen 50 und 95 °C.")
	}
	if o.MemoryMiB < 0 || o.MemoryMiB > 512 {
		return svc.Bad("memory", "Wähle zwischen 0 und 512 MiB freiem Arbeitsspeicher.")
	}
	return nil
}

func (s *Service) saverOptions(ctx context.Context) (SaverOptions, error) {
	o := SaverOptions{LoadPercent: saverDefaultLoad, Temperature: saverDefaultTemp}
	if s.Store == nil {
		return o, nil
	}
	raw, ok, err := s.Store.Setting(ctx, saverKey)
	if err != nil || !ok {
		return o, err
	}
	read := o
	if json.Unmarshal([]byte(raw), &read) != nil || read.valid() != nil {
		return o, nil
	}
	return read, nil
}

// SetSaver speichert den Sparmodus. Beim Ausschalten endet die Drosselung sofort.
func (s *Service) SetSaver(ctx context.Context, a plans.Actor, o SaverOptions) (SaverStatus, error) {
	if !a.Admin {
		return SaverStatus{}, svc.Forbidden("forbidden", "Nur Verwalter dürfen den Sparmodus ändern.")
	}
	if err := o.valid(); err != nil {
		return SaverStatus{}, err
	}
	raw, err := json.Marshal(o)
	if err != nil {
		return SaverStatus{}, err
	}
	m := &s.saver
	m.mu.Lock()
	if err := s.Store.SetSetting(ctx, saverKey, string(raw)); err != nil {
		m.mu.Unlock()
		return SaverStatus{}, svc.Internal("Der Sparmodus konnte nicht gespeichert werden.", err)
	}
	m.opts, m.loaded = o, true
	saverOn.Store(o.Enabled)
	if !o.Enabled {
		m.reset()
	}
	m.mu.Unlock()
	_ = svc.Audit(ctx, s.Store, s.Log, a, "system.saver", "success", o)
	return s.Saver(ctx)
}

func (m *saverMonitor) reset() {
	m.over, m.under, m.reasons, m.since, m.told = 0, 0, nil, time.Time{}, false
	backgroundBusy.Store(false)
}

func (m *saverMonitor) load(ctx context.Context, s *Service) error {
	if m.loaded {
		return nil
	}
	o, err := s.saverOptions(ctx)
	if err != nil {
		return err
	}
	m.opts, m.loaded = o, true
	saverOn.Store(o.Enabled)
	return nil
}

// Saver liefert Einstellungen, Zustand und aktuelle Messwerte.
func (s *Service) Saver(ctx context.Context) (SaverStatus, error) {
	m := &s.saver
	m.mu.Lock()
	err := m.load(ctx, s)
	st := SaverStatus{SaverOptions: m.opts, Active: !m.since.IsZero(), Reasons: append([]string{}, m.reasons...)}
	if st.Active {
		since := m.since
		st.Since = &since
	}
	m.mu.Unlock()
	if err != nil {
		return st, svc.Internal("Der Sparmodus konnte nicht gelesen werden.", err)
	}
	now := s.pressure()
	st.Load, st.Celsius, st.LimitMiB = math.Round(now.load), now.celsius, now.limit(st.MemoryMiB)>>20
	if now.total > 0 {
		free := now.free >> 20
		st.FreeMiB = &free
	}
	// Geräte mit bis zu 2 GB RAM; der Grafikspeicher ist dort schon abgezogen.
	st.Recommended = now.total > 0 && now.total < 3<<30 || s.sdSystem()
	return st, nil
}

// pressure ist eine Momentaufnahme ohne zusätzliche Prozesse.
type pressure struct {
	load, slowLoad float64 // Prozent je Kern (1 und 15 Minuten)
	cores          int
	celsius        *float64
	total, free    uint64
}

func (p pressure) limit(mib int) uint64 {
	if mib > 0 {
		return uint64(mib) << 20
	}
	return min(p.total/10, 512<<20)
}

func (p pressure) reasons(o SaverOptions, margin float64) []string {
	out := []string{}
	if p.load >= float64(o.LoadPercent)*(1-margin) {
		out = append(out, "load")
	}
	if p.celsius != nil && *p.celsius >= float64(o.Temperature)*(1-margin/2) {
		out = append(out, "heat")
	}
	if p.total > 0 && float64(p.free) < float64(p.limit(o.MemoryMiB))*(1+margin) {
		out = append(out, "memory")
	}
	return out
}

func (s *Service) pressure() pressure {
	p := pressure{cores: s.cores()}
	load := s.load()
	p.load, p.slowLoad = load[0]/float64(p.cores)*100, load[2]/float64(p.cores)*100
	p.celsius = cpuTemp(s.temps())
	mi := s.meminfo()
	p.total, p.free = mi["MemTotal"], mi["MemAvailable"]
	// Den ZFS-Zwischenspeicher zählt Linux nicht als verfügbar, obwohl er bei
	// Bedarf schrumpft. Vorsichtig gerechnet zählt die Hälfte davon.
	size, least, _ := s.arc()
	if size > least {
		p.free = min(p.free+(size-least)/2, p.total)
	}
	return p
}

// cpuTemp nimmt den Prozessorsensor. Andere Fühler (etwa NVMe) haben eigene
// Grenzen und zählen nur, wenn es keinen erkennbaren Prozessorsensor gibt.
func cpuTemp(temps []Temp) *float64 {
	var cpu, all *float64
	for _, t := range temps {
		v := t.Celsius
		if all == nil || v > *all {
			all = &v
		}
		label := strings.ToLower(t.Label)
		if slices.ContainsFunc([]string{"cpu", "core", "package", "tctl", "tdie", "k10temp", "soc"}, func(k string) bool { return strings.Contains(label, k) }) && (cpu == nil || v > *cpu) {
			cpu = &v
		}
	}
	if cpu != nil {
		return cpu
	}
	return all
}

func (s *Service) cores() int {
	n := 0
	for l := range strings.Lines(readTrim(s.proc("stat"))) {
		if len(l) > 3 && strings.HasPrefix(l, "cpu") && l[3] >= '0' && l[3] <= '9' {
			n++
		}
	}
	return max(n, 1)
}

func (s *Service) arc() (size, least, most uint64) {
	file, err := os.Open(s.proc("spl/kstat/zfs/arcstats"))
	if err != nil {
		return 0, 0, 0
	}
	defer file.Close()
	// Diese drei Zähler genügen auch beim regelmäßigen Abtasten der Auslastung.
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if !bytes.HasPrefix(line, []byte("size")) && !bytes.HasPrefix(line, []byte("c_m")) {
			continue
		}
		fields := bytes.Fields(line)
		if len(fields) != 3 {
			continue
		}
		n, err := strconv.ParseUint(string(fields[2]), 10, 64)
		if err != nil {
			continue
		}
		switch string(fields[0]) {
		case "size":
			size = n
		case "c_min":
			least = n
		case "c_max":
			most = n
		}
		if size > 0 && least > 0 && most > 0 {
			break
		}
	}
	if scanner.Err() != nil {
		return 0, 0, 0
	}
	return size, least, most
}

func (s *Service) sdSystem() bool {
	p := s.PiStatus()
	return p.SDCard != nil && *p.SDCard
}

// RunSaver überwacht die Last. Ausgeschaltet kostet der Sparmodus nichts
// außer einem Zeitgeber.
func (s *Service) RunSaver(ctx context.Context, n Notifier) {
	s.sampleSaver(ctx, n, time.Now())
	t := time.NewTicker(saverInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			backgroundBusy.Store(false)
			return
		case now := <-t.C:
			s.sampleSaver(ctx, n, now)
		}
	}
}

func (s *Service) sampleSaver(ctx context.Context, n Notifier, now time.Time) {
	m := &s.saver
	m.mu.Lock()
	if err := m.load(ctx, s); err != nil || !m.opts.Enabled {
		m.mu.Unlock()
		return
	}
	active, margin := !m.since.IsZero(), 0.0
	if active {
		margin = 0.15 // erst deutlich unter der Grenze wieder freigeben
	}
	reasons := s.pressure().reasons(m.opts, margin)
	if len(reasons) > 0 {
		m.over, m.under = m.over+1, 0
	} else {
		m.over, m.under = 0, m.under+1
	}
	tell := false
	switch {
	case !active && m.over >= saverOver:
		m.since, m.reasons = now, reasons
		backgroundBusy.Store(true)
	case active && m.under >= saverUnder:
		m.reset()
	case active:
		if len(reasons) > 0 {
			m.reasons = reasons
		}
		if !m.told && now.Sub(m.since) >= saverPatience {
			m.told, tell = true, true
		}
	}
	changed := active != !m.since.IsZero()
	m.mu.Unlock()
	if changed {
		svc.Publish(s.Events, "system.saver", map[string]bool{"active": !active})
	}
	if tell && n != nil {
		n.Notify(ctx, "warning", "Hintergrundaufgaben warten", "Das Gerät ist seit mehr als 6 Stunden stark ausgelastet. Automatische Prüfungen, Updates und Abgleiche warten im Sparmodus so lange. Bitte Auslastung und Kühlung prüfen.", "system")
	}
}

// Capacity schätzt, was für weitere Apps noch frei ist.
type Capacity struct {
	TotalBytes uint64 `json:"totalBytes"`
	FreeBytes  uint64 `json:"freeBytes"`
	// ReserveBytes bleibt für System und Lastspitzen frei.
	ReserveBytes uint64 `json:"reserveBytes"`
	UsableBytes  uint64 `json:"usableBytes"`
	Cores        int    `json:"cores"`
	// LoadPercent ist das 15-Minuten-Mittel je Kern.
	LoadPercent float64  `json:"loadPercent"`
	Celsius     *float64 `json:"celsius"`
	// Small, Medium, Large: Apps mit etwa 256 MiB, 768 MiB und 2 GiB.
	Small  int `json:"small"`
	Medium int `json:"medium"`
	Large  int `json:"large"`
	// Level: good, tight, full, unknown. Limits: memory, load, heat.
	Level  string   `json:"level"`
	Limits []string `json:"limits"`
}

const maxCapacityApps = 20 // mehr wäre eine Scheingenauigkeit

// Capacity rechnet nur aus Messwerten des Kernels.
func (s *Service) Capacity() Capacity {
	p := s.pressure()
	c := Capacity{TotalBytes: p.total, FreeBytes: p.free, Cores: p.cores, LoadPercent: math.Round(p.slowLoad),
		Celsius: p.celsius, Level: "unknown", Limits: []string{}}
	if p.total == 0 {
		return c
	}
	c.ReserveBytes = min(max(p.total/10, 256<<20), 2<<30)
	if p.free > c.ReserveBytes {
		c.UsableBytes = p.free - c.ReserveBytes
	}
	fit := func(mib uint64) int { return int(min(c.UsableBytes/(mib<<20), maxCapacityApps)) }
	c.Small, c.Medium, c.Large = fit(256), fit(768), fit(2048)
	if c.Medium == 0 {
		c.Limits = append(c.Limits, "memory")
	}
	if p.slowLoad >= 70 {
		c.Limits = append(c.Limits, "load")
	}
	if p.celsius != nil && *p.celsius >= 75 {
		c.Limits = append(c.Limits, "heat")
	}
	switch {
	case c.Small == 0 || p.slowLoad >= 100:
		c.Level = "full"
	case len(c.Limits) > 0:
		c.Level = "tight"
	default:
		c.Level = "good"
	}
	return c
}
