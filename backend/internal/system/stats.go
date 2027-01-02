package system

import (
	"bufio"
	"bytes"
	"context"
	"math"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Temp ist ein Temperaturfühler.
type Temp struct {
	Label   string  `json:"label"`
	Celsius float64 `json:"celsius"`
}

// NetRate ist der Durchsatz einer Netzwerkkarte.
type NetRate struct {
	Name          string   `json:"name"`
	RxBytesPerSec float64  `json:"rxBytesPerSec"`
	TxBytesPerSec float64  `json:"txBytesPerSec"`
	Addresses     []string `json:"addresses,omitempty"`
}

// Stats ist die aktuelle Auslastung (GET /system/stats, WebSocket "stats").
type Stats struct {
	At               time.Time     `json:"at"`
	CPUPercent       float64       `json:"cpuPercent"`
	Load             []float64     `json:"load"`
	MemUsedBytes     uint64        `json:"memUsedBytes"`
	MemTotalBytes    uint64        `json:"memTotalBytes"`
	ZFSArcBytes      uint64        `json:"zfsArcBytes,omitempty"`
	ZFSArcMaxBytes   uint64        `json:"zfsArcMaxBytes,omitempty"`
	ZFSArcHitPercent *float64      `json:"zfsArcHitPercent,omitempty"`
	SwapUsedBytes    uint64        `json:"swapUsedBytes"`
	SwapTotalBytes   uint64        `json:"swapTotalBytes"`
	UptimeSeconds    int64         `json:"uptimeSeconds"`
	Power            *PowerReading `json:"power,omitempty"`
	PowerSensors     []PowerSensor `json:"powerSensors,omitempty"`
	Temps            []Temp        `json:"temps"`
	Net              []NetRate     `json:"net"`
}

type cpuSample struct{ idle, total uint64 }

type netSample struct{ rx, tx uint64 }

// Sampler misst die Auslastung als Differenz zur letzten Messung.
type Sampler struct {
	S *Service

	mu          sync.Mutex
	at          time.Time
	cpu         cpuSample
	arc         arcStats
	rapl        map[string]uint64
	powerLog    *History
	powerAt     time.Time
	lastPower   *PowerReading
	lastSensors []PowerSensor
	dcmi        dcmiCache
	net         map[string]netSample
	last        Stats
	hasLast     bool
}

// NewSampler legt einen Sampler an und nimmt eine erste Messung.
func NewSampler(s *Service) *Sampler {
	sm := &Sampler{S: s}
	sm.Sample()
	return sm
}

// Sample misst jetzt (CPU und Netzwerk als Rate seit der letzten Messung).
func (m *Sampler) Sample() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sampleLocked(m.now())
}

func (m *Sampler) now() time.Time {
	if m.S.nowFn != nil {
		return m.S.nowFn()
	}
	return time.Now().UTC()
}

