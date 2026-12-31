package disks

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"oraos/internal/sysexec"
)

const (
	disk4TB = 4_000_787_030_016
	part4TB = 4_000_776_716_288 // -part1 einer ganzen Platte; -part9 belegt 8 MiB
)

// vd beschreibt ein vdev für den Nachbau von `zpool status`.
type vd struct {
	typ, path, state string // state leer = ONLINE
	kids             []vd
}

func vdevMap(list []vd) map[string]any {
	out := map[string]any{}
	for i, v := range list {
		name, state := v.path, v.state
		if name == "" {
			name = fmt.Sprintf("%s-%d", v.typ, i)
		}
		if state == "" {
			state = "ONLINE"
		}
		m := map[string]any{"name": name, "vdev_type": v.typ, "state": state}
		if v.path != "" {
			m["path"] = v.path
		}
		if len(v.kids) > 0 {
			m["vdevs"] = vdevMap(v.kids)
		}
		out[name] = m
	}
	return out
}

// tpool: data sind die Datengruppen, extra die Sondergruppen (logs, l2cache …).
type tpool struct {
	data  []vd
	extra map[string][]vd
}

func statusOf(t *testing.T, pools map[string]tpool) string {
	t.Helper()
	ps := map[string]any{}
	for name, p := range pools {
		m := map[string]any{"name": name, "state": "ONLINE", "pool_guid": 1, "vdevs": map[string]any{
			name: map[string]any{"name": name, "vdev_type": "root", "state": "ONLINE", "vdevs": vdevMap(p.data)},
		}}
		for group, list := range p.extra {
			m[group] = vdevMap(list)
		}
		ps[name] = m
	}
	b, err := json.Marshal(map[string]any{"output_version": map[string]any{"command": "zpool status"}, "pools": ps})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func byPart(disk string, part int) string { return fmt.Sprintf("%sata-%s-part%d", by, disk, part) }

// leafs liefert die -part1-Geräte der genannten Platten (sdb, sdc …).
func leafs(names ...string) []vd {
	var out []vd
	for _, n := range names {
		out = append(out, vd{typ: "disk", path: byPart(n, 1)})
	}
	return out
}

// zfsBox: Systemplatte sda (ext4, sda3 frei für einen Pool), sieben 4-TB-Platten
// sdb–sdh wie von ZFS partitioniert und eine NVMe mit drei Partitionen.
func zfsBox() env {
	devs := []dv{
		{Name: "/dev/sda", Type: "disk", MajMin: "8:0", Size: 500_107_862_016, Serial: "SYS", Kids: []dv{
			{Name: "/dev/sda2", Type: "part", MajMin: "8:2", Size: 100_000_000_000, FSType: "ext4", Mounts: []string{"/"}},
			{Name: "/dev/sda3", Type: "part", MajMin: "8:3", Size: 300_000_000_000},
		}},
		{Name: "/dev/nvme0n1", Type: "disk", MajMin: "259:0", Size: 1_000_204_886_016, Serial: "NV", Kids: []dv{
			{Name: "/dev/nvme0n1p1", Type: "part", MajMin: "259:1", Size: 200_000_000_000},
			{Name: "/dev/nvme0n1p2", Type: "part", MajMin: "259:2", Size: 300_000_000_000},
			{Name: "/dev/nvme0n1p3", Type: "part", MajMin: "259:3", Size: 400_000_000_000},
		}},
		{Name: "/dev/zd0", Type: "disk", MajMin: "230:0", Size: 50_000_000_000},
	}
	links := map[string]string{}
	for i, c := range "bcdefgh" {
		name := "sd" + string(c)
		dev := "/dev/" + name
		devs = append(devs, dv{Name: dev, Type: "disk", MajMin: fmt.Sprintf("8:%d", 16*(i+1)), Size: disk4TB, Serial: "WD-" + name, Kids: []dv{
			{Name: dev + "1", Type: "part", MajMin: fmt.Sprintf("8:%d", 16*(i+1)+1), Size: part4TB, FSType: "zfs_member"},
			{Name: dev + "9", Type: "part", MajMin: fmt.Sprintf("8:%d", 16*(i+1)+9), Size: 8_388_608},
		}})
		links[by+"ata-"+name] = dev
		links[byPart(name, 1)] = dev + "1"
		links[byPart(name, 9)] = dev + "9"
	}
	return env{lsblk: lsblkJSON(devs...), links: links,
		mounts: []mountEntry{{Target: "/", Source: "/dev/sda2", FSType: "ext4", MajMin: "8:2"}}}
}

func TestZFSDataBytes(t *testing.T) {
	raidz := func(kids ...vd) []vd { return []vd{{typ: "raidz", kids: kids}} }
	mirror := func(kids ...vd) []vd { return []vd{{typ: "mirror", kids: kids}} }
	dev := func(path string) vd { return vd{typ: "disk", path: path} }
	three := leafs("sdb", "sdc", "sdd")
	one := func(data []vd) map[string]tpool { return map[string]tpool{"tank": {data: data}} }

	for _, tc := range []struct {
		name  string
		pools map[string]tpool
		want  uint64
	}{
		{"kein Pool", nil, 0},
		// sdf–sdh, sda und die NVMe sind fremd und zählen nicht.
		{"RAIDZ 4×4 TB", one(raidz(leafs("sdb", "sdc", "sdd", "sde")...)), 4 * part4TB},
		{"Spiegel zählt beide Seiten", one(mirror(leafs("sdb", "sdc")...)), 2 * part4TB},
		{"einzelne ganze Platte", one([]vd{dev(by + "ata-sdb")}), disk4TB},
		{"zwei Spiegel", one(append(mirror(leafs("sdb", "sdc")...), vd{typ: "mirror", kids: leafs("sdd", "sde")})), 4 * part4TB},
		{"nur die eigene Partition", one([]vd{dev("/dev/sda3")}), 300_000_000_000},
		{"zwei Partitionen einer Platte", one([]vd{dev("/dev/nvme0n1p1"), dev("/dev/nvme0n1p2")}), 500_000_000_000},
		{"mehrere Pools", map[string]tpool{"tank": {data: mirror(leafs("sdb", "sdc")...)}, "fast": {data: []vd{dev("/dev/nvme0n1p3")}}}, 2*part4TB + 400_000_000_000},
		{"Sondergeräte zählen nicht", map[string]tpool{"tank": {data: raidz(three...), extra: map[string][]vd{
			"logs": {dev("/dev/nvme0n1p1")}, "l2cache": {dev("/dev/nvme0n1p2")}, "special": leafs("sdf"), "dedup": leafs("sdg"),
			"spares": {{typ: "disk", path: byPart("sdh", 1), state: "AVAIL"}},
		}}}, 3 * part4TB},
		{"fehlender Cache stört nicht", map[string]tpool{"tank": {data: raidz(three...), extra: map[string][]vd{
			"l2cache": {{typ: "disk", path: by + "ata-weg-part1", state: "UNAVAIL"}},
		}}}, 3 * part4TB},
		{"Austausch zählt einmal", one(raidz(append(leafs("sdb", "sdc"), vd{typ: "replacing", kids: leafs("sdd", "sde")})...)), 3 * part4TB},
		{"Austausch zählt die kleinere Platte", one(mirror(append(leafs("sdb"), vd{typ: "replacing", kids: append(leafs("sdc"), dev("/dev/nvme0n1p3"))})...)), part4TB + 400_000_000_000},
		{"aktive Reserve zählt einmal", map[string]tpool{"tank": {
			data:  raidz(append(leafs("sdb", "sdc"), vd{typ: "spare", kids: append([]vd{{typ: "disk", path: byPart("sdd", 1), state: "DEGRADED"}}, leafs("sdh")...)})...),
			extra: map[string][]vd{"spares": {{typ: "disk", path: byPart("sdh", 1), state: "INUSE"}}},
		}}, 3 * part4TB},

		{"Platte fehlt im Gerätebaum", one(raidz(append(leafs("sdx"), three...)...)), 0},
		// Der alte Pfad zeigt auf eine vorhandene, aber womöglich fremde Platte.
		{"abgezogene Platte", one(raidz(append([]vd{{typ: "disk", path: byPart("sde", 1), state: "REMOVED"}}, three...)...)), 0},
		{"UNAVAIL", one(raidz(append([]vd{{typ: "disk", path: byPart("sde", 1), state: "UNAVAIL"}}, three...)...)), 0},
		{"altes Gerät beim Austausch fehlt", one(mirror(append(leafs("sdb"), vd{typ: "replacing", kids: append([]vd{{typ: "disk", path: byPart("sdx", 1), state: "UNAVAIL"}}, leafs("sdc")...)})...)), 0},
		{"zweiter Pool unklar", map[string]tpool{"tank": {data: mirror(leafs("sdb", "sdc")...)}, "alt": {data: leafs("sdx")}}, 0},
		{"Pool ohne Datengeräte", map[string]tpool{"tank": {data: mirror(leafs("sdb", "sdc")...)}, "leer": {}}, 0},
		{"Gerät ohne Pfad", one([]vd{{typ: "disk"}}), 0},
		{"Datei", one([]vd{{typ: "file", path: "/root/pool.img"}}), 0},
		{"zvol liegt selbst auf einem Pool", one([]vd{dev("/dev/zd0")}), 0},
		{"doppelt gemeldet", map[string]tpool{"a": {data: leafs("sdb")}, "b": {data: []vd{dev("/dev/sdb1")}}}, 0},
		{"Platte und ihre Partition", map[string]tpool{"a": {data: []vd{dev("/dev/sdb")}}, "b": {data: leafs("sdb")}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := zfsBox()
			if tc.pools != nil {
				e.status = statusOf(t, tc.pools)
			}
			s, f := e.build(t)
			inv, err := s.Identify(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if inv.FailClosed {
				t.Fatalf("Inventur gesperrt: %v", inv.Warnings)
			}
			if inv.ZFSDataBytes != tc.want {
				t.Errorf("ZFSDataBytes = %d, erwartet %d", inv.ZFSDataBytes, tc.want)
			}
			if d := f.Destructive(); len(d) > 0 {
				t.Errorf("verändernde Befehle: %v", d)
			}
			if b, err := json.Marshal(inv); err != nil || strings.Contains(strings.ToLower(string(b)), "zfsdatabytes") {
				t.Errorf("Feld darf nicht in die API: %v", err)
			}
		})
	}
}

func TestZFSDataBytesUnreliableScan(t *testing.T) {
	status := statusOf(t, map[string]tpool{"tank": {data: []vd{{typ: "raidz", kids: leafs("sdb", "sdc", "sdd", "sde")}}}})
	for name, change := range map[string]func(*env){
		"gesperrt":            func(e *env) { e.findmntErr = errors.New("kaputt") },
		"Swap unklar":         func(e *env) { e.swapErr = errors.New("kaputt") },
		"Container":           func(e *env) { e.container = "lxc\n" },
		"Status unlesbar":     func(e *env) { e.status = "{" },
		"ZFS antwortet nicht": func(e *env) { e.statusErr = errors.New("Zeit abgelaufen") },
		"ZFS nicht da":        func(e *env) { e.statusErr = sysexec.ErrProgramMissing },
		"Modul nicht da":      func(e *env) { e.statusErr = sysexec.ErrZFSUnavailable },
		"by-id fehlt ganz":    func(e *env) { e.links = nil },
	} {
		t.Run(name, func(t *testing.T) {
			e := zfsBox()
			e.status = status
			change(&e)
			s, _ := e.build(t)
			inv, err := s.Identify(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if inv.ZFSDataBytes != 0 {
				t.Errorf("ZFSDataBytes = %d, erwartet 0", inv.ZFSDataBytes)
			}
		})
	}
}

func TestZFSDataBytesSizes(t *testing.T) {
	root := dv{Name: "/dev/sda", Type: "disk", MajMin: "8:0", Size: 1 << 30, Serial: "SYS", Mounts: []string{"/"}}
	mounts := []mountEntry{{Target: "/", Source: "/dev/sda", FSType: "ext4", MajMin: "8:0"}}
	d := func(name string, size uint64, kids ...dv) dv {
		return dv{Name: name, Type: "disk", MajMin: "8:" + name[len(name)-1:], Size: size, Serial: name, Kids: kids}
	}
	crypt := dv{Name: "/dev/dm-0", Type: "crypt", MajMin: "253:0", Size: 1 << 40}
	for _, tc := range []struct {
		name  string
		devs  []dv
		paths []string
		want  uint64
	}{
		{"größte Summe", []dv{d("/dev/sd1", math.MaxUint64-5), d("/dev/sd2", 5)}, []string{"/dev/sd1", "/dev/sd2"}, math.MaxUint64},
		{"Überlauf", []dv{d("/dev/sd1", math.MaxUint64-5), d("/dev/sd2", 6)}, []string{"/dev/sd1", "/dev/sd2"}, 0},
		{"Größe 0", []dv{d("/dev/sd1", disk4TB), d("/dev/sd2", 0)}, []string{"/dev/sd1", "/dev/sd2"}, 0},
		{"Partition größer als Platte", []dv{d("/dev/sd1", 100, dv{Name: "/dev/sd1p1", Type: "part", MajMin: "8:9", Size: 101})}, []string{"/dev/sd1p1"}, 0},
		{"Verschlüsselung dazwischen", []dv{d("/dev/sd1", 1<<41, crypt)}, []string{"/dev/dm-0"}, 0},
	} {
		// In einem Pool und auf zwei Pools verteilt: beide Summen sind geprüft.
		for _, split := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/getrennt=%v", tc.name, split), func(t *testing.T) {
				pools := map[string]tpool{}
				for i, p := range tc.paths {
					name := "tank"
					if split {
						name = fmt.Sprintf("tank%d", i)
					}
					pools[name] = tpool{data: append(pools[name].data, vd{typ: "disk", path: p})}
				}
				e := env{lsblk: lsblkJSON(append([]dv{root}, tc.devs...)...), mounts: mounts, status: statusOf(t, pools)}
				s, _ := e.build(t)
				inv, err := s.Identify(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if inv.FailClosed || inv.ZFSDataBytes != tc.want {
					t.Errorf("ZFSDataBytes = %d (gesperrt %v), erwartet %d", inv.ZFSDataBytes, inv.FailClosed, tc.want)
				}
			})
		}
	}
}
