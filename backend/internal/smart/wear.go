package smart

import "strings"

// lifeAttributes sind die SATA-Attribute, deren Normwert die verbleibende
// Lebensdauer einer SSD in Prozent angibt. Erkannt wird der Name, nicht die
// Nummer: Dieselbe Nummer bedeutet je nach Hersteller etwas anderes.
var lifeAttributes = []string{
	"SSD_Life_Left", "Percent_Lifetime_Remain", "Media_Wearout_Indicator", "Wear_Leveling_Count",
}

// maxSectors: Größere Rohwerte sind keine Zähler, sondern vom Hersteller
// zusammengesetzte Felder.
const maxSectors = 1 << 32

// Wear liefert die verbrauchte Lebensdauer in Prozent. NVMe-SSDs dürfen dabei
// über 100 melden. false heißt: Das Laufwerk macht dazu keine glaubhafte Angabe.
func (r *Report) Wear() (int, bool) {
	if r == nil {
		return 0, false
	}
	if r.PercentageUsed != nil {
		return max(*r.PercentageUsed, 0), true
	}
	if r.RotationRPM != nil && *r.RotationRPM > 0 {
		return 0, false
	}
	for _, name := range lifeAttributes {
		for _, a := range r.Attributes {
			// 0 melden Laufwerke, die den Wert nicht pflegen.
			if strings.EqualFold(a.Name, name) && a.Value >= 1 && a.Value <= 100 {
				return 100 - a.Value, true
			}
		}
	}
	return 0, false
}

// BadSectors zählt ersetzte und nicht lesbare Sektoren (Attribute 5, 197, 198).
// 197 und 198 beschreiben meist dieselben Sektoren und zählen deshalb nur einmal.
func (r *Report) BadSectors() (uint64, bool) {
	if r == nil {
		return 0, false
	}
	var replaced, unreadable uint64
	known := false
	for _, a := range r.Attributes {
		if a.Raw >= maxSectors {
			continue
		}
		switch a.ID {
		case 5:
			replaced, known = a.Raw, true
		case 197, 198:
			unreadable, known = max(unreadable, a.Raw), true
		}
	}
	return replaced + unreadable, known
}
