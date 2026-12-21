// Package layout berechnet Pool-Layouts (ARCHITECTURE.md §8.1) und die
// Empfehlung für eine Plattenauswahl (§8.2). Reine Rechnung: keine Befehle,
// keine Prüfung, ob Platten frei sind (das machen disks und plans).
package layout

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"oraos/internal/sysexec"
)

// Kind ist die Art des Pools, wie sie die Oberfläche anbietet.
type Kind string

const (
	Single Kind = "single" // eine Platte, keine Ausfallsicherheit
	Mirror Kind = "mirror" // alle Platten spiegeln dasselbe
	RaidZ1 Kind = "raidz1" // eine Platte darf ausfallen
	RaidZ2 Kind = "raidz2" // zwei Platten dürfen ausfallen
	Pairs  Kind = "pairs"  // mehrere 2er-Spiegel
)

// Kinds sind alle Arten in der Reihenfolge der Oberfläche.
var Kinds = []Kind{Single, Mirror, RaidZ1, RaidZ2, Pairs}

// Title ist der Name für die Oberfläche.
func (k Kind) Title() string {
	switch k {
	case Single:
		return "Einzelne Platte"
	case Mirror:
		return "Spiegel (RAID 1)"
	case RaidZ1:
		return "RAID 5 (raidz1)"
	case RaidZ2:
		return "RAID 6 (raidz2)"
	case Pairs:
		return "Spiegel-Paare (RAID 10)"
	}
	return string(k)
}

// Größen (dezimal, wie auf den Platten aufgedruckt).
const (
	GB = 1_000_000_000
	TB = 1_000_000_000_000
	// BigDisk: Ab dieser Größe dauert eine Wiederherstellung lange (§8.2).
	BigDisk = 8 * TB
	// sizeFuzz ist die Differenz, ab der zpool create bei verschieden großen
	// Platten einer Gruppe -f verlangt (ZPOOL_FUZZ in OpenZFS).
	sizeFuzz = 16 << 20
	// maxDisks begrenzt die Auswahl (Paare: höchstens 64 Gruppen).
	maxDisks = 128
)

// Disk ist eine Platte, wie das Layout sie braucht.
type Disk struct {
	ByID      string
	SizeBytes uint64
	SSD       bool
}

// Layout ist ein fertig berechneter Pool-Aufbau.
type Layout struct {
	Kind  Kind           `json:"kind"`
	Title string         `json:"title"`
	Vdevs []sysexec.Vdev `json:"vdevs"`
	// DiskCount: Platten im Pool (ohne Unused).
	DiskCount int `json:"diskCount"`
	// UsableBytes ist der nutzbare Platz nach Abzug (eher abgerundet).
	UsableBytes uint64 `json:"usableBytes"`
	UsableText  string `json:"usableText"`
	// FaultTolerance: so viele Platten dürfen sicher gleichzeitig ausfallen.
	FaultTolerance int    `json:"faultTolerance"`
	ToleranceText  string `json:"toleranceText"`
	Autotrim       bool   `json:"autotrim"`
	// MixedSizes: Eine Gruppe enthält verschieden große Platten
	// (zpool create braucht dann -f).
	MixedSizes bool     `json:"mixedSizes"`
	Warnings   []string `json:"warnings,omitempty"`
	Hints      []string `json:"hints,omitempty"`
	// Unused sind gewählte Platten, die die Empfehlung frei lässt.
	Unused []string `json:"unused,omitempty"`
	// Reason erklärt, warum dieses Layout empfohlen wird (nur Recommend).
	Reason string `json:"reason,omitempty"`
}

// Disks liefert alle Platten des Layouts in Befehlsreihenfolge.
func (l *Layout) Disks() []sysexec.ByID {
	var out []sysexec.ByID
	for _, v := range l.Vdevs {
		out = append(out, v.Disks...)
	}
	return out
}

// ErrInvalid kennzeichnet ungültige Eingaben; die Meldung ist für Nutzer.
var ErrInvalid = errors.New("ungültiges Layout")

type layoutError struct{ msg string }

func (e *layoutError) Error() string        { return e.msg }
func (e *layoutError) Is(target error) bool { return target == ErrInvalid }

