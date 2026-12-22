// Package zfs liest den Zustand von ZFS-Pools und -Datasets aus der
// JSON-Ausgabe von zpool/zfs (OpenZFS ≥ 2.3). Es startet selbst keine
// Prozesse; die Ausgaben kommen über sysexec.
package zfs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Vdev ist ein Knoten im Gerätebaum eines Pools.
type Vdev struct {
	Name           string  `json:"name"`
	Type           string  `json:"type"` // root, mirror, raidz, disk, file, …
	GUID           string  `json:"guid,omitempty"`
	Path           string  `json:"path,omitempty"`
	State          string  `json:"state"`
	ReadErrors     uint64  `json:"readErrors"`
	WriteErrors    uint64  `json:"writeErrors"`
	ChecksumErrors uint64  `json:"checksumErrors"`
	Children       []*Vdev `json:"children,omitempty"`
	// MinDevSize ist die kleinste Gerätegröße in Bytes, die ZFS an dieser
	// Stelle als Ersatz annimmt (rep_dev_size), auch wenn das Gerät fehlt.
	// 0 heißt unbekannt. Nur intern, nicht in der API.
	MinDevSize uint64 `json:"-"`
}

// Pool ist ein importierter Pool aus `zpool status`.
type Pool struct {
	Name       string `json:"name"`
	State      string `json:"state"`
	GUID       string `json:"guid"`
	Status     string `json:"status,omitempty"` // Klartext von ZFS, falls etwas nicht stimmt
	Action     string `json:"action,omitempty"`
	ErrorCount uint64 `json:"errorCount"`
	// Datenträgergruppen nach Klasse.
	Vdevs   []*Vdev `json:"vdevs"`
	Logs    []*Vdev `json:"logs,omitempty"`
	Cache   []*Vdev `json:"cache,omitempty"`
	Spares  []*Vdev `json:"spares,omitempty"`
	Special []*Vdev `json:"special,omitempty"`
	Dedup   []*Vdev `json:"dedup,omitempty"`
	// Scan ist die letzte oder laufende Prüfung bzw. Wiederherstellung.
	Scan *Scan `json:"scan,omitempty"`
}

// Scan beschreibt eine Prüfung (scrub) oder Wiederherstellung (resilver).
type Scan struct {
	Function  string  `json:"function"` // scrub, resilver
	State     string  `json:"state"`    // scanning, finished, canceled
	Progress  float64 `json:"progress"` // 0…1
	Examined  uint64  `json:"examinedBytes"`
	ToExamine uint64  `json:"totalBytes"`
	Errors    uint64  `json:"errors"`
	StartUnix int64   `json:"startUnix,omitempty"`
	EndUnix   int64   `json:"endUnix,omitempty"`

	pass *scanPass // nil, wenn nichts läuft oder Angaben fehlen; siehe Rate
}

// scanPass sind die Zähler des laufenden Durchgangs. Ein Durchgang beginnt mit
// der Prüfung und nach jedem Import des Pools (z. B. Neustart) von vorn; nur
// seine eigenen Bytes und Sekunden passen zusammen.
type scanPass struct {
	start       uint64 // Unix-Sekunden
	spentPaused uint64 // Sekunden, die der Durchgang angehalten war
	issued      uint64 // Bytes in diesem Durchgang
	remaining   uint64 // Bytes bis zum Ende; 0 = keine Schätzung möglich
}

const (
	// minPassSeconds: ZFS zählt in Schüben von mehreren Sekunden. Davor ist
	// ein Durchschnitt Zufall.
	minPassSeconds = 10
	// minEstimateRate ist die Grenze, unter der auch `zpool status` keine
	// Restzeit nennt (10 MiB/s): Beim Anlaufen wäre sie weit daneben.
	minEstimateRate = 10 << 20
	// minPassStart (1.1.2020): Davor gab es die JSON-Ausgabe nicht. Ein älterer
	// Start stammt von einer Uhr, die beim Hochfahren noch nicht gestellt war.
	minPassStart = 1577836800
)

