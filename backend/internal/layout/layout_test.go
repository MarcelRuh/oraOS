package layout

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"oraos/internal/sysexec"
)

// disk erzeugt eine Testplatte: Größe in GB (dezimal).
func disk(name string, gb uint64) Disk {
	return Disk{ByID: "/dev/disk/by-id/ata-" + name, SizeBytes: gb * GB}
}

func ssd(name string, gb uint64) Disk {
	d := disk(name, gb)
	d.SSD = true
	return d
}

func names(ids []sysexec.ByID) string {
	var s []string
	for _, id := range ids {
		s = append(s, strings.TrimPrefix(string(id), "/dev/disk/by-id/ata-"))
	}
	return strings.Join(s, ",")
}

func shape(l *Layout) string {
	var parts []string
	for _, v := range l.Vdevs {
		parts = append(parts, string(v.Kind)+"("+names(v.Disks)+")")
	}
	return strings.Join(parts, " ")
}

func TestSameSize(t *testing.T) {
	cases := []struct {
		ds   []Disk
		want bool
	}{
		{nil, true},
		{[]Disk{disk("a", 4000)}, true},
		{[]Disk{disk("a", 4000), disk("b", 4200)}, true},  // genau 5 %
		{[]Disk{disk("a", 4000), disk("b", 4201)}, false}, // knapp darüber
		{[]Disk{disk("a", 4000), disk("b", 2000)}, false},
	}
	for i, c := range cases {
		if got := SameSize(c.ds); got != c.want {
			t.Errorf("%d: SameSize = %v, want %v", i, got, c.want)
		}
	}
}

func TestBuild(t *testing.T) {
	cases := []struct {
		kind      Kind
		ds        []Disk
		shape     string
		usableGB  uint64 // vor Rundung: roh × (100−Abzug)/100
		tolerance int
	}{
		{Single, []Disk{disk("a", 4000)}, "single(a)", 3840, 0},
		{Mirror, []Disk{disk("b", 4000), disk("a", 4000)}, "mirror(a,b)", 3840, 1},
		{Mirror, []Disk{disk("a", 4000), disk("b", 2000), disk("c", 4000)}, "mirror(a,b,c)", 1920, 2},
		{RaidZ1, []Disk{disk("a", 4000), disk("b", 4000), disk("c", 4000)}, "raidz1(a,b,c)", 7600, 1},
		{RaidZ2, []Disk{disk("a", 4000), disk("b", 4000), disk("c", 4000), disk("d", 4000)}, "raidz2(a,b,c,d)", 7600, 2},
		{Pairs, []Disk{disk("a", 2000), disk("b", 4000), disk("c", 2000), disk("d", 4000)}, "mirror(b,d) mirror(a,c)", 5760, 1},
	}
	for _, c := range cases {
		l, err := Build(c.kind, c.ds)
		if err != nil {
			t.Fatalf("%s: %v", c.kind, err)
		}
		if got := shape(l); got != c.shape {
			t.Errorf("%s: shape %s, want %s", c.kind, got, c.shape)
		}
		if l.UsableBytes != c.usableGB*GB {
			t.Errorf("%s: usable %d, want %d GB", c.kind, l.UsableBytes, c.usableGB)
		}
		if l.FaultTolerance != c.tolerance || l.ToleranceText == "" {
			t.Errorf("%s: tolerance %d %q", c.kind, l.FaultTolerance, l.ToleranceText)
		}
		if l.DiskCount != len(c.ds) || len(l.Disks()) != len(c.ds) {
			t.Errorf("%s: DiskCount %d", c.kind, l.DiskCount)
		}
		if l.Title == "" || l.Autotrim {
			t.Errorf("%s: Title %q Autotrim %v", c.kind, l.Title, l.Autotrim)
		}
		// Jede Gruppe muss sysexec gefallen.
		if _, err := sysexec.ZpoolCreate("tank", l.Vdevs, sysexec.CreateOptions{}); err != nil {
			t.Errorf("%s: ZpoolCreate: %v", c.kind, err)
		}
	}
}

