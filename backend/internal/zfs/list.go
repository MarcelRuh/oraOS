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
	Name        string `json:"name"`
	Pool        string `json:"pool"`
	UsedBytes   uint64 `json:"usedBytes"`
	AvailBytes  uint64 `json:"availableBytes"`
	RefBytes    uint64 `json:"referencedBytes"`
	Mountpoint  string `json:"mountpoint"`
	Compression string `json:"compression"`
	Managed     bool   `json:"managed"` // org.oraos:managed=yes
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
	if f, err := strconv.ParseFloat(s, 64); err == nil && f >= 0 {
		return uint64(f)
	}
	return 0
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
	var out []Dataset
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
			Name:        name,
			Pool:        pool,
			UsedBytes:   e.get("used").uint(),
			AvailBytes:  e.get("available").uint(),
			RefBytes:    e.get("referenced").uint(),
			Mountpoint:  string(e.get("mountpoint")),
			Compression: string(e.get("compression")),
			Managed:     string(e.get("org.oraos:managed")) == "yes",
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