func invalid(format string, a ...any) error { return &layoutError{fmt.Sprintf(format, a...)} }

// prepare prüft die Auswahl und sortiert sie stabil nach by-id-Pfad.
func prepare(in []Disk) ([]Disk, error) {
	if len(in) == 0 {
		return nil, invalid("Keine Platte gewählt.")
	}
	if len(in) > maxDisks {
		return nil, invalid("Höchstens %d Platten auf einmal.", maxDisks)
	}
	ds := slices.Clone(in)
	seen := map[string]bool{}
	for _, d := range ds {
		if _, err := sysexec.ParseByID(d.ByID); err != nil {
			return nil, invalid("Ungültiger Plattenpfad: %s", d.ByID)
		}
		if seen[d.ByID] {
			return nil, invalid("Platte %s ist doppelt gewählt.", d.ByID)
		}
		seen[d.ByID] = true
		if d.SizeBytes == 0 {
			return nil, invalid("Größe von %s ist unbekannt.", d.ByID)
		}
	}
	slices.SortFunc(ds, func(a, b Disk) int { return cmp.Compare(a.ByID, b.ByID) })
	return ds, nil
}

// bySizeDesc sortiert nach Größe absteigend, bei Gleichstand nach Pfad.
func bySizeDesc(ds []Disk) {
	slices.SortStableFunc(ds, func(a, b Disk) int {
		if c := cmp.Compare(b.SizeBytes, a.SizeBytes); c != 0 {
			return c
		}
		return cmp.Compare(a.ByID, b.ByID)
	})
}

// SameSize meldet, ob die Platten „gleich groß“ sind: die größte ist
// höchstens 5 % größer als die kleinste (§8.2).
func SameSize(ds []Disk) bool {
	if len(ds) == 0 {
		return true
	}
	lo, hi := minMax(ds)
	// hi ≤ 1,05·lo, ohne Überlauf gerechnet.
	return hi-lo <= lo/20
}

func minMax(ds []Disk) (lo, hi uint64) {
	lo, hi = ds[0].SizeBytes, ds[0].SizeBytes
	for _, d := range ds[1:] {
		lo = min(lo, d.SizeBytes)
		hi = max(hi, d.SizeBytes)
	}
	return lo, hi
}

func minDisks(k Kind) int {
	switch k {
	case Single:
		return 1
	case Mirror:
		return 2
	case RaidZ1:
		return 3
	case RaidZ2, Pairs:
		return 4
	}
	return 0
}

