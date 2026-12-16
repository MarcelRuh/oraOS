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
// wird angenommen (Klartext ergibt 0).
type rawScan struct {
	Function  string   `json:"function"`
	State     string   `json:"state"`
	StartTime flexTime `json:"start_time"`
	EndTime   flexTime `json:"end_time"`
	ToExamine flexU64  `json:"to_examine"`
	Examined  flexU64  `json:"examined"`
	Issued    flexU64  `json:"issued"`
	Errors    flexU64  `json:"errors"`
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
	// Fortschritt wie zpool: ausgegebene (issued) Bytes zählen, sonst geprüfte.
	done := uint64(r.Issued)
	if done == 0 {
		done = sc.Examined
	}
	switch {
	case st == "finished":
		sc.Progress = 1
	case sc.ToExamine > 0:
		sc.Progress = float64(done) / float64(sc.ToExamine)
		if sc.Progress > 1 {
			sc.Progress = 1
		}
	}
	if st != "finished" {
		sc.EndUnix = 0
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
			ChecksumErrors: uint64(r.ChecksumErrors),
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
