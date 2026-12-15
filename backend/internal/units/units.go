// Package units formatiert Größen so, wie sie auf der Packung stehen
// (Dezimal-Einheiten, deutsches Komma).
package units

import (
	"strconv"
	"strings"
)

var suffixes = []string{"B", "KB", "MB", "GB", "TB", "PB", "EB"}

// Bytes formatiert b dezimal mit höchstens einer Nachkommastelle, z. B.
// 1_800_000_000_000 → "1,8 TB", 500_107_862_016 → "500 GB".
// Es wird abgerundet, damit nie mehr Platz versprochen wird als da ist.
func Bytes(b uint64) string {
	if b < 1000 {
		return strconv.FormatUint(b, 10) + " B"
	}
	i := 0
	div := uint64(1)
	for b/div >= 1000 && i < len(suffixes)-1 {
		div *= 1000
		i++
	}
	whole := b / div
	tenth := (b % div) * 10 / div
	s := strconv.FormatUint(whole, 10)
	if whole < 100 && tenth > 0 {
		s += "," + strconv.FormatUint(tenth, 10)
	}
	return s + " " + suffixes[i]
}

// ApproxBytes ist wie Bytes, aber mit „ca.“ davor.
func ApproxBytes(b uint64) string {
	return "ca. " + Bytes(b)
}

// Quote setzt deutsche Anführungszeichen ‚…‘ um einen Namen.
func Quote(s string) string {
	return "‚" + strings.TrimSpace(s) + "‘"
}