func (m *Sampler) sampleLocked(now time.Time) Stats {
	s := m.S
	cpu := s.readCPU()
	netNow := s.readNet()
	st := Stats{At: now, UptimeSeconds: s.uptime(), Load: s.load(), Temps: s.temps(), Net: []NetRate{}}
	if !m.at.IsZero() && cpu.total > m.cpu.total && m.cpu.total > 0 && cpu.idle >= m.cpu.idle {
		dt, idle := cpu.total-m.cpu.total, cpu.idle-m.cpu.idle
		if idle <= dt {
			busy := float64(dt-idle) / float64(dt) * 100
			st.CPUPercent = math.Round(clamp(busy, 0, 100)*10) / 10
		}
	}
	secs := now.Sub(m.at).Seconds()
	if age := now.Sub(m.powerAt); m.powerAt.After(m.at) && age >= 0 && age < statsMaxAge {
		st.Power, st.PowerSensors = m.lastPower, m.lastSensors
	} else {
		st.Power, st.PowerSensors = m.measurePower(now)
	}
	addrs := ifAddrs(netNow)
	names := make([]string, 0, len(netNow))
	for n := range netNow {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		cur := netNow[n]
		r := NetRate{Name: n, Addresses: addrs[n]}
		if prev, ok := m.net[n]; ok && secs > 0 && !m.at.IsZero() {
			if cur.rx >= prev.rx {
				r.RxBytesPerSec = math.Round(float64(cur.rx-prev.rx) / secs)
			}
			if cur.tx >= prev.tx {
				r.TxBytesPerSec = math.Round(float64(cur.tx-prev.tx) / secs)
			}
		}
		st.Net = append(st.Net, r)
	}
	mi := s.meminfo()
	st.MemTotalBytes = mi["MemTotal"]
	arc := s.arc()
	st.ZFSArcBytes = arc.size
	st.ZFSArcMaxBytes = arc.maximum
	st.ZFSArcHitPercent = arc.hitPercent(m.arc)
	m.arc = arc
	if avail, ok := mi["MemAvailable"]; ok && avail <= st.MemTotalBytes {
		st.MemUsedBytes = st.MemTotalBytes - avail
	}
	st.SwapTotalBytes = mi["SwapTotal"]
	if free, ok := mi["SwapFree"]; ok && free <= st.SwapTotalBytes {
		st.SwapUsedBytes = st.SwapTotalBytes - free
	}
	m.at, m.cpu, m.net = now, cpu, netNow
	m.last, m.hasLast = st, true
	return st
}

const statsMaxAge = 1500 * time.Millisecond

// Latest liefert die letzte Messung. Ist sie älter als 1,5 s, wird neu gemessen.
func (m *Sampler) Latest() Stats {
	return m.latest(statsMaxAge)
}

func (m *Sampler) latest(maxAge time.Duration) Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if age := now.Sub(m.at); m.hasLast && age >= 0 && age < maxAge {
		return m.last
	}
	// Auch bei gleichzeitigem Abruf aus mehreren Tabs nur einmal messen.
	return m.sampleLocked(now)
}

// Run veröffentlicht alle interval eine Messung als "stats" – aber nur,
// solange jemand zuhört (count() > 0).
func (m *Sampler) Run(ctx context.Context, interval time.Duration, count func() int) {
	m.startDCMI(ctx)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if m.S.Events == nil || (count != nil && count() == 0) {
				m.backgroundPower()
				continue
			}
			// Ein gerade erfolgter HTTP-Abruf hat schon gemessen.
			// Eine zweite Messung kurz danach verfälscht die Raten.
			m.S.Events.Publish("stats", m.latest(min(interval/2, statsMaxAge)))
		}
	}
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func (s *Service) readCPU() cpuSample {
	f, err := os.Open(s.proc("stat"))
	if err != nil {
		return cpuSample{}
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 || fields[0] != "cpu" {
			continue
		}
		var c cpuSample
		for i, v := range fields[1:] {
			n, _ := strconv.ParseUint(v, 10, 64)
			// guest und guest_nice stecken schon in user/nice.
			if i >= 8 {
				break
			}
			c.total += n
			if i == 3 || i == 4 { // idle, iowait
				c.idle += n
			}
		}
		return c
	}
	return cpuSample{}
}

func (s *Service) load() []float64 {
	f := strings.Fields(readTrim(s.proc("loadavg")))
	out := []float64{0, 0, 0}
	for i := 0; i < 3 && i < len(f); i++ {
		if v, err := strconv.ParseFloat(f[i], 64); err == nil && v >= 0 && !math.IsInf(v, 1) {
			out[i] = v
		}
	}
	return out
}

func (s *Service) readNet() map[string]netSample {
	out := map[string]netSample{}
	f, err := os.Open(s.proc("net/dev"))
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		key, rest, ok := bytes.Cut(sc.Bytes(), []byte(":"))
		key = bytes.TrimSpace(key)
		if !ok || len(key) == 0 || virtualIf(string(key)) {
			continue
		}
		fields := bytes.Fields(rest)
		if len(fields) < 9 {
			continue
		}
		rx, rxErr := strconv.ParseUint(string(fields[0]), 10, 64)
		tx, txErr := strconv.ParseUint(string(fields[8]), 10, 64)
		if rxErr == nil && txErr == nil {
			out[string(key)] = netSample{rx: rx, tx: tx}
		}
	}
	return out
}

