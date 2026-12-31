package system

import (
	"bufio"
	"bytes"
	"math"
	"os"
	"strconv"
	"strings"
)

// meminfo liest die vier benötigten RAM- und Swap-Werte in Byte.
// Ein fehlender Wert bleibt von einer gemessenen Null unterscheidbar.
func (s *Service) meminfo() map[string]uint64 {
	out := make(map[string]uint64, 4)
	f, err := os.Open(s.proc("meminfo"))
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024), bufio.MaxScanTokenSize)
	for sc.Scan() {
		key, value, ok := bytes.Cut(sc.Bytes(), []byte(":"))
		if !ok {
			continue
		}
		switch string(key) {
		case "MemTotal", "MemAvailable", "SwapFree", "SwapTotal":
		default:
			continue
		}
		fields := bytes.Fields(value)
		if len(fields) != 1 && (len(fields) != 2 || string(fields[1]) != "kB") {
			continue
		}
		n, err := strconv.ParseUint(string(fields[0]), 10, 64)
		if err != nil {
			continue
		}
		if len(fields) == 2 {
			if n > math.MaxUint64/1024 {
				continue
			}
			n *= 1024
		}
		out[string(key)] = n
		if len(out) == 4 {
			break
		}
	}
	return out
}

type arcStats struct {
	size, minimum, maximum uint64
	hits, misses           uint64
	countersValid          bool
}

// Die Trefferquote beschreibt nur das letzte Messintervall. Nach einem
// Modulneustart oder bei fehlenden Werten erst wieder eine Basis abwarten.
func (a arcStats) hitPercent(prev arcStats) *float64 {
	if !a.countersValid || !prev.countersValid || a.hits < prev.hits || a.misses < prev.misses {
		return nil
	}
	hits, misses := float64(a.hits-prev.hits), float64(a.misses-prev.misses)
	if hits+misses == 0 {
		return nil
	}
	return new(math.Round(1000*hits/(hits+misses)) / 10)
}

func (s *Service) arc() arcStats {
	f, err := os.Open(s.proc("spl/kstat/zfs/arcstats"))
	if err != nil {
		return arcStats{}
	}
	defer f.Close()
	var a arcStats
	var haveHits, haveMisses bool
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 2048), bufio.MaxScanTokenSize)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		end := bytes.IndexAny(line, " \t")
		if end < 0 {
			continue
		}
		value := line[end:]
		switch string(line[:end]) {
		case "size":
			a.size, _ = arcCounter(value)
		case "c_min":
			a.minimum, _ = arcCounter(value)
		case "c_max":
			a.maximum, _ = arcCounter(value)
		case "hits":
			a.hits, haveHits = arcCounter(value)
		case "misses":
			a.misses, haveMisses = arcCounter(value)
		default:
			continue
		}
		if haveHits && haveMisses && a.size > 0 && a.minimum > 0 && a.maximum > 0 {
			break
		}
	}
	if sc.Err() != nil {
		return arcStats{}
	}
	a.countersValid = haveHits && haveMisses
	return a
}

// Nach dem Namen folgen in arcstats genau der Typ und der Zählerwert.
func arcCounter(value []byte) (uint64, bool) {
	fields := bytes.Fields(value)
	if len(fields) != 2 {
		return 0, false
	}
	n, err := strconv.ParseUint(string(fields[1]), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// Nur bei der Kapazitäts- und Sparmodusprüfung, nicht im Sekundentakt.
// PSI "full" bedeutet, dass zeitweise alle aktiven Prozesse gleichzeitig
// auf Speicher warten mussten. Ohne PSI gilt die bisherige ARC-Schätzung.
func (s *Service) memoryStalled() bool {
	for line := range strings.Lines(readTrim(s.proc("pressure/memory"))) {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "full" {
			continue
		}
		for _, field := range fields[1:] {
			if v, ok := strings.CutPrefix(field, "avg10="); ok {
				avg, err := strconv.ParseFloat(v, 64)
				return err == nil && avg > 0 && avg <= 100
			}
		}
	}
	return false
}