func TestBuildHints(t *testing.T) {
	l, _ := Build(Single, []Disk{disk("a", 4000)})
	if len(l.Warnings) != 1 || !strings.Contains(l.Warnings[0], "Keine Ausfallsicherheit") {
		t.Errorf("single: Warnings %v", l.Warnings)
	}

	l, _ = Build(Mirror, []Disk{disk("a", 4000), disk("b", 2000)})
	if !l.MixedSizes || len(l.Hints) != 1 || !strings.Contains(l.Hints[0], "kleinsten") {
		t.Errorf("mirror ungleich: %v %v", l.MixedSizes, l.Hints)
	}
	l, _ = Build(Mirror, []Disk{disk("a", 4000), disk("b", 4000)})
	if l.MixedSizes || len(l.Hints) != 0 {
		t.Errorf("mirror gleich: %v %v", l.MixedSizes, l.Hints)
	}
	// gleich groß im Sinne von §8.2 (≤5 %), aber für ZFS verschieden: -f nötig
	l, _ = Build(Mirror, []Disk{disk("a", 4000), disk("b", 4100)})
	if !l.MixedSizes || len(l.Hints) != 0 {
		t.Errorf("mirror fast gleich: %v %v", l.MixedSizes, l.Hints)
	}

	big := []Disk{disk("a", 10000), disk("b", 10000), disk("c", 10000)}
	l, _ = Build(RaidZ1, big)
	if len(l.Hints) != 1 || !strings.Contains(l.Hints[0], "Wiederherstellung") {
		t.Errorf("raidz1 groß: %v", l.Hints)
	}
	l, _ = Build(RaidZ1, append(big, disk("d", 10000)))
	if len(l.Hints) != 2 || !strings.Contains(l.Hints[1], "RAIDZ2") {
		t.Errorf("raidz1 groß 4: %v", l.Hints)
	}
	l, _ = Build(RaidZ2, []Disk{disk("a", 4000), disk("b", 4000), disk("c", 4000), disk("d", 2000)})
	if len(l.Hints) != 1 || !strings.Contains(l.Hints[0], "kleinste") {
		t.Errorf("raidz2 ungleich: %v", l.Hints)
	}
	l, _ = Build(Pairs, []Disk{disk("a", 4000), disk("b", 3000), disk("c", 2000), disk("d", 1000)})
	if len(l.Hints) != 1 || !strings.Contains(l.Hints[0], "Paare") {
		t.Errorf("pairs ungleich: %v", l.Hints)
	}

	l, _ = Build(Mirror, []Disk{ssd("a", 1000), ssd("b", 1000)})
	if !l.Autotrim || len(l.Hints) != 0 {
		t.Errorf("ssd: Autotrim %v %v", l.Autotrim, l.Hints)
	}
	l, _ = Build(Mirror, []Disk{ssd("a", 1000), disk("b", 1000)})
	if l.Autotrim || len(l.Hints) != 1 || !strings.Contains(l.Hints[0], "gemischt") {
		t.Errorf("gemischt: Autotrim %v %v", l.Autotrim, l.Hints)
	}
}

