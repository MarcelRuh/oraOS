// Package fakesys simuliert ein kleines System mit Platten und ZFS – für
// Tests der API und später für die Entwicklung der Oberfläche ohne VM.
//
// Es startet nie einen Prozess. Verändernde Befehle prüft es wie der echte
// Runner (sysexec.Authorize: nur mit Freigabe und Nachprüfung) und spielt
// ihre Wirkung nach: wipefs --all löscht Kennungen, zpool create legt den
// Pool an, zpool destroy entfernt ihn (die ZFS-Kennung bleibt auf den
// Platten, wie in echt).
package fakesys

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"oraos/internal/disks"
	"oraos/internal/sysexec"
)

// Disk ist eine simulierte Platte.
type Disk struct {
	Kernel string // z. B. /dev/sdb
	MajMin string // z. B. 8:16
	Serial string
	Model  string
	Size   uint64
	SSD    bool
	// System: Partitionen für / und /boot/efi (Regel 1).
	System bool
	// FSType/Label: Daten in Partition 1, z. B. "ntfs"/"Backup".
	FSType string
	Label  string

	pool string // Pool, zu dem die Platte gehört (oder dessen Kennung sie trägt)
}

// ByID ist der stabile Pfad der Platte.
func (d *Disk) ByID() string {
	return sysexec.ByIDDir + "ata-" + strings.ReplaceAll(d.Model, " ", "_") + "_" + d.Serial
}

type pool struct {
	name  string
	vdevs []sysexec.Vdev
	scan  *scanState
}

// System ist der simulierte Rechner.
type System struct {
	mu    sync.Mutex
	disks []*Disk
	pools map[string]*pool
	calls []string

	datasets  map[string]*dataset
	snapshots map[string]*snapshot
	accounts  map[string]bool // Linux-Konto → vorhanden
	samba     map[string]bool // Samba-Konto → aktiv
	units     map[string]string
	hostname  string
	timezone  string
	power     string
	projects  map[string]string // Compose-Projekt → Zustand
	dock      dockerState
	clock     int64

	// Clock ersetzt optional die Uhr für Erstellzeiten (Tests mit fester Zeit).
	Clock func() time.Time
}

// Size4TB ist die Größe der simulierten Datenplatten.
const Size4TB = 4_000_787_030_016

// New liefert das Standardsystem: sda ist die Systemplatte, sdb und sdc sind
// leer, auf sdd liegt eine NTFS-Partition, sde ist eine leere SSD.
func New() *System {
	wd := func(k, mm, serial string) *Disk {
		return &Disk{Kernel: k, MajMin: mm, Serial: serial, Model: "WDC WD40EFRX-68N32N0", Size: Size4TB}
	}
	sdd := wd("/dev/sdd", "8:48", "WD-DDD444")
	sdd.FSType, sdd.Label = "ntfs", "Backup"
	return NewWith(
		&Disk{Kernel: "/dev/sda", MajMin: "8:0", Serial: "S1SYS0001", Model: "Samsung SSD 870 EVO 500GB",
			Size: 500_107_862_016, SSD: true, System: true},
		wd("/dev/sdb", "8:16", "WD-BBB222"),
		wd("/dev/sdc", "8:32", "WD-CCC333"),
		sdd,
		&Disk{Kernel: "/dev/sde", MajMin: "8:64", Serial: "S2SSD0002", Model: "Samsung SSD 870 EVO 1TB",
			Size: 1_000_204_886_016, SSD: true},
	)
}

// NewWith baut ein System aus eigenen Platten.
func NewWith(ds ...*Disk) *System {
	return &System{disks: ds, pools: map[string]*pool{},
		datasets: map[string]*dataset{}, snapshots: map[string]*snapshot{},
		accounts: map[string]bool{}, samba: map[string]bool{}, units: map[string]string{},
		hostname: "oraos", timezone: "Europe/Berlin", projects: map[string]string{}, dock: newDockerState()}
}

