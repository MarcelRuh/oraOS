package system

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type PowerSensor struct {
	Kind  string   `json:"kind"`
	Name  string   `json:"name"`
	Watts *float64 `json:"watts,omitempty"`
}

func powerSensor(kind, name string, watts float64) PowerSensor {
	s := PowerSensor{Kind: kind, Name: name}
	if watts >= 0.05 && watts < 100000 {
		value := math.Round(watts*10) / 10
		s.Watts = &value
	}
	return s
}

// Nur bekannte Messbereiche ausgeben. Firmwaretexte und Grenzwerte
// gehören weder in die Live-Anzeige noch in die Leistungssumme.
func classifyChannel(driver, channel, label string) (string, string) {
	switch label {
	case "system", "system power", "total system power", "system input power", "system power consumption", "system power draw":
		return "system", "hwmon"
	case "platform power", "platform", "psys":
		return "platform", "hwmon"
	case "cpu power", "cpu package", "cpu package power", "cpu", "cpu ppt":
		return "cpu", "hwmon"
	case "ram power", "dram", "dram power", "memory power", "dimm power", "ddr power":
		return "ram", "hwmon"
	case "motherboard", "mainboard", "motherboard power", "mainboard power":
		return "board", "hwmon"
	case "psu", "psu power", "psu input power", "psu output power", "power supply power":
		return "psu", "hwmon"
	case "gpu power", "gpu", "gpu board power":
		return "gpu", "hwmon"
	}
	switch driver {
	case "amdgpu", "radeon", "nouveau", "nvidia", "i915", "xe":
		if channel == "power1" {
			if driver == "amdgpu" {
				return "gpu", "AMDGPU · SoC"
			}
			return "gpu", driver
		}
	case "corsairpsu", "corsair-psu", "corsair_psu":
		if channel == "power1" {
			return "psu", "Corsair"
		}
	case "dps920ab", "ibm-cffps", "ibm_cffps", "fsp-3y":
		switch label {
		case "pin", "pin1", "input power":
			return "psu", "PMBus · Pin"
		case "pout", "pout1", "output power":
			return "psu", "PMBus · Pout"
		}
	}
	return "", ""
}

func sensorText(path string) string {
	return strings.ToLower(readTrim(path))
}

func channelWatts(chip, channel string) float64 {
	for _, suffix := range []string{"_input", "_average"} {
		raw, err := strconv.ParseUint(sensorText(filepath.Join(chip, channel+suffix)), 10, 64)
		if err == nil && raw >= 50000 && raw < 100000000000 {
			return float64(raw) / 1e6
		}
	}
	return 0
}

var powerInput = regexp.MustCompile(`^(power[1-9][0-9]*)_(input|average)$`)

// hwmon verwendet Mikrowatt. Ein Sensor kann sowohl Momentan- als
// auch Mittelwert anbieten. Pro Kanal wird nur ein Wert übernommen.
func powerChannels(root string) []PowerSensor {
	chips, _ := filepath.Glob(filepath.Join(root, "class", "hwmon", "hwmon*"))
	var out []PowerSensor
	for _, chip := range chips {
		files, err := os.ReadDir(chip)
		if err != nil {
			continue
		}
		name := sensorText(filepath.Join(chip, "name"))
		hasSystem := false
		seen := make(map[string]bool)
		for _, file := range files {
			m := powerInput.FindStringSubmatch(file.Name())
			if m == nil || seen[m[1]] {
				continue
			}
			channel := m[1]
			seen[channel] = true
			label := sensorText(filepath.Join(chip, channel+"_label"))
			kind, source := classifyChannel(name, channel, label)
			if kind == "" {
				continue
			}
			sensor := powerSensor(kind, source, channelWatts(chip, channel))
			if kind == "system" && sensor.Watts != nil {
				hasSystem = true
			}
			out = append(out, sensor)
		}
		if !hasSystem {
			if watts := acpiWatts(chip); watts > 0 {
				out = append(out, powerSensor("system", "ACPI", watts))
			}
		}
	}
	return out
}

// ACPI _PMD muss ausschließlich den Systembus nennen.
func acpiWatts(chip string) float64 {
	device := filepath.Join(chip, "device")
	measures := filepath.Join(device, "measures")
	entries, err := os.ReadDir(measures)
	if err != nil || len(entries) != 1 {
		return 0
	}
	path := readTrim(filepath.Join(measures, entries[0].Name(), "path"))
	if path != `\_SB` && path != `\_SB_` {
		return 0
	}
	for _, dir := range []string{chip, device} {
		if watts := channelWatts(dir, "power1"); watts > 0 {
			return watts
		}
	}
	return 0
}

type raplKey struct {
	scope       string
	packageName string
}
type raplValue struct {
	sensor  PowerSensor
	primary bool
}