// Build baut ein Layout der gewünschten Art aus genau diesen Platten.
func Build(kind Kind, in []Disk) (*Layout, error) {
	ds, err := prepare(in)
	if err != nil {
		return nil, err
	}
	n := len(ds)
	need := minDisks(kind)
	if need == 0 {
		return nil, invalid("Unbekannte Pool-Art %q.", kind)
	}
	if n < need {
		return nil, invalid("%s braucht mindestens %d Platten.", kind.Title(), need)
	}
	ids := func(list []Disk) []sysexec.ByID {
		out := make([]sysexec.ByID, len(list))
		for i, d := range list {
			out[i] = sysexec.ByID(d.ByID)
		}
		return out
	}
	var groups [][]Disk
	switch kind {
	case Single:
		if n != 1 {
			return nil, invalid("Für eine einzelne Platte bitte genau eine Platte wählen.")
		}
		groups = [][]Disk{ds}
	case Mirror, RaidZ1, RaidZ2:
		if n > sysexec.MaxDisksPerVdev {
			return nil, invalid("%s: höchstens %d Platten.", kind.Title(), sysexec.MaxDisksPerVdev)
		}
		groups = [][]Disk{ds}
	case Pairs:
		if n%2 != 0 {
			return nil, invalid("Spiegel-Paare brauchen eine gerade Anzahl Platten.")
		}
		bySizeDesc(ds)
		for i := 0; i < n; i += 2 {
			groups = append(groups, ds[i:i+2])
		}
	}
	vk := map[Kind]sysexec.VdevKind{
		Single: sysexec.VdevSingle, Mirror: sysexec.VdevMirror, Pairs: sysexec.VdevMirror,
		RaidZ1: sysexec.VdevRaidZ1, RaidZ2: sysexec.VdevRaidZ2,
	}[kind]

	l := &Layout{Kind: kind, Title: kind.Title(), DiskCount: n, Autotrim: true}
	var raw uint64
	mixedSSD := false
	for _, g := range groups {
		l.Vdevs = append(l.Vdevs, sysexec.Vdev{Kind: vk, Disks: ids(g)})
		lo, hi := minMax(g)
		if hi-lo > sizeFuzz {
			l.MixedSizes = true
		}
		raw += lo * uint64(dataDisks(kind, len(g)))
	}
	for _, d := range ds {
		if !d.SSD {
			l.Autotrim = false
		}
		if d.SSD != ds[0].SSD {
			mixedSSD = true
		}
	}
	l.UsableBytes = raw / 100 * uint64(100-overheadPct(kind))
	l.UsableText = Approx(l.UsableBytes)
	l.FaultTolerance, l.ToleranceText = tolerance(kind, n)

	lo, _ := minMax(ds)
	switch kind {
	case Single:
		l.Warnings = append(l.Warnings, "Keine Ausfallsicherheit: Fällt diese Platte aus, sind alle Daten des Pools verloren. Wichtige Daten zusätzlich sichern.")
	case Mirror:
		if !SameSize(ds) {
			l.Hints = append(l.Hints, "Die Platten sind verschieden groß. Ein Spiegel nutzt nur den Platz der kleinsten Platte.")
		}
	case RaidZ1, RaidZ2:
		if !SameSize(ds) {
			l.Hints = append(l.Hints, "Die Platten sind verschieden groß. RAID 5/6 zählt jede Platte nur so groß wie die kleinste.")
		}
		if kind == RaidZ1 && lo > BigDisk {
			l.Hints = append(l.Hints, "Bei so großen Platten dauert die Wiederherstellung nach einem Ausfall lange. Fällt in dieser Zeit eine zweite Platte aus, sind die Daten verloren.")
			if n >= 4 {
				l.Hints = append(l.Hints, "RAID 6 (zwei Platten dürfen ausfallen) ist hier sicherer.")
			}
		}
	case Pairs:
		for _, g := range groups {
			if !SameSize(g) {
				l.Hints = append(l.Hints, "Einige Paare sind verschieden groß. Jedes Paar nutzt nur den Platz seiner kleineren Platte.")
				break
			}
		}
	}
	if mixedSSD {
		l.Hints = append(l.Hints, "SSDs und Festplatten gemischt: Der Pool ist nur so schnell wie die langsamste Platte.")
	}
	return l, nil
}

// dataDisks: Platten je Gruppe, die Nutzdaten tragen.
func dataDisks(k Kind, n int) int {
	switch k {
	case RaidZ1:
		return n - 1
	case RaidZ2:
		return n - 2
	}
	return 1
}

// overheadPct: Abzug für Metadaten und Reserve (§8.1: 3–5 %, eher abrunden).
func overheadPct(k Kind) int {
	if k == RaidZ1 || k == RaidZ2 {
		return 5
	}
	return 4
}

func tolerance(k Kind, n int) (int, string) {
	switch k {
	case Single:
		return 0, "Keine Ausfallsicherheit."
	case Mirror:
		if n == 2 {
			return 1, "Eine der beiden Platten darf ausfallen."
		}
		return n - 1, fmt.Sprintf("Bis zu %d von %d Platten dürfen ausfallen.", n-1, n)
	case RaidZ1:
		return 1, "Eine Platte darf ausfallen."
	case RaidZ2:
		return 2, "Zwei Platten dürfen gleichzeitig ausfallen."
	case Pairs:
		return 1, "Je Paar darf eine Platte ausfallen."
	}
	return 0, ""
}

// Options baut alle Arten, die mit genau dieser Auswahl möglich sind.
func Options(in []Disk) ([]*Layout, error) {
	if _, err := prepare(in); err != nil {
		return nil, err
	}
	var out []*Layout
	for _, k := range Kinds {
		if l, err := Build(k, in); err == nil {
			out = append(out, l)
		}
	}
	return out, nil
}