// Disk liefert die Platte mit dem Kernel-Namen (z. B. "/dev/sdb").
func (s *System) Disk(kernel string) *Disk {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.disks {
		if d.Kernel == kernel {
			return d
		}
	}
	return nil
}

// SetSerial tauscht die Seriennummer einer Platte (Plattentausch simulieren).
func (s *System) SetSerial(kernel, serial string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.disks {
		if d.Kernel == kernel {
			d.Serial = serial
		}
	}
}

// Pools liefert die Namen der importierten Pools (sortiert).
func (s *System) Pools() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.pools))
}

// Calls liefert alle ausgeführten Befehle als Text.
func (s *System) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// Destructive liefert die ausgeführten verändernden Befehle als Text.
func (s *System) Destructive() []string {
	var out []string
	for _, c := range s.Calls() {
		if strings.HasPrefix(c, "wipefs --all") || strings.HasPrefix(c, "zpool create") ||
			strings.HasPrefix(c, "zpool destroy") || strings.HasPrefix(c, "zfs destroy") ||
			strings.HasPrefix(c, "zfs rollback") {
			out = append(out, c)
		}
	}
	return out
}

// Scanner liefert einen Platten-Scanner, der dieses System liest.
func (s *System) Scanner(devMode bool) *disks.Scanner {
	sc := disks.NewScanner(s, devMode, nil)
	sc.ReadFile = func(p string) ([]byte, error) {
		if p == "/proc/swaps" {
			return []byte("Filename\t\t\t\tType\t\tSize\t\tUsed\t\tPriority\n"), nil
		}
		return nil, fmt.Errorf("fakesys: Datei %s gibt es hier nicht", p)
	}
	sc.ByIDLinks = func() (map[string]string, error) { return s.links(), nil }
	sc.Resolve = func(p string) (string, error) {
		if r, ok := s.links()[p]; ok {
			return r, nil
		}
		return "", fmt.Errorf("fakesys: kein Link %s", p)
	}
	return sc
}

// MountpointBusy für plans.Service: Einhängepunkte vorhandener Pools sind belegt.
func (s *System) MountpointBusy(path string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.pools[strings.TrimPrefix(path, sysexec.MountRoot)]
	return ok, nil
}

func (s *System) links() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[string]string{}
	for _, d := range s.disks {
		id := d.ByID()
		m[id] = d.Kernel
		for _, p := range s.parts(d) {
			m[id+"-part"+p.num] = p.kernel
		}
	}
	return m
}

type part struct {
	num, kernel, fstype, label string
	size                       uint64
	mount                      string
}

// parts beschreibt die Partitionen einer Platte (mu gehalten).
func (s *System) parts(d *Disk) []part {
	k := func(n string) string { return d.Kernel + n }
	switch {
	case d.System:
		return []part{
			{num: "1", kernel: k("1"), fstype: "vfat", size: 536_870_912, mount: "/boot/efi"},
			{num: "2", kernel: k("2"), fstype: "ext4", size: d.Size - 600_000_000, mount: "/"},
		}
	case d.pool != "":
		return []part{
			{num: "1", kernel: k("1"), fstype: "zfs_member", label: d.pool, size: d.Size - 9_000_000},
			{num: "9", kernel: k("9"), size: 8_388_608},
		}
	case d.FSType != "":
		return []part{{num: "1", kernel: k("1"), fstype: d.FSType, label: d.Label, size: d.Size / 2}}
	}
	return nil
}

