package zfs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// PoolUsage sind Größe und Belegung aus `zpool list`.
type PoolUsage struct {
	Name          string `json:"name"`
	SizeBytes     uint64 `json:"sizeBytes"`
	AllocBytes    uint64 `json:"allocatedBytes"`
	FreeBytes     uint64 `json:"freeBytes"`
	Fragmentation uint64 `json:"fragmentationPercent"`
	Capacity      uint64 `json:"capacityPercent"`
	Health        string `json:"health"`
}

// Dataset ist ein Dateisystem aus `zfs list`.
type Dataset struct {
	Name            string  `json:"name"`
	Pool            string  `json:"pool"`
	UsedBytes       uint64  `json:"usedBytes"`
	AvailBytes      uint64  `json:"availableBytes"`
	RefBytes        uint64  `json:"referencedBytes"`
	LogicalRefBytes uint64  `json:"-"`
	Mountpoint      string  `json:"mountpoint"`
	Unmounted       bool    `json:"unmounted"` // nicht (oder nicht sicher) eingehängt: Unter Mountpoint liegt dann die Systemplatte
	Compression     string  `json:"compression"`
	Managed         bool    `json:"managed"` // org.oraos:managed=yes
	QuotaBytes      uint64  `json:"quotaBytes"`
	CompressRatio   float64 `json:"compressRatio"`
	Kind            string  `json:"kind"` // org.oraos:kind (folder, app) oder leer
}

// Snapshot ist ein Schnappschuss aus `zfs list -t snapshot`.
type Snapshot struct {
	Name        string `json:"name"`    // pool/ds@label
	Dataset     string `json:"dataset"` // pool/ds
	Label       string `json:"label"`
	UsedBytes   uint64 `json:"usedBytes"`
	CreatedUnix int64  `json:"createdUnix"`
}

type prop struct {
	Value propValue `json:"value"`
}

// propValue nimmt Zeichenketten und Zahlen (auch Kommazahlen) als Text an.
type propValue string

func (v *propValue) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*v = ""
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		// encoding/json hat die JSON-Syntax bereits geprüft. Die üblichen
		// einfachen Werte brauchen keinen zweiten vollständigen Decoder.
		if len(b) >= 2 && bytes.IndexByte(b, '\\') < 0 && utf8.Valid(b) {
			*v = propValue(b[1 : len(b)-1])
			return nil
		}
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*v = propValue(s)
		return nil
	}
	*v = propValue(b)
	return nil
}

