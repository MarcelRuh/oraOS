package smart

import "testing"

func TestWear(t *testing.T) {
	life := func(name string, value int) []Attribute { return []Attribute{{ID: 231, Name: name, Value: value}} }
	for name, c := range map[string]struct {
		r    *Report
		want int
		ok   bool
	}{
		"kein Bericht":         {nil, 0, false},
		"NVMe":                 {&Report{PercentageUsed: new(17)}, 17, true},
		"NVMe über 100":        {&Report{PercentageUsed: new(120)}, 120, true},
		"SATA-SSD":             {&Report{RotationRPM: new(0), Attributes: life("SSD_Life_Left", 88)}, 12, true},
		"verbraucht":           {&Report{Attributes: life("Media_Wearout_Indicator", 1)}, 99, true},
		"ungepflegter Wert":    {&Report{Attributes: life("Wear_Leveling_Count", 0)}, 0, false},
		"unglaubhafter Wert":   {&Report{Attributes: life("Wear_Leveling_Count", 200)}, 0, false},
		"Festplatte":           {&Report{RotationRPM: new(7200), Attributes: life("SSD_Life_Left", 50)}, 0, false},
		"unbekanntes Attribut": {&Report{Attributes: life("Temperature_Celsius", 60)}, 0, false},
	} {
		if got, ok := c.r.Wear(); got != c.want || ok != c.ok {
			t.Errorf("%s: %d, %v; erwartet %d, %v", name, got, ok, c.want, c.ok)
		}
	}
}

func TestBadSectors(t *testing.T) {
	r := &Report{Attributes: []Attribute{{ID: 5, Raw: 8}, {ID: 197, Raw: 3}, {ID: 198, Raw: 2}, {ID: 9, Raw: 4000}}}
	if n, ok := r.BadSectors(); n != 11 || !ok {
		t.Fatalf("BadSectors = %d, %v", n, ok)
	}
	if n, ok := (&Report{Attributes: []Attribute{{ID: 5, Raw: 1 << 40}}}).BadSectors(); n != 0 || ok {
		t.Fatalf("zusammengesetzter Rohwert = %d, %v", n, ok)
	}
	if _, ok := (*Report)(nil).BadSectors(); ok {
		t.Fatal("ohne Bericht darf es keine Angabe geben")
	}
}