// Rate liefert für eine laufende, nicht angehaltene Prüfung den Durchschnitt in
// Bytes je Sekunde und die geschätzte Restzeit in Sekunden, gerechnet wie in
// `zpool status`. now ist die Uhr des Servers, von der auch die Zeiten von ZFS
// stammen. 0 heißt jeweils: keine verlässliche Angabe.
func (s *Scan) Rate(now time.Time) (bytesPerSecond, remainingSeconds uint64) {
	if s == nil || s.pass == nil || now.Unix() <= 0 {
		return 0, 0
	}
	p, end := s.pass, uint64(now.Unix())
	// Start in der Zukunft oder mehr Pause als Laufzeit: Uhr wurde verstellt.
	if p.start >= end || p.spentPaused >= end-p.start {
		return 0, 0
	}
	elapsed := end - p.start - p.spentPaused
	if elapsed < minPassSeconds {
		return 0, 0
	}
	bytesPerSecond = p.issued / elapsed
	if bytesPerSecond >= minEstimateRate && p.remaining > 0 {
		remainingSeconds = (p.remaining-1)/bytesPerSecond + 1
	}
	return bytesPerSecond, remainingSeconds
}

// LeafPaths liefert die Pfade aller Blatt-Geräte des Pools, einschließlich
// Log-, Cache-, Spare-, Special- und Dedup-Geräten.
func (p *Pool) LeafPaths() []string {
	var out []string
	var walk func(v *Vdev)
	walk = func(v *Vdev) {
		if v.Path != "" {
			out = append(out, v.Path)
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	for _, group := range [][]*Vdev{p.Vdevs, p.Logs, p.Cache, p.Spares, p.Special, p.Dedup} {
		for _, v := range group {
			walk(v)
		}
	}
	sort.Strings(out)
	return out
}

// ---- Rohformat ----

type rawStatus struct {
	OutputVersion *struct {
		Command string `json:"command"`
	} `json:"output_version"`
	Pools map[string]*rawPool `json:"pools"`
}

type rawPool struct {
	Name       string              `json:"name"`
	State      string              `json:"state"`
	GUID       flexString          `json:"guid"`
	PoolGUID   flexString          `json:"pool_guid"`
	Status     string              `json:"status"`
	Action     string              `json:"action"`
	ErrorCount flexU64             `json:"error_count"`
	Vdevs      map[string]*rawVdev `json:"vdevs"`
	Logs       map[string]*rawVdev `json:"logs"`
	L2Cache    map[string]*rawVdev `json:"l2cache"`
	Spares     map[string]*rawVdev `json:"spares"`
	Special    map[string]*rawVdev `json:"special"`
	Dedup      map[string]*rawVdev `json:"dedup"`
	ScanStats  *rawScan            `json:"scan_stats"`
}

// rawScan ist scan_stats aus `zpool status --json --json-int`. Mit
// --json-int sind Zeiten Unix-Sekunden, ohne sind es Klartext-Daten; beides
// wird angenommen (Klartext ergibt 0). Die Zähler des Durchgangs (pass_start,
// issued_bytes_per_scan, …) dürfen fehlen, dann gibt es keine Rate.
type rawScan struct {
	Function  string   `json:"function"`
	State     string   `json:"state"`
	StartTime flexTime `json:"start_time"`
	EndTime   flexTime `json:"end_time"`
	ToExamine flexU64  `json:"to_examine"`
	Examined  flexU64  `json:"examined"`
	Skipped   optU64   `json:"skipped"`
	Processed optU64   `json:"processed"`
	Issued    optU64   `json:"issued"`
	Errors    flexU64  `json:"errors"`

	PassStart       optU64 `json:"pass_start"`
	PassIssued      optU64 `json:"issued_bytes_per_scan"`
	PassPausedSince optU64 `json:"scrub_pause"` // 0 = läuft
	PassSpentPaused optU64 `json:"scrub_spent_paused"`
}

// issueTotal ist die Menge, die ausgegeben werden muss: ohne Übersprungenes.
func (r *rawScan) issueTotal() uint64 {
	total := uint64(r.ToExamine)
	if r.Skipped.n < total {
		total -= r.Skipped.n
	}
	return total
}

// pass liefert die Zähler des laufenden Durchgangs oder nil, wenn er
// angehalten ist oder eine Angabe fehlt, unlesbar oder widersprüchlich ist.
func (r *rawScan) pass(fn string) *scanPass {
	for _, v := range []optU64{r.PassStart, r.PassIssued, r.PassPausedSince, r.PassSpentPaused, r.Issued} {
		if !v.ok {
			return nil
		}
	}
	// Ein Durchgang beginnt nie vor der Prüfung selbst (sonst wurde die Uhr
	// verstellt) und hat nie mehr ausgegeben als alle zusammen.
	if r.PassPausedSince.n != 0 || r.PassStart.n < minPassStart || r.PassStart.n < uint64(r.StartTime) ||
		r.PassIssued.n > r.Issued.n {
		return nil
	}
	p := &scanPass{start: r.PassStart.n, spentPaused: r.PassSpentPaused.n, issued: r.PassIssued.n}
	// Eine Wiederherstellung ist erst abschätzbar, wenn sie Daten schreibt.
	repairing := fn != "resilver" || r.Processed.n > 0
	if total := r.issueTotal(); r.Skipped.ok && repairing && total > r.Issued.n {
		p.remaining = total - r.Issued.n
	}
	return p
}

func convertScan(r *rawScan) *Scan {
	if r == nil {
		return nil
	}
	fn := strings.ToLower(r.Function)
	st := strings.ToLower(r.State)
	if fn != "scrub" && fn != "resilver" {
		return nil
	}
	switch st {
	case "scanning", "finished", "canceled":
	default:
		return nil
	}
	sc := &Scan{
		Function: fn, State: st,
		Examined: uint64(r.Examined), ToExamine: uint64(r.ToExamine), Errors: uint64(r.Errors),
		StartUnix: int64(r.StartTime), EndUnix: int64(r.EndTime),
	}
	// Fortschritt wie zpool: ausgegebene (issued) Bytes zählen. Nur ohne diese
	// Angabe zählen die geprüften; sie eilen weit voraus.
	done, total := r.Issued.n, r.issueTotal()
	if !r.Issued.ok || done == 0 && st != "scanning" {
		done, total = sc.Examined, sc.ToExamine
	}
	switch {
	case st == "finished":
		sc.Progress = 1
	case total > 0:
		sc.Progress = float64(done) / float64(total)
		if sc.Progress > 1 {
			sc.Progress = 1
		}
	}
	if st != "finished" {
		sc.EndUnix = 0
	}
	if st == "scanning" {
		sc.pass = r.pass(fn)
	}
	return sc
}

type rawVdev struct {
	Name           string              `json:"name"`
	VdevType       string              `json:"vdev_type"`
	GUID           flexString          `json:"guid"`
	Path           string              `json:"path"`
	State          string              `json:"state"`
	ReadErrors     flexU64             `json:"read_errors"`
	WriteErrors    flexU64             `json:"write_errors"`
	ChecksumErrors flexU64             `json:"checksum_errors"`
	RepDevSize     flexSize            `json:"rep_dev_size"`
	Vdevs          map[string]*rawVdev `json:"vdevs"`
}

// ParseStatus liest `zpool status --json --json-int -P`. Ohne importierte
// Pools liefert zpool eine leere Ausgabe oder ein leeres "pools"-Objekt.
func ParseStatus(b []byte) (map[string]*Pool, error) {
	b = bytes.TrimSpace(b)
	out := map[string]*Pool{}
	if len(b) == 0 || bytes.Equal(b, []byte("no pools available")) {
		return out, nil
	}
	var raw rawStatus
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("zpool-status-Ausgabe nicht lesbar: %w", err)
	}
	if raw.OutputVersion == nil {
		return nil, errors.New("zpool-status-Ausgabe ohne output_version")
	}
	for key, rp := range raw.Pools {
		if rp == nil {
			return nil, fmt.Errorf("zpool-status: Pool %q leer", key)
		}
		name := rp.Name
		if name == "" {
			name = key
		}
		p := &Pool{
			Name:       name,
			State:      rp.State,
			GUID:       string(rp.GUID),
			Status:     strings.TrimSpace(rp.Status),
			Action:     strings.TrimSpace(rp.Action),
			ErrorCount: uint64(rp.ErrorCount),
			Scan:       convertScan(rp.ScanStats),
		}
		if p.GUID == "" {
			p.GUID = string(rp.PoolGUID)
		}
		// "vdevs" enthält genau einen Wurzelknoten (Typ root) mit den
		// eigentlichen Gruppen darunter.
		roots, err := convertVdevs(rp.Vdevs, 0)
		if err != nil {
			return nil, err
		}
		for _, r := range roots {
			if r.Type == "root" {
				p.Vdevs = append(p.Vdevs, r.Children...)
			} else {
				p.Vdevs = append(p.Vdevs, r)
			}
		}
		groups := []struct {
			raw map[string]*rawVdev
			dst *[]*Vdev
		}{
			{rp.Logs, &p.Logs}, {rp.L2Cache, &p.Cache}, {rp.Spares, &p.Spares},
			{rp.Special, &p.Special}, {rp.Dedup, &p.Dedup},
		}
		for _, g := range groups {
			if *g.dst, err = convertVdevs(g.raw, 0); err != nil {
				return nil, err
			}
		}
		out[name] = p
	}
	return out, nil
}

func convertVdevs(m map[string]*rawVdev, depth int) ([]*Vdev, error) {
	if depth > 8 {
		return nil, errors.New("zpool-status: vdev-Baum zu tief")
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []*Vdev
	for _, k := range keys {
		r := m[k]
		if r == nil {
			return nil, fmt.Errorf("zpool-status: vdev %q leer", k)
		}
		v := &Vdev{
			Name: r.Name, Type: r.VdevType, GUID: string(r.GUID), Path: r.Path, State: r.State,
			ReadErrors: uint64(r.ReadErrors), WriteErrors: uint64(r.WriteErrors),
			ChecksumErrors: uint64(r.ChecksumErrors), MinDevSize: uint64(r.RepDevSize),
		}
		if v.Name == "" {
			v.Name = k
		}
		children, err := convertVdevs(r.Vdevs, depth+1)
		if err != nil {
			return nil, err
		}
		v.Children = children
		out = append(out, v)
	}
	return out, nil
}

// flexU64 nimmt Zahlen als Zahl oder Zeichenkette an ("-" und null → 0).
type flexU64 uint64

func (v *flexU64) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" || s == "" || s == "-" {
		*v = 0
		return nil
	}
	u, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return fmt.Errorf("keine Zahl: %s", b)
	}
	*v = flexU64(u)
	return nil
}