// Auch bei aktiver Systemmessung alle Zähler weiterverfolgen. MSR und
// MMIO können dasselbe CPU-Paket oder dieselbe DRAM-Zone melden.
func (m *Sampler) powerZones(root string, seconds float64) ([]PowerSensor, *PowerReading) {
	zones, _ := filepath.Glob(filepath.Join(root, "class", "powercap", "*-rapl*:*"))
	previous := m.rapl
	m.rapl = make(map[string]uint64)
	picked := make(map[raplKey]raplValue)
	for _, zone := range zones {
		id := filepath.Base(zone)
		domain := sensorText(filepath.Join(zone, "name"))
		kind := ""
		owner := domain
		switch {
		case domain == "psys":
			kind = "platform"
		case domain == "package" || strings.HasPrefix(domain, "package-"):
			kind = "cpu"
		case domain == "dram":
			idx := strings.LastIndexByte(id, ':')
			if idx < 0 {
				continue
			}
			owner = sensorText(filepath.Join(filepath.Dir(zone), id[:idx], "name"))
			if owner != "package" && !strings.HasPrefix(owner, "package-") {
				continue
			}
			kind = "ram"
		default:
			continue
		}
		if owner == "package" {
			owner = "package-0"
		}
		key := raplKey{kind, owner}
		path := filepath.Join(zone, "energy_uj")
		cacheKey := path + "|" + domain + "|" + owner
		var watts float64
		if current, err := strconv.ParseUint(sensorText(path), 10, 64); err == nil {
			m.rapl[cacheKey] = current
			if last, ok := previous[cacheKey]; ok && seconds >= 0.25 && seconds <= 10 {
				watts = raplWatts(zone, last, current, seconds)
			}
		}
		channel := powerSensor(kind, "RAPL", watts)
		primary := !strings.Contains(id, "-mmio")
		best, ok := picked[key]
		if !ok || (channel.Watts != nil && (best.sensor.Watts == nil || (primary && !best.primary))) {
			picked[key] = raplValue{channel, primary}
		}
	}
	keys := make([]raplKey, 0, len(picked))
	for key := range picked {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].scope != keys[j].scope {
			return keys[i].scope < keys[j].scope
		}
		return keys[i].packageName < keys[j].packageName
	})
	var sensors []PowerSensor
	var cpu float64
	complete := true
	for _, key := range keys {
		s := picked[key].sensor
		sensors = append(sensors, s)
		if key.scope == "cpu" {
			if s.Watts == nil {
				complete = false
			} else {
				cpu += *s.Watts
			}
		}
	}
	if !complete || cpu == 0 || cpu >= 100000 {
		return sensors, nil
	}
	return sensors, powerReading(cpu, "cpu")
}

func selectPower(sensors []PowerSensor, cpu *PowerReading) *PowerReading {
	for _, kind := range []string{"system", "platform"} {
		for _, s := range sensors {
			if s.Kind == kind && s.Watts != nil {
				return &PowerReading{Scope: kind, Watts: *s.Watts}
			}
		}
	}
	if cpu != nil {
		return cpu
	}
	// Bei mehreren Quellen oder fehlenden Paketen keine Teilsumme bilden.
	var single *PowerReading
	for _, s := range sensors {
		if s.Kind != "cpu" {
			continue
		}
		if s.Name == "RAPL" || s.Watts == nil || single != nil {
			return nil
		}
		single = &PowerReading{Scope: "cpu", Watts: *s.Watts}
	}
	return single
}

// SetPowerHistory verbindet den laufenden Sampler mit der geöffneten Datenbank.
func (m *Sampler) SetPowerHistory(h *History) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.powerLog = h
}

// Die Leistung hat einen eigenen Takt, damit Messungen ohne offene
// Oberfläche die Intervalle von CPU und Netzwerk nicht verändern.
func (m *Sampler) measurePower(now time.Time) (*PowerReading, []PowerSensor) {
	root := m.S.sys("")
	sensors := powerChannels(root)
	zones, cpu := m.powerZones(root, now.Sub(m.powerAt).Seconds())
	sensors = m.dcmi.add(sensors, now)
	sensors = append(sensors, zones...)
	reading := selectPower(sensors, cpu)
	if m.powerLog != nil && !m.powerAt.IsZero() {
		m.powerLog.recordPower(m.powerAt, now, m.lastPower, reading)
	}
	m.powerAt = now
	m.lastPower = reading
	m.lastSensors = sensors
	return reading, sensors
}

func (m *Sampler) backgroundPower() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if m.powerLog == nil {
		return
	}
	interval := 6 * time.Second
	if m.lastPower == nil && len(m.rapl) == 0 && !m.dcmi.present {
		interval = time.Minute
	}
	if dt := now.Sub(m.powerAt); dt >= 0 && dt < interval {
		return
	}
	m.measurePower(now)
}
