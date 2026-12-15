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
}

type rawVdev struct {
	Name           string              `json:"name"`
	VdevType       string              `json:"vdev_type"`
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
			Name: r.Name, Type: r.VdevType, Path: r.Path, State: r.State,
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
