package system

import (
	"math"
	"path/filepath"
	"strconv"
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