func TestBuildErrors(t *testing.T) {
	a, b, c := disk("a", 4000), disk("b", 4000), disk("c", 4000)
	cases := []struct {
		name string
		kind Kind
		ds   []Disk
	}{
		{"leer", Mirror, nil},
		{"unbekannt", "draid", []Disk{a, b, c}},
		{"single mit 2", Single, []Disk{a, b}},
		{"mirror mit 1", Mirror, []Disk{a}},
		{"raidz1 mit 2", RaidZ1, []Disk{a, b}},
		{"raidz2 mit 3", RaidZ2, []Disk{a, b, c}},
		{"pairs mit 3", Pairs, []Disk{a, b, c}},
		{"pairs ungerade", Pairs, []Disk{a, b, c, disk("d", 1), disk("e", 1)}},
		{"doppelt", Mirror, []Disk{a, a}},
		{"partition", Mirror, []Disk{a, {ByID: b.ByID + "-part1", SizeBytes: 1}}},
		{"kernelname", Mirror, []Disk{a, {ByID: "/dev/sdb", SizeBytes: 1}}},
		{"größe 0", Mirror, []Disk{a, {ByID: b.ByID}}},
	}
	for _, x := range cases {
		if _, err := Build(x.kind, x.ds); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", x.name, err)
		}
	}
	var wide []Disk
	for i := range sysexec.MaxDisksPerVdev + 1 {
		wide = append(wide, disk(fmt.Sprintf("w%02d", i), 1000))
	}
	if _, err := Build(RaidZ2, wide); !errors.Is(err, ErrInvalid) {
		t.Errorf("zu breit: %v", err)
	}
	if _, err := Build(Pairs, wide[:24]); err != nil {
		t.Errorf("24 als Paare: %v", err)
	}
	var many []Disk
	for i := range maxDisks + 1 {
		many = append(many, disk(fmt.Sprintf("m%03d", i), 1000))
	}
	if _, err := Recommend(many); !errors.Is(err, ErrInvalid) {
		t.Errorf("zu viele: %v", err)
	}
	if _, err := Options(nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("Options leer: %v", err)
	}
}

// TestRecommend prüft die Tabelle aus ARCHITECTURE.md §8.2 Zeile für Zeile.
func TestRecommend(t *testing.T) {
	eq := func(n int, gb uint64) []Disk {
		var ds []Disk
		for i := range n {
			ds = append(ds, disk(string(rune('a'+i)), gb))
		}
		return ds
	}
	cases := []struct {
		name   string
		ds     []Disk
		kind   Kind
		shape  string
		unused string
		hint   string // Teilstring, der in Warnings/Hints vorkommen muss
	}{
		{"1", eq(1, 4000), Single, "single(a)", "", "Keine Ausfallsicherheit"},
		{"2 gleich", eq(2, 4000), Mirror, "mirror(a,b)", "", ""},
		{"2 groß", eq(2, 12000), Mirror, "mirror(a,b)", "", ""},
		{"2 verschieden", []Disk{disk("a", 4000), disk("b", 1000)}, Mirror, "mirror(a,b)", "", "kleinsten"},
		{"3 gleich", eq(3, 4000), RaidZ1, "raidz1(a,b,c)", "", ""},
		{"3 gleich groß", eq(3, 12000), RaidZ1, "raidz1(a,b,c)", "", "Wiederherstellung"},
		{"3 verschieden", []Disk{disk("a", 1000), disk("b", 4000), disk("c", 4000)}, Mirror, "mirror(b,c)", "a", "bleibt frei"},
		{"3 verschieden, große frei", []Disk{disk("a", 8000), disk("b", 4000), disk("c", 4000)}, Mirror, "mirror(b,c)", "a", "bleibt frei"},
		{"4 gleich", eq(4, 4000), RaidZ1, "raidz1(a,b,c,d)", "", ""},
		{"5 gleich", eq(5, 8000), RaidZ1, "raidz1(a,b,c,d,e)", "", ""}, // genau 8 TB ist nicht > 8 TB
		{"4 gleich groß", eq(4, 10000), RaidZ2, "raidz2(a,b,c,d)", "", ""},
		{"5 gleich groß", eq(5, 10000), RaidZ2, "raidz2(a,b,c,d,e)", "", ""},
		{"4 verschieden", []Disk{disk("a", 2000), disk("b", 4000), disk("c", 2000), disk("d", 4000)}, Pairs, "mirror(b,d) mirror(a,c)", "", ""},
		{"5 verschieden", []Disk{disk("a", 2000), disk("b", 4000), disk("c", 2000), disk("d", 4000), disk("e", 1000)}, Pairs, "mirror(b,d) mirror(a,c)", "e", "bleibt frei"},
		{"6 gleich", eq(6, 4000), RaidZ2, "raidz2(a,b,c,d,e,f)", "", ""},
		{"6 gleich groß", eq(6, 16000), RaidZ2, "raidz2(a,b,c,d,e,f)", "", ""},
		{"6 verschieden", []Disk{disk("a", 1000), disk("b", 2000), disk("c", 3000), disk("d", 4000), disk("e", 5000), disk("f", 6000)}, Pairs, "mirror(f,e) mirror(d,c) mirror(b,a)", "", "Paare"},
		{"7 verschieden", []Disk{disk("a", 1000), disk("b", 1000), disk("c", 3000), disk("d", 3000), disk("e", 6000), disk("f", 6000), disk("g", 5000)}, Pairs, "mirror(e,f) mirror(c,d) mirror(a,b)", "g", "bleibt frei"},
	}
	for _, c := range cases {
		l, err := Recommend(c.ds)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if l.Kind != c.kind || shape(l) != c.shape {
			t.Errorf("%s: %s %s, want %s %s", c.name, l.Kind, shape(l), c.kind, c.shape)
		}
		var unused []string
		for _, u := range l.Unused {
			unused = append(unused, strings.TrimPrefix(u, "/dev/disk/by-id/ata-"))
		}
		if strings.Join(unused, ",") != c.unused {
			t.Errorf("%s: unused %v, want %q", c.name, unused, c.unused)
		}
		all := strings.Join(append(append([]string{}, l.Warnings...), l.Hints...), " | ")
		if c.hint != "" && !strings.Contains(all, c.hint) {
			t.Errorf("%s: Hinweis %q fehlt in %q", c.name, c.hint, all)
		}
		if l.Reason == "" {
			t.Errorf("%s: Reason leer", c.name)
		}
		if l.DiskCount+len(l.Unused) != len(c.ds) {
			t.Errorf("%s: %d + %d Platten != %d", c.name, l.DiskCount, len(l.Unused), len(c.ds))
		}
	}
}

