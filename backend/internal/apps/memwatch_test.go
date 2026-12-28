package apps

import (
	"testing"
	"time"
)

func TestMemoryGrowth(t *testing.T) {
	const mib = 1 << 20
	run := func(value func(i int) int64, identity func(i int) string) (notices []memNotice, w *memWatch) {
		w = &memWatch{}
		at := time.Unix(1_700_000_000, 0)
		for i := range 90 {
			m := value(i)
			snap := usageSnapshot{"a": {runningIDs: []string{identity(i)}}}
			u := snap["a"]
			u.mem = &m
			snap["a"] = u
			notices = append(notices, w.feed(at, snap)...)
			// Zwischenmessungen der Oberfläche zählen nicht.
			notices = append(notices, w.feed(at.Add(5*time.Second), snap)...)
			at = at.Add(memInterval)
		}
		return notices, w
	}
	same := func(int) string { return "c1" }
	for name, tc := range map[string]struct {
		value    func(i int) int64
		identity func(i int) string
		want     bool
	}{
		"gleichmäßig":        {func(int) int64 { return 800 * mib }, same, false},
		"Leck":               {func(i int) int64 { return int64(400+20*i) * mib }, same, true},
		"einmaliger Sprung":  {func(i int) int64 { return map[bool]int64{true: 400, false: 1200}[i < 40] * mib }, same, false},
		"Sägezahn":           {func(i int) int64 { return int64(400+(i%8)*80) * mib }, same, false},
		"klein":              {func(i int) int64 { return int64(20+i) * mib }, same, false},
		"ständig neu":        {func(i int) int64 { return int64(400+20*i) * mib }, func(i int) string { return string(rune('a' + i/12)) }, false},
		"Aufwärmen am Start": {func(i int) int64 { return int64(min(1000, 200+130*i)) * mib }, same, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, w := run(tc.value, tc.identity)
			if (len(got) > 0) != tc.want || (w.growth("a") != nil) != tc.want {
				t.Fatalf("Meldungen %+v, Anstieg %+v", got, w.growth("a"))
			}
			if g := w.growth("a"); tc.want && (g.Samples != memSamples || g.PeakBytes != 2180*mib || g.BytesPerHour != 240*mib) {
				t.Fatal(g)
			}
			if len(got) > 3 {
				t.Fatalf("zu viele Meldungen: %d", len(got))
			}
			if n := len(w.apps["a"].bytes); n > memSamples {
				t.Fatalf("%d Werte behalten", n)
			}
		})
	}
}