// Run beantwortet einen Befehl.
func (s *System) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if err := sysexec.Authorize(ctx, c); err != nil {
		return sysexec.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return sysexec.Result{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, c.String())

	args := c.Args()
	switch {
	case c.Equal(sysexec.LsblkJSON()):
		return ok(s.lsblk())
	case c.Equal(sysexec.FindmntJSON()):
		return ok(s.findmnt())
	case c.Equal(sysexec.ZpoolListJSON()):
		return ok(s.zpoolList())
	case c.Equal(sysexec.ZpoolStatusJSON()):
		return ok(s.zpoolStatus())
	case c.Equal(sysexec.ZpoolVersion()):
		return sysexec.Result{Stdout: []byte("zfs-2.3.2-1\nzfs-kmod-2.3.2-1\n")}, nil
	case c.Equal(sysexec.UdevSettle()):
		return sysexec.Result{}, nil
	case c.Program() == sysexec.Wipefs && len(args) == 3 && args[0] == "--no-act":
		return s.wipefsScan(args[2])
	case c.Program() == sysexec.Wipefs && len(args) == 2 && args[0] == "--all":
		return s.wipefsAll(args[1])
	case c.Program() == sysexec.Smartctl && slices.Contains(args, "--all"):
		return s.smartctl(args[len(args)-1])
	case c.Program() == sysexec.Zpool && len(args) > 0 && args[0] == "create":
		return s.zpoolCreate(args[1:])
	case c.Program() == sysexec.Zpool && len(args) == 2 && args[0] == "destroy":
		return s.zpoolDestroy(args[1])
	}
	if res, err, handled := s.runMore(c, args); handled {
		return res, err
	}
	return sysexec.Result{ExitCode: 127}, fmt.Errorf("fakesys: unbekannter Befehl %s", c)
}

func ok(v any) (sysexec.Result, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return sysexec.Result{}, err
	}
	return sysexec.Result{Stdout: b}, nil
}

func fail(code int, msg string) (sysexec.Result, error) {
	return sysexec.Result{ExitCode: code, Stderr: []byte(msg)},
		&sysexec.ExitError{Cmd: "fakesys", Code: code, Stderr: msg}
}

func (s *System) byID(id string) *Disk {
	for _, d := range s.disks {
		if d.ByID() == id {
			return d
		}
	}
	return nil
}