func TestRecommendMany(t *testing.T) {
	var ds []Disk
	for i := range 25 {
		ds = append(ds, disk(fmt.Sprintf("x%02d", i), 4000))
	}
	l, err := Recommend(ds)
	if err != nil {
		t.Fatal(err)
	}
	// Zu breit für eine RAIDZ2-Gruppe: Paare, eine Platte bleibt frei.
	if l.Kind != Pairs || len(l.Vdevs) != 12 || len(l.Unused) != 1 {
		t.Errorf("25 gleich: %s %d Gruppen, unused %v", l.Kind, len(l.Vdevs), l.Unused)
	}
}

func TestOptions(t *testing.T) {
	ds := []Disk{disk("a", 4000), disk("b", 4000), disk("c", 4000), disk("d", 4000)}
	opts, err := Options(ds)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, o := range opts {
		kinds = append(kinds, string(o.Kind))
	}
	if got := strings.Join(kinds, ","); got != "mirror,raidz1,raidz2,pairs" {
		t.Errorf("Options = %s", got)
	}
	opts, _ = Options(ds[:1])
	if len(opts) != 1 || opts[0].Kind != Single {
		t.Errorf("Options(1) = %v", opts)
	}
}

func TestSize(t *testing.T) {
	cases := map[uint64]string{
		4_000_787_030_016: "4,0 TB",
		3_999_999_999_999: "3,9 TB",
		12 * TB:           "12,0 TB",
		500_107_862_016:   "500 GB",
		8 * 1 << 30:       "8 GB",
		512 * 1_000_000:   "512 MB",
	}
	for b, want := range cases {
		if got := Size(b); got != want {
			t.Errorf("Size(%d) = %q, want %q", b, got, want)
		}
	}
	if got := Approx(1536 * GB); got != "ca. 1,5 TB" {
		t.Errorf("Approx = %q", got)
	}
}

func TestKindTitle(t *testing.T) {
	for _, k := range Kinds {
		if k.Title() == string(k) && k != RaidZ1 && k != RaidZ2 {
			t.Errorf("%s ohne Titel", k)
		}
	}
	if Kind("x").Title() != "x" {
		t.Error("unbekannt")
	}
}