func (v propValue) uint() uint64 {
	s := strings.TrimSuffix(string(v), "%")
	if s == "" || s == "-" {
		return 0
	}
	if u, err := strconv.ParseUint(s, 10, 64); err == nil {
		return u
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && f >= 0 && f < 1<<64 {
		return uint64(f)
	}
	return 0
}

func (v propValue) float() float64 {
	s := strings.TrimSuffix(string(v), "x")
	if s == "" || s == "-" {
		return 0
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && f >= 0 && !math.IsInf(f, 1) {
		return f
	}
	return 0
}

func kindValue(v propValue) string {
	switch string(v) {
	case "folder", "app", "system", "timemachine":
		return string(v)
	}
	return ""
}

type rawListEntry struct {
	Name       string          `json:"name"`
	Pool       string          `json:"pool"`
	Properties map[string]prop `json:"properties"`
}

func (e rawListEntry) get(k string) propValue {
	return e.Properties[k].Value
}

// ParsePoolList liest `zpool list --json --json-int -p`.
func ParsePoolList(b []byte) (map[string]*PoolUsage, error) {
	b = bytes.TrimSpace(b)
	out := map[string]*PoolUsage{}
	if len(b) == 0 || bytes.Equal(b, []byte("no pools available")) {
		return out, nil
	}
	var raw struct {
		OutputVersion json.RawMessage          `json:"output_version"`
		Pools         map[string]*rawListEntry `json:"pools"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("zpool-list-Ausgabe nicht lesbar: %w", err)
	}
	if raw.OutputVersion == nil {
		return nil, errors.New("zpool-list-Ausgabe ohne output_version")
	}
	for key, e := range raw.Pools {
		if e == nil {
			return nil, fmt.Errorf("zpool-list: Pool %q leer", key)
		}
		name := e.Name
		if name == "" {
			name = key
		}
		out[name] = &PoolUsage{
			Name:          name,
			SizeBytes:     e.get("size").uint(),
			AllocBytes:    e.get("allocated").uint(),
			FreeBytes:     e.get("free").uint(),
			Fragmentation: e.get("fragmentation").uint(),
			Capacity:      e.get("capacity").uint(),
			Health:        string(e.get("health")),
		}
	}
	return out, nil
}

// ParseDatasets liest `zfs list --json --json-int -p -t filesystem -o …`.
func ParseDatasets(b []byte) ([]Dataset, error) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("no datasets available")) {
		return nil, nil
	}
	var raw struct {
		OutputVersion json.RawMessage          `json:"output_version"`
		Datasets      map[string]*rawListEntry `json:"datasets"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("zfs-list-Ausgabe nicht lesbar: %w", err)
	}
	if raw.OutputVersion == nil {
		return nil, errors.New("zfs-list-Ausgabe ohne output_version")
	}
	out := make([]Dataset, 0, len(raw.Datasets))
	for key, e := range raw.Datasets {
		if e == nil {
			return nil, fmt.Errorf("zfs-list: Dataset %q leer", key)
		}
		name := e.Name
		if name == "" {
			name = key
		}
		pool := e.Pool
		if pool == "" {
			pool, _, _ = strings.Cut(name, "/")
		}
		out = append(out, Dataset{
			Name:            name,
			Pool:            pool,
			UsedBytes:       e.get("used").uint(),
			AvailBytes:      e.get("available").uint(),
			RefBytes:        e.get("referenced").uint(),
			LogicalRefBytes: e.get("logicalreferenced").uint(),
			Mountpoint:      string(e.get("mountpoint")),
			Unmounted:       string(e.get("mounted")) != "yes",
			Compression:     string(e.get("compression")),
			Managed:         string(e.get("org.oraos:managed")) == "yes",
			QuotaBytes:      e.get("quota").uint(),
			CompressRatio:   e.get("compressratio").float(),
			Kind:            kindValue(e.get("org.oraos:kind")),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ParseSnapshots liest `zfs list --json --json-int -p -t snapshot -o name,used,creation`.
func ParseSnapshots(b []byte) ([]Snapshot, error) {
	return parseSnapshots(b, nil)
}

// SnapshotCounts zählt je Dataset, ohne eine sortierte Ergebnisliste anzulegen.
func SnapshotCounts(b []byte) (map[string]int, error) {
	counts := make(map[string]int)
	if _, err := parseSnapshots(b, counts); err != nil {
		return nil, err
	}
	return counts, nil
}

func parseSnapshots(b []byte, counts map[string]int) ([]Snapshot, error) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("no datasets available")) {
		return nil, nil
	}
	// Feste Felder sparen eine Property-Map pro Schnappschuss.
	type snapshotEntry struct {
		Name       string `json:"name"`
		Properties struct {
			Used     prop `json:"used"`
			Creation prop `json:"creation"`
		} `json:"properties"`
	}
	var raw struct {
		OutputVersion json.RawMessage           `json:"output_version"`
		Datasets      map[string]*snapshotEntry `json:"datasets"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("zfs-list-Ausgabe nicht lesbar: %w", err)
	}
	if raw.OutputVersion == nil {
		return nil, errors.New("zfs-list-Ausgabe ohne output_version")
	}
	var out []Snapshot
	if counts == nil {
		out = make([]Snapshot, 0, len(raw.Datasets))
	}
	for key, e := range raw.Datasets {
		if e == nil {
			return nil, fmt.Errorf("zfs-list: Schnappschuss %q leer", key)
		}
		name := e.Name
		if name == "" {
			name = key
		}
		ds, label, ok := strings.Cut(name, "@")
		if !ok || ds == "" || label == "" {
			continue
		}
		if counts != nil {
			counts[ds]++
			continue
		}
		out = append(out, Snapshot{
			Name: name, Dataset: ds, Label: label,
			UsedBytes:   e.Properties.Used.Value.uint(),
			CreatedUnix: int64(e.Properties.Creation.Value.uint()),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dataset != out[j].Dataset {
			return out[i].Dataset < out[j].Dataset
		}
		if out[i].CreatedUnix != out[j].CreatedUnix {
			return out[i].CreatedUnix < out[j].CreatedUnix
		}
		return out[i].Label < out[j].Label
	})
	return out, nil
}