// optU64 nimmt Zahlen wie flexU64 an, unterscheidet aber 0 von einer fehlenden
// oder unlesbaren Angabe (ok = false) und lehnt nie ab.
type optU64 struct {
	n  uint64
	ok bool
}

func (v *optU64) UnmarshalJSON(b []byte) error {
	n, err := strconv.ParseUint(strings.Trim(string(b), `"`), 10, 64)
	if err != nil {
		*v = optU64{}
		return nil
	}
	*v = optU64{n: n, ok: true}
	return nil
}

// flexTime nimmt Unix-Sekunden als Zahl an; Klartext-Daten (ohne
// --json-int) werden nicht ausgewertet und ergeben 0.
type flexTime uint64

func (v *flexTime) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	u, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		u = 0
	}
	*v = flexTime(u)
	return nil
}

// flexSize nimmt Bytes als Zahl an. Gerundete Angaben wie "3.64T" (ohne
// --json-int) sind zu ungenau und ergeben 0 = unbekannt.
type flexSize uint64

func (v *flexSize) UnmarshalJSON(b []byte) error { return (*flexTime)(v).UnmarshalJSON(b) }

// flexString nimmt Zeichenketten oder Zahlen an (GUIDs sind mit --json-int
// Zahlen, die nicht in float64 passen).
type flexString string

func (v *flexString) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*v = ""
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*v = flexString(s)
		return nil
	}
	*v = flexString(b)
	return nil
}

// FindByGUID sucht ein Gerät (auch Gruppen) anhand seiner GUID.
func (p *Pool) FindByGUID(guid string) *Vdev {
	var found *Vdev
	var walk func(v *Vdev)
	walk = func(v *Vdev) {
		if found != nil {
			return
		}
		if v.GUID != "" && v.GUID == guid {
			found = v
			return
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	for _, group := range [][]*Vdev{p.Vdevs, p.Logs, p.Cache, p.Spares, p.Special, p.Dedup} {
		for _, v := range group {
			walk(v)
		}
	}
	return found
}

// Leaves liefert alle Blatt-Geräte der Datengruppen (ohne Log/Cache/Spare).
func (p *Pool) Leaves() []*Vdev {
	var out []*Vdev
	var walk func(v *Vdev)
	walk = func(v *Vdev) {
		if len(v.Children) == 0 {
			out = append(out, v)
			return
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	for _, v := range p.Vdevs {
		walk(v)
	}
	return out
}
