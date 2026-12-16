package disks

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

// dv beschreibt ein Gerät für den lsblk-Nachbau in Tests.
type dv struct {
	Name, Path, Type, MajMin                     string
	Size                                         uint64
	Serial, WWN, Model, Tran, PTType, FSType, Lb string
	Rota, RO                                     bool
	Mounts                                       []string
	Kids                                         []dv
}

func (d dv) toJSON() map[string]any {
	str := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	path := d.Path
	if path == "" {
		path = d.Name
	}
	mp := []any{nil}
	if len(d.Mounts) > 0 {
		mp = nil
		for _, m := range d.Mounts {
			mp = append(mp, m)
		}
	}
	m := map[string]any{
		"name": path, "kname": d.Name, "path": path, "maj:min": d.MajMin,
		"type": d.Type, "size": d.Size, "ro": d.RO, "rm": false, "rota": d.Rota,
		"hotplug": false, "tran": str(d.Tran), "serial": str(d.Serial), "wwn": str(d.WWN),
		"model": str(d.Model), "vendor": nil, "pttype": str(d.PTType), "fstype": str(d.FSType),
		"label": str(d.Lb), "uuid": nil, "mountpoints": mp, "pkname": nil,
	}
	if len(d.Kids) > 0 {
		var kids []any
		for _, k := range d.Kids {
			kids = append(kids, k.toJSON())
		}
		m["children"] = kids
	}
	return m
}

func lsblkJSON(devs ...dv) []byte {
	var top []any
	for _, d := range devs {
		top = append(top, d.toJSON())
	}
	b, err := json.Marshal(map[string]any{"blockdevices": top})
	if err != nil {
		panic(err)
	}
	return b
}

func findmntJSON(ms ...mountEntry) []byte {
	var fs []any
	for _, m := range ms {
		fs = append(fs, map[string]any{"target": m.Target, "source": m.Source, "fstype": m.FSType, "maj:min": m.MajMin})
	}
	b, _ := json.Marshal(map[string]any{"filesystems": fs})
	return b
}

const noSwap = "Filename\t\t\t\tType\t\tSize\t\tUsed\t\tPriority\n"

func swapLine(file, typ string) string {
	return fmt.Sprintf("%-40s%s\t1000444\t\t0\t\t-2\n", file, typ)
}

// env ist ein vollständiges Testsystem.
type env struct {
	lsblk      []byte
	mounts     []mountEntry
	findmntErr error
	swaps      string
	swapErr    error
	status     string // zpool status --json; leer = keine Pools
	statusErr  error
	links      map[string]string // by-id-Link → Kernel-Pfad
	resolve    map[string]string // weitere Links (/dev/mapper/…)
	wipefs     map[string]sysexectest.Response
	dev        bool
	container  string // Inhalt von /run/systemd/container; leer = keine Datei
}

func (e env) build(t *testing.T) (*Scanner, *sysexectest.Fake) {
	t.Helper()
	f := sysexectest.New()
	f.On(sysexec.LsblkJSON(), sysexectest.Response{Stdout: e.lsblk})
	if e.findmntErr != nil {
		f.On(sysexec.FindmntJSON(), sysexectest.Response{Err: e.findmntErr})
	} else {
		f.On(sysexec.FindmntJSON(), sysexectest.Response{Stdout: findmntJSON(e.mounts...)})
	}
	if e.statusErr != nil {
		f.On(sysexec.ZpoolStatusJSON(), sysexectest.Response{Err: e.statusErr})
	} else {
		f.On(sysexec.ZpoolStatusJSON(), sysexectest.Response{Stdout: []byte(e.status)})
	}
	for link := range e.links {
		id, err := sysexec.ParseByID(link)
		if err != nil {
			continue
		}
		c, _ := sysexec.WipefsScan(id)
		r, ok := e.wipefs[link]
		if !ok {
			r = sysexectest.Response{}
		}
		f.On(c, r)
	}
	swaps := e.swaps
	if swaps == "" {
		swaps = noSwap
	}
	s := &Scanner{
		Run: f,
		ReadFile: func(p string) ([]byte, error) {
			if p == containerFile && e.container != "" {
				return []byte(e.container), nil
			}
			if p != "/proc/swaps" {
				return nil, fmt.Errorf("unerwartete Datei %s", p)
			}
			if e.swapErr != nil {
				return nil, e.swapErr
			}
			return []byte(swaps), nil
		},
		ByIDLinks: func() (map[string]string, error) { return e.links, nil },
		Resolve: func(p string) (string, error) {
			if r, ok := e.links[p]; ok {
				return r, nil
			}
			if r, ok := e.resolve[p]; ok {
				return r, nil
			}
			return "", errors.New("kein Link")
		},
		DevMode: e.dev,
		Now:     func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	}
	return s, f
}

func mustScan(t *testing.T, e env) (*Inventory, *sysexectest.Fake) {
	t.Helper()
	s, f := e.build(t)
	inv, err := s.Scan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if d := f.Destructive(); len(d) > 0 {
		t.Fatalf("Inventur hat verändernde Befehle ausgeführt: %v", d)
	}
	return inv, f
}

func disk(t *testing.T, inv *Inventory, dev string) *Disk {
	t.Helper()
	for _, d := range inv.Disks {
		if d.DevPath == dev {
			return d
		}
	}
	t.Fatalf("%s nicht in der Inventur (%d Platten)", dev, len(inv.Disks))
	return nil
}

func wantRole(t *testing.T, inv *Inventory, dev string, role Role, reasonPart string) *Disk {
	t.Helper()
	d := disk(t, inv, dev)
	if d.Role != role {
		t.Errorf("%s: Rolle %s, erwartet %s (Gründe: %v)", dev, d.Role, role, d.Reasons)
	}
	if reasonPart != "" && !strings.Contains(strings.Join(d.Reasons, " | "), reasonPart) {
		t.Errorf("%s: Grund %q fehlt in %v", dev, reasonPart, d.Reasons)
	}
	return d
}

// zpoolStatus baut eine minimale `zpool status --json`-Ausgabe.
func zpoolStatus(pools map[string][]string) string {
	type leaf struct {
		Name  string `json:"name"`
		Type  string `json:"vdev_type"`
		Path  string `json:"path"`
		State string `json:"state"`
	}
	out := map[string]any{"output_version": map[string]any{"command": "zpool status", "vers_major": 0, "vers_minor": 1}}
	ps := map[string]any{}
	for name, leaves := range pools {
		kids := map[string]any{}
		for _, l := range leaves {
			kids[l] = leaf{l, "disk", l, "ONLINE"}
		}
		ps[name] = map[string]any{
			"name": name, "state": "ONLINE", "pool_guid": 1,
			"vdevs": map[string]any{name: map[string]any{
				"name": name, "vdev_type": "root", "state": "ONLINE",
				"vdevs": map[string]any{"mirror-0": map[string]any{
					"name": "mirror-0", "vdev_type": "mirror", "state": "ONLINE", "vdevs": kids,
				}},
			}},
		}
	}
	out["pools"] = ps
	b, _ := json.Marshal(out)
	return string(b)
}