// Adressen nur für die angezeigten Schnittstellen abfragen. Insbesondere
// auf Docker-Hosts vermeiden wir so eine Kernelabfrage pro virtuellem Gerät.
func ifAddrs(visible map[string]netSample) map[string][]string {
	if len(visible) == 0 {
		return nil
	}
	out := make(map[string][]string, len(visible))
	ifs, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, ifc := range ifs {
		if _, ok := visible[ifc.Name]; !ok {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLinkLocalUnicast() {
				out[ifc.Name] = append(out[ifc.Name], ipn.IP.String())
			}
		}
	}
	return out
}

// Ein ungültiger Fühlerwert darf die JSON-Ausgabe der übrigen Messungen
// nicht verhindern. Ein fehlender oder unbrauchbarer Wert zählt als 0.
func sensorCelsius(path string) float64 {
	v, err := strconv.ParseFloat(readTrim(path), 64)
	if err != nil || v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v/100) / 10
}

// temps liest hwmon-Fühler (Prozessor, Platten, Mainboard), sonst thermal_zone.
func (s *Service) temps() []Temp {
	const limit = 16
	out := []Temp{}
	haveCPU := false
	// Ein später gefundener Prozessor darf den letzten Plattenfühler ersetzen.
	add := func(label string, v float64) {
		t := Temp{Label: label, Celsius: v}
		cpu := strings.HasPrefix(label, "Prozessor")
		if len(out) < limit {
			out = append(out, t)
		} else if cpu && !haveCPU {
			out[limit-1] = t
		}
		haveCPU = haveCPU || cpu
	}
	hw, _ := filepath.Glob(s.sys("class/hwmon/hwmon*"))
	for _, dir := range hw {
		chip := readTrim(filepath.Join(dir, "name"))
		if len(out) == limit && tempLabel(chip, "") != "Prozessor" {
			continue
		}
		inputs, _ := filepath.Glob(filepath.Join(dir, "temp*_input"))
		for _, in := range inputs {
			v := sensorCelsius(in)
			if v == 0 {
				continue
			}
			label := readTrim(strings.TrimSuffix(in, "_input") + "_label")
			add(tempLabel(chip, label), v)
			if len(out) == limit {
				if haveCPU {
					return out
				}
				break
			}
		}
	}
	// Auf ARM kann die SSD in hwmon stehen und die CPU nur in thermal_zone.
	if haveCPU {
		return out
	}
	haveHW := len(out) > 0
	zones, _ := filepath.Glob(s.sys("class/thermal/thermal_zone*"))
	for _, z := range zones {
		label := tempLabel(readTrim(filepath.Join(z, "type")), "")
		if (haveHW || len(out) == limit) && label != "Prozessor" {
			continue
		}
		v := sensorCelsius(filepath.Join(z, "temp"))
		if v == 0 {
			continue
		}
		add(label, v)
		if len(out) == limit && haveCPU {
			break
		}
	}
	return out
}

// tempLabel macht aus Chipnamen verständliche Bezeichnungen.
func tempLabel(chip, label string) string {
	name := chip
	switch {
	case chip == "cpu_thermal" || chip == "cpu-thermal" || chip == "soc_thermal" || chip == "coretemp" || chip == "k10temp" || chip == "zenpower" || strings.HasPrefix(chip, "x86_pkg"):
		name = "Prozessor"
	case chip == "drivetemp":
		name = "Festplatte"
	case chip == "nvme":
		name = "SSD (NVMe)"
	case strings.HasPrefix(chip, "acpitz"):
		name = "Mainboard"
	case chip == "":
		name = "Fühler"
	}
	if label != "" && label != chip {
		return name + " – " + label
	}
	return name
}