func nul(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func (s *System) lsblk() any {
	var top []any
	for _, d := range s.disks {
		pt := ""
		if len(s.parts(d)) > 0 {
			pt = "gpt"
		}
		node := map[string]any{
			"name": d.Kernel, "kname": d.Kernel, "path": d.Kernel, "maj:min": d.MajMin,
			"type": "disk", "size": d.Size, "ro": false, "rm": false, "rota": !d.SSD,
			"hotplug": false, "tran": "sata", "serial": nul(d.Serial), "wwn": nil,
			"model": nul(d.Model), "vendor": nil, "pttype": nul(pt), "fstype": nil,
			"label": nil, "uuid": nil, "mountpoints": []any{nil}, "pkname": nil,
		}
		maj, min := splitMajMin(d.MajMin)
		var kids []any
		for i, p := range s.parts(d) {
			mp := []any{nil}
			if p.mount != "" {
				mp = []any{p.mount}
			}
			kids = append(kids, map[string]any{
				"name": p.kernel, "kname": p.kernel, "path": p.kernel,
				"maj:min": fmt.Sprintf("%s:%d", maj, min+i+1), "type": "part", "size": p.size,
				"ro": false, "rm": false, "rota": !d.SSD, "hotplug": false, "tran": nil,
				"serial": nil, "wwn": nil, "model": nil, "vendor": nil, "pttype": nul(pt),
				"fstype": nul(p.fstype), "label": nul(p.label), "uuid": nil,
				"mountpoints": mp, "pkname": d.Kernel,
			})
		}
		if kids != nil {
			node["children"] = kids
		}
		top = append(top, node)
	}
	return map[string]any{"blockdevices": top}
}

func splitMajMin(mm string) (string, int) {
	maj, min, _ := strings.Cut(mm, ":")
	var n int
	_, _ = fmt.Sscanf(min, "%d", &n)
	return maj, n
}

func (s *System) findmnt() any {
	var fs []any
	for _, d := range s.disks {
		maj, min := splitMajMin(d.MajMin)
		for i, p := range s.parts(d) {
			if p.mount != "" {
				fs = append(fs, map[string]any{"target": p.mount, "source": p.kernel,
					"fstype": p.fstype, "maj:min": fmt.Sprintf("%s:%d", maj, min+i+1)})
			}
		}
	}
	for i, name := range slices.Sorted(maps.Keys(s.pools)) {
		fs = append(fs, map[string]any{"target": sysexec.MountRoot + name, "source": name,
			"fstype": "zfs", "maj:min": fmt.Sprintf("0:%d", 40+i)})
	}
	return map[string]any{"filesystems": fs}
}

var outputVersion = map[string]any{"command": "zpool", "vers_major": 0, "vers_minor": 1}

func (s *System) poolSize(p *pool) uint64 {
	var total uint64
	for _, v := range p.vdevs {
		var smallest uint64
		for _, id := range v.Disks {
			if d := s.byID(string(id)); d != nil && (smallest == 0 || d.Size < smallest) {
				smallest = d.Size
			}
		}
		n := uint64(len(v.Disks))
		switch v.Kind {
		case sysexec.VdevMirror:
			total += smallest
		case sysexec.VdevRaidZ1:
			total += smallest * (n - 1)
		case sysexec.VdevRaidZ2:
			total += smallest * (n - 2)
		default:
			total += smallest * n
		}
	}
	return total
}

func (s *System) zpoolList() any {
	prop := func(v any) map[string]any {
		return map[string]any{"value": v, "source": map[string]any{"type": "NONE", "data": "-"}}
	}
	pools := map[string]any{}
	for name, p := range s.pools {
		size := s.poolSize(p)
		used := s.usedIn(name)
		if used > size {
			used = size
		}
		pools[name] = map[string]any{"name": name, "type": "POOL", "state": "ONLINE", "properties": map[string]any{
			"size": prop(size), "allocated": prop(used), "free": prop(size - used),
			"fragmentation": prop("0%"), "capacity": prop(0), "health": prop("ONLINE"),
		}}
	}
	return map[string]any{"output_version": outputVersion, "pools": pools}
}

func (s *System) zpoolStatus() any {
	pools := map[string]any{}
	for name, p := range s.pools {
		top := map[string]any{}
		for i, v := range p.vdevs {
			leaves := map[string]any{}
			for _, id := range v.Disks {
				leaf := string(id) + "-part1"
				leaves[leaf] = map[string]any{"name": leaf, "vdev_type": "disk", "path": leaf,
					"guid": guidOf(string(id)), "state": "ONLINE", "read_errors": 0, "write_errors": 0,
					"checksum_errors": 0}
			}
			if v.Kind == sysexec.VdevSingle {
				maps.Copy(top, leaves)
				continue
			}
			vn := fmt.Sprintf("%s-%d", v.Kind, i)
			top[vn] = map[string]any{"name": vn, "vdev_type": strings.TrimRight(string(v.Kind), "12"),
				"guid": guidOf(name + "/" + vn), "state": "ONLINE", "read_errors": 0, "write_errors": 0, "checksum_errors": 0, "vdevs": leaves}
		}
		entry := map[string]any{"name": name, "state": "ONLINE", "pool_guid": fmt.Sprint(len(name) * 7919),
			"error_count": "0", "vdevs": map[string]any{name: map[string]any{
				"name": name, "vdev_type": "root", "state": "ONLINE", "vdevs": top,
			}}}
		if sc := s.scanStats(p); sc != nil {
			entry["scan_stats"] = sc
		}
		pools[name] = entry
	}
	return map[string]any{"output_version": outputVersion, "pools": pools}
}

func (s *System) wipefsScan(id string) (sysexec.Result, error) {
	d := s.byID(id)
	if d == nil {
		return fail(1, "wipefs: "+id+": No such file or directory")
	}
	var sigs []any
	switch {
	case d.System || d.FSType != "" || d.pool != "":
		sigs = append(sigs, map[string]any{"device": d.Kernel, "offset": "0x200", "type": "gpt",
			"uuid": nil, "label": nil})
	default:
		return sysexec.Result{}, nil
	}
	return ok(map[string]any{"signatures": sigs})
}

func (s *System) wipefsAll(id string) (sysexec.Result, error) {
	d := s.byID(id)
	if d == nil {
		return fail(1, "wipefs: "+id+": No such file or directory")
	}
	if d.System {
		return fail(1, "wipefs: "+id+": probing initialization failed: Device or resource busy")
	}
	if _, used := s.pools[d.pool]; used {
		return fail(1, "wipefs: "+id+": Device or resource busy")
	}
	d.FSType, d.Label, d.pool = "", "", ""
	return sysexec.Result{}, nil
}

func (s *System) smartctl(id string) (sysexec.Result, error) {
	d := s.byID(id)
	if d == nil {
		return ok(map[string]any{"json_format_version": []int{1, 0},
			"smartctl": map[string]any{"exit_status": 2, "messages": []any{
				map[string]any{"string": "Smartctl open device: " + id + " failed: No such device", "severity": "error"},
			}}})
	}
	rpm := 5400
	if d.SSD {
		rpm = 0
	}
	return ok(map[string]any{
		"json_format_version": []int{1, 0},
		"smartctl":            map[string]any{"exit_status": 0},
		"device":              map[string]any{"protocol": "ATA"},
		"model_name":          d.Model, "serial_number": d.Serial, "firmware_version": "FAKE1",
		"user_capacity":     map[string]any{"bytes": d.Size},
		"rotation_rate":     rpm,
		"smart_support":     map[string]any{"available": true, "enabled": true},
		"smart_status":      map[string]any{"passed": true},
		"temperature":       map[string]any{"current": 34},
		"power_on_time":     map[string]any{"hours": 1234},
		"power_cycle_count": 56,
	})
}

func (s *System) zpoolCreate(args []string) (sysexec.Result, error) {
	// Optionen überspringen: -f, -o x, -O x, -m x.
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		if args[i] == "-f" {
			i++
			continue
		}
		i += 2
	}
	if i >= len(args) {
		return fail(2, "zpool create: Pool-Name fehlt")
	}
	name := args[i]
	if _, exists := s.pools[name]; exists {
		return fail(1, "cannot create '"+name+"': pool already exists")
	}
	var vdevs []sysexec.Vdev
	for _, a := range args[i+1:] {
		if !strings.HasPrefix(a, "/") {
			vdevs = append(vdevs, sysexec.Vdev{Kind: sysexec.VdevKind(a)})
			continue
		}
		if len(vdevs) == 0 || (vdevs[len(vdevs)-1].Kind == sysexec.VdevSingle) {
			vdevs = append(vdevs, sysexec.Vdev{Kind: sysexec.VdevSingle})
		}
		vdevs[len(vdevs)-1].Disks = append(vdevs[len(vdevs)-1].Disks, sysexec.ByID(a))
	}
	for _, v := range vdevs {
		for _, id := range v.Disks {
			d := s.byID(string(id))
			if d == nil {
				return fail(1, "cannot open '"+string(id)+"': no such device")
			}
			if d.System || d.FSType != "" || d.pool != "" {
				return fail(1, "invalid vdev specification: "+string(id)+" contains a filesystem")
			}
		}
	}
	for _, v := range vdevs {
		for _, id := range v.Disks {
			s.byID(string(id)).pool = name
		}
	}
	s.pools[name] = &pool{name: name, vdevs: vdevs}
	s.datasets[name] = &dataset{name: name, managed: true}
	return sysexec.Result{}, nil
}

func (s *System) zpoolDestroy(name string) (sysexec.Result, error) {
	if _, okp := s.pools[name]; !okp {
		return fail(1, "cannot open '"+name+"': no such pool")
	}
	delete(s.pools, name) // Kennung bleibt auf den Platten
	for k := range s.datasets {
		if k == name || strings.HasPrefix(k, name+"/") {
			delete(s.datasets, k)
		}
	}
	for k := range s.snapshots {
		if strings.HasPrefix(k, name+"/") || strings.HasPrefix(k, name+"@") {
			delete(s.snapshots, k)
		}
	}
	return sysexec.Result{}, nil
}

// Now ist die feste Zeit des simulierten Systems (für reproduzierbare Tests).
var Now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
