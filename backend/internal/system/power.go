package system

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// PowerReading nennt den Messbereich, damit ein CPU-Wert nie als Verbrauch
// des gesamten Rechners erscheint.
type PowerReading struct {
	Watts float64 `json:"watts"`
	Scope string  `json:"scope"`
}

func powerReading(watts float64, scope string) *PowerReading {
	return &PowerReading{Watts: math.Round(watts*10) / 10, Scope: scope}
}

// hwmon gibt Leistung in µW an. Ein unbekannter Kanal kann z.B. nur eine
// Grafikkarte messen. Deshalb nur ausdrücklich zugeordnete Sensoren verwenden.
func (s *Service) systemPower() *PowerReading {
	chips, _ := filepath.Glob(s.sys("class/hwmon/hwmon*"))
	for _, chip := range chips {
		labels, _ := filepath.Glob(filepath.Join(chip, "power*_label"))
		for _, label := range labels {
			switch strings.ToLower(readTrim(label)) {
			case "system", "system power", "total system power", "system input power":
				if p := readSystemChannel(strings.TrimSuffix(label, "_label")); p != nil {
					return p
				}
			}
		}

		// ACPI _PMD nennt für den Systemzähler ausschließlich den Systembus.
		// Ältere Kernel führen den Messwert direkt am ACPI-Gerät.
		device := filepath.Join(chip, "device")
		measures := filepath.Join(device, "measures")
		entries, err := os.ReadDir(measures)
		if err != nil || len(entries) != 1 {
			continue
		}
		path := readTrim(filepath.Join(measures, entries[0].Name(), "path"))
		if path != `\_SB` && path != `\_SB_` {
			continue
		}
		for _, dir := range []string{chip, device} {
			if p := readSystemChannel(filepath.Join(dir, "power1")); p != nil {
				return p
			}
		}
	}
	return nil
}

func readSystemChannel(base string) *PowerReading {
	for _, suffix := range []string{"_input", "_average"} {
		if uw, err := strconv.ParseUint(readTrim(base+suffix), 10, 64); err == nil && uw > 0 && uw < 100_000e6 {
			return powerReading(float64(uw)/1e6, "system")
		}
	}
	return nil
}

// readPower läuft im vorhandenen Sampler. RAPL liefert Energie in µJ.
// Erst zwei zeitnahe Messungen derselben Zone ergeben eine mittlere Leistung.
func (m *Sampler) readPower(seconds float64) *PowerReading {
	if p := m.S.systemPower(); p != nil {
		m.rapl = nil
		return p
	}
	prev := m.rapl
	m.rapl = make(map[string]uint64)
	zones, _ := filepath.Glob(m.S.sys("class/powercap/*-rapl*:*"))
	readings := make(map[string]float64)
	for _, zone := range zones {
		name := readTrim(filepath.Join(zone, "name"))
		if name != "psys" && name != "package" && !strings.HasPrefix(name, "package-") {
			continue
		}
		key := zone + "/" + name
		uj, err := strconv.ParseUint(readTrim(filepath.Join(zone, "energy_uj")), 10, 64)
		last, ok := prev[key]
		var watts float64
		if err == nil {
			m.rapl[key] = uj
			if ok && seconds >= 0.25 && seconds <= 10 {
				watts = raplWatts(zone, last, uj, seconds)
			}
		}
		// MSR und MMIO können dasselbe Paket melden. Die Zähler getrennt
		// verfolgen, aber je Paket nur einen gültigen Wert übernehmen.
		if name == "package" {
			name = "package-0"
		}
		if readings[name] == 0 || (watts > 0 && strings.HasPrefix(filepath.Base(zone), "intel-rapl:")) {
			readings[name] = watts
		}
	}
	if platform := readings["psys"]; platform > 0 {
		return powerReading(platform, "platform")
	}
	delete(readings, "psys")
	var packages float64
	for _, watts := range readings {
		if watts <= 0 {
			return nil // Keine Teilsumme bei fehlenden Paketen.
		}
		packages += watts
	}
	if packages > 0 {
		return powerReading(packages, "cpu")
	}
	return nil
}

func raplWatts(zone string, last, current uint64, seconds float64) float64 {
	if current < last {
		// Nur einen Übergang am Zählerende als Überlauf behandeln. Ein
		// Reset mitten im Bereich würde sonst eine Leistungsspitze erzeugen.
		limit, err := strconv.ParseUint(readTrim(filepath.Join(zone, "max_energy_range_uj")), 10, 64)
		if err != nil || last > limit || last < limit-limit/10 || current > limit/10 {
			return 0
		}
		current += limit - last
		last = 0
	}
	watts := float64(current-last) / 1e6 / seconds
	if watts > 10000 {
		return 0
	}
	return watts
}