// Recommend wählt das Layout nach der Tabelle in ARCHITECTURE.md §8.2.
// Bei verschieden großen Platten kann es eine Platte frei lassen (Unused).
func Recommend(in []Disk) (*Layout, error) {
	ds, err := prepare(in)
	if err != nil {
		return nil, err
	}
	n := len(ds)
	same := SameSize(ds)
	lo, _ := minMax(ds)
	big := lo > BigDisk

	var l *Layout
	var why string
	switch {
	case n == 1:
		l, err = Build(Single, ds)
		why = "Mit einer Platte ist nur ein Pool ohne Ausfallsicherheit möglich."
	case n == 2:
		l, err = Build(Mirror, ds)
		why = "Zwei Platten: Ein Spiegel schützt vor dem Ausfall einer Platte."
	case n == 3 && same:
		l, err = Build(RaidZ1, ds)
		why = "Drei gleich große Platten: RAID 5 bietet viel Platz, eine Platte darf ausfallen."
	case n == 3:
		var used, left []Disk
		used, left = choosePairs(ds)
		l, err = Build(Mirror, used)
		why = "Verschieden große Platten: Ein Spiegel aus den zwei passendsten Platten verschenkt am wenigsten Platz."
		if err == nil {
			setUnused(l, left)
		}
	case same && n <= 5 && !big:
		l, err = Build(RaidZ1, ds)
		why = "Gleich große Platten: RAID 5 bietet viel Platz, eine Platte darf ausfallen."
	case same && n <= sysexec.MaxDisksPerVdev:
		l, err = Build(RaidZ2, ds)
		if n <= 5 {
			why = "Große Platten: RAID 6 übersteht auch einen zweiten Ausfall während der langen Wiederherstellung."
		} else {
			why = "Viele gleich große Platten: RAID 6 erlaubt den Ausfall von zwei Platten."
		}
	default:
		used, left := choosePairs(ds)
		l, err = Build(Pairs, used)
		why = "Verschieden große Platten: Spiegel-Paare aus ähnlich großen Platten nutzen den Platz am besten."
		if err == nil {
			setUnused(l, left)
		}
	}
	if err != nil {
		return nil, err
	}
	l.Reason = why
	return l, nil
}

func setUnused(l *Layout, left []Disk) {
	for _, d := range left {
		l.Unused = append(l.Unused, d.ByID)
		l.Hints = append(l.Hints, fmt.Sprintf("Eine Platte (%s, %s) bleibt frei und kann später anders genutzt werden.", d.ByID, Size(d.SizeBytes)))
	}
}

// choosePairs ordnet nach Größe, paart Nachbarn und lässt bei ungerader
// Anzahl genau die Platte frei, bei der am meisten Platz nutzbar bleibt
// (bei Gleichstand: am wenigsten Verschnitt, dann die kleinere Platte).
func choosePairs(in []Disk) (used, left []Disk) {
	ds := slices.Clone(in)
	bySizeDesc(ds)
	if len(ds)%2 == 0 {
		return ds, nil
	}
	best := -1
	var bestUsable, bestWaste uint64
	for r := range ds {
		rest := slices.Delete(slices.Clone(ds), r, r+1)
		var usable, waste uint64
		for i := 0; i+1 < len(rest); i += 2 {
			usable += rest[i+1].SizeBytes
			waste += rest[i].SizeBytes - rest[i+1].SizeBytes
		}
		better := best < 0 || usable > bestUsable ||
			usable == bestUsable && waste < bestWaste ||
			usable == bestUsable && waste == bestWaste // spätere = kleinere Platte
		if better {
			best, bestUsable, bestWaste = r, usable, waste
		}
	}
	left = []Disk{ds[best]}
	used = slices.Delete(ds, best, best+1)
	return used, left
}

// Size zeigt eine Größe kurz und abgerundet („4,0 TB“, „500 GB“).
func Size(b uint64) string {
	switch {
	case b >= TB:
		tenth := b / (TB / 10)
		return fmt.Sprintf("%d,%d TB", tenth/10, tenth%10)
	case b >= GB:
		return fmt.Sprintf("%d GB", b/GB)
	default:
		return fmt.Sprintf("%d MB", b/1_000_000)
	}
}

// Approx ist Size mit „ca.“ (§8.1).
func Approx(b uint64) string { return "ca. " + Size(b) }
