package plans

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"oraos/internal/disks"
	"oraos/internal/store"
	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
	"oraos/internal/zfs"
)

const (
	// linkGone ist eine ausgefallene Platte: ZFS kennt sie noch, im System
	// steckt sie nicht mehr.
	linkGone  = by + "ata-WDC_WD40EFRX-68N32N0_WD-FFF666"
	size3TB   = 3_000_592_982_016
	min4TB    = 3_985_734_369_280 // rep_dev_size einer 4-TB-Platte im Spiegel
	partnerID = "2222222222222222222"
)

// leafJSON baut ein Gerät für zpool status; minSize 0 lässt rep_dev_size weg.
func leafJSON(guid, path, state string, minSize uint64) map[string]any {
	m := map[string]any{"name": path, "vdev_type": "disk", "path": path, "state": state, "guid": guid}
	if minSize > 0 {
		m["rep_dev_size"] = minSize
	}
	return m
}

// tankStatus ist zpool status für den Pool "tank" mit einem Spiegel.
func tankStatus(t *testing.T, leaves ...map[string]any) []byte {
	t.Helper()
	vdevs := map[string]any{}
	for _, l := range leaves {
		vdevs[l["name"].(string)] = l
	}
	b, err := json.Marshal(map[string]any{
		"output_version": map[string]any{"command": "zpool status", "vers_major": 0, "vers_minor": 1},
		"pools": map[string]any{"tank": map[string]any{
			"name": "tank", "state": "DEGRADED", "pool_guid": 1,
			"vdevs": map[string]any{"tank": map[string]any{
				"name": "tank", "vdev_type": "root", "state": "DEGRADED",
				"vdevs": map[string]any{"mirror-0": map[string]any{
					"name": "mirror-0", "vdev_type": "mirror", "state": "DEGRADED", "guid": "3", "vdevs": vdevs,
				}},
			}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// goneStatus: Spiegel, dessen eine Platte fehlt; die andere ist sde.
func goneStatus(t *testing.T, minSize uint64) []byte {
	t.Helper()
	return tankStatus(t,
		leafJSON(leafGUID, linkGone+"-part1", "UNAVAIL", minSize),
		leafJSON(partnerID, linkE+"-part1", "ONLINE", minSize))
}

// systemSizes ist das Testsystem mit anderen Plattengrößen; ohne nennt
// Platten, die nicht mehr da sind.
func systemSizes(t *testing.T, sizes map[string]uint64, ohne ...string) []byte {
	t.Helper()
	var out struct {
		Devs []map[string]any `json:"blockdevices"`
	}
	if err := json.Unmarshal(system("WD-BBB222"), &out); err != nil {
		t.Fatal(err)
	}
	out.Devs = slices.DeleteFunc(out.Devs, func(d map[string]any) bool {
		return slices.Contains(ohne, d["name"].(string))
	})
	for _, d := range out.Devs {
		if n, ok := sizes[d["name"].(string)]; ok {
			d["size"] = n
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// setTank legt fest, was lsblk und zpool status ab jetzt melden.
func (e *env) setTank(lsblk, status []byte) {
	e.w.mu.Lock()
	e.w.lsblk = func(int) []byte { return lsblk }
	e.w.mu.Unlock()
	e.w.On(sysexec.ZpoolStatusJSON(), sysexectest.Response{Stdout: status})
}

func (e *env) wantUntouched() {
	e.t.Helper()
	if d := e.w.Destructive(); len(d) > 0 {
		e.t.Fatalf("verändernde Befehle ausgeführt: %v", d)
	}
}

func TestPoolReplaceSize(t *testing.T) {
	t.Parallel()
	replace := func(id string) string { return "zpool replace tank " + leafGUID + " " + id }
	tests := []struct {
		name    string
		sizes   map[string]uint64
		status  []byte
		newDisk string
		cmds    []string // Teile der erwarteten Befehle; leer = Ablehnung
		msg     string   // Teil der Meldung bei Ablehnung
	}{
		{name: "alte fehlt, Ersatz reicht",
			status: goneStatus(t, min4TB), newDisk: linkB, cmds: []string{replace(linkB)}},
		{name: "alte fehlt, Ersatz mit Daten reicht",
			status: goneStatus(t, min4TB), newDisk: linkD, cmds: []string{"wipefs", replace(linkD)}},
		{name: "alte fehlt, Ersatz mit Daten zu klein", sizes: map[string]uint64{"/dev/sdd": size3TB},
			status: goneStatus(t, min4TB), newDisk: linkD, msg: "zu klein"},
		{name: "alte fehlt, Ersatz genau groß genug", sizes: map[string]uint64{"/dev/sdd": min4TB + replaceReserve},
			status: goneStatus(t, min4TB), newDisk: linkD, cmds: []string{"wipefs", replace(linkD)}},
		{name: "alte fehlt, Ersatz einen Sektor zu klein", sizes: map[string]uint64{"/dev/sdd": min4TB + replaceReserve - 512},
			status: goneStatus(t, min4TB), newDisk: linkD, msg: "zu klein"},
		{name: "alte fehlt, neue meldet keine Größe", sizes: map[string]uint64{"/dev/sdd": 0},
			status: goneStatus(t, min4TB), newDisk: linkD},
		// Der heile Partner (4 TB) ist kein Maßstab, auch wenn er da ist.
		{name: "alte fehlt, Mindestgröße unbekannt",
			status: goneStatus(t, 0), newDisk: linkD, msg: "keine Mindestgröße"},
		{name: "alte fehlt, nur Platz der Kennungen gemeldet",
			status: goneStatus(t, 4_718_592), newDisk: linkD, msg: "keine Mindestgröße"},
		{name: "alte defekt mit 0 Bytes, Ersatz zu klein", sizes: map[string]uint64{"/dev/sde": 0, "/dev/sdd": size3TB},
			status: tankStatus(t, leafJSON(leafGUID, linkE+"-part1", "FAULTED", min4TB)), newDisk: linkD, msg: "zu klein"},
		{name: "alte defekt mit 0 Bytes, Mindestgröße unbekannt", sizes: map[string]uint64{"/dev/sde": 0},
			status: tankStatus(t, leafJSON(leafGUID, linkE+"-part1", "FAULTED", 0)), newDisk: linkD, msg: "keine Mindestgröße"},
		// /dev/sdc1 war die alte 4-TB-Platte; heute heißt eine 3-TB-Platte so.
		{name: "Kernel-Name neu vergeben", sizes: map[string]uint64{"/dev/sdc": size3TB, "/dev/sdd": size3TB},
			status: tankStatus(t, leafJSON(leafGUID, "/dev/sdc1", "UNAVAIL", min4TB)), newDisk: linkD, msg: "zu klein"},
		{name: "Kernel-Name offen, Ersatz reicht",
			status: tankStatus(t, leafJSON(leafGUID, "/dev/sde1", "ONLINE", 0)), newDisk: linkB, cmds: []string{replace(linkB)}},
		{name: "alte vorhanden, Rohgröße reicht aber Reserve fehlt",
			status: tankStatus(t, leafJSON(leafGUID, linkE+"-part1", "ONLINE", size4TB-16<<20)), newDisk: linkD, msg: "Reserve"},
		{name: "alte vorhanden, Ersatz kleiner", sizes: map[string]uint64{"/dev/sdd": size3TB},
			status: tankStatus(t, leafJSON(leafGUID, linkE+"-part1", "ONLINE", min4TB)), newDisk: linkD, msg: "kleiner als die alte"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.setTank(systemSizes(t, tt.sizes), tt.status)

			pv, err := e.svc.PreviewPoolReplace(context.Background(), e.admin,
				PoolReplaceParams{Pool: "tank", Old: leafGUID, New: tt.newDisk})
			e.wantUntouched()
			if len(tt.cmds) == 0 {
				if pv != nil {
					t.Fatalf("Plan trotz Ablehnung: %v", strs(e.planCmds(pv.ID), true))
				}
				if tt.msg == "" {
					if err == nil {
						t.Fatal("Fehler erwartet")
					}
					return
				}
				if pe := wantCode(t, err, CodeDiskTooSmall); !strings.Contains(pe.Message, tt.msg) {
					t.Errorf("Meldung %q, erwartet %q", pe.Message, tt.msg)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			cmds := strs(e.planCmds(pv.ID), true)
			if len(cmds) != len(tt.cmds) {
				t.Fatalf("Befehle %v, erwartet %v", cmds, tt.cmds)
			}
			for i, part := range tt.cmds {
				if !strings.Contains(cmds[i], part) {
					t.Errorf("Befehl %d ist %q, erwartet %q", i, cmds[i], part)
				}
			}
			if j := e.run(pv); j.State != store.JobDone {
				t.Fatalf("Auftrag %s: %s", j.State, j.Error)
			}
		})
	}
}

// Zwischen Vorschau und Bestätigung ändert sich die Lage. Der Ersatz sdd
// enthält Daten, die bei einer Ablehnung erhalten bleiben müssen.
func TestPoolReplaceRecheck(t *testing.T) {
	t.Parallel()
	present := tankStatus(t, leafJSON(leafGUID, linkE+"-part1", "ONLINE", 0))
	tests := []struct {
		name          string
		before, after []byte
		ohne          []string
		code          string // leer = läuft durch
	}{
		{name: "alte fällt aus, Mindestgröße unbekannt", before: present, ohne: []string{"/dev/sde"},
			after: tankStatus(t, leafJSON(leafGUID, linkE+"-part1", "UNAVAIL", 0)), code: CodeDiskTooSmall},
		{name: "alte fällt aus, Mindestgröße bekannt", before: present, ohne: []string{"/dev/sde"},
			after: tankStatus(t, leafJSON(leafGUID, linkE+"-part1", "UNAVAIL", min4TB))},
		{name: "alte bleibt sichtbar, Mindestgröße steigt", before: present,
			after: tankStatus(t, leafJSON(leafGUID, linkE+"-part1", "ONLINE", size4TB-16<<20)), code: CodeDiskTooSmall},
		{name: "Mindestgröße gestiegen", before: goneStatus(t, min4TB),
			after: goneStatus(t, size4TB), code: CodeDiskTooSmall},
		{name: "alte nicht mehr im Pool", before: goneStatus(t, min4TB),
			after: tankStatus(t, leafJSON(partnerID, linkE+"-part1", "ONLINE", min4TB)), code: CodeVdevNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.setTank(systemSizes(t, nil), tt.before)
			pv, err := e.svc.PreviewPoolReplace(context.Background(), e.admin,
				PoolReplaceParams{Pool: "tank", Old: leafGUID, New: linkD})
			if err != nil {
				t.Fatal(err)
			}
			if !contains(strs(e.planCmds(pv.ID), true), "wipefs") {
				t.Fatal("wipefs fehlt im Plan, der Test prüft sonst nichts")
			}

			e.setTank(systemSizes(t, nil, tt.ohne...), tt.after)
			if tt.code == "" {
				if j := e.run(pv); j.State != store.JobDone {
					t.Fatalf("Auftrag %s: %s", j.State, j.Error)
				}
				return
			}
			e.allow(pv.ID)
			_, err = e.execute(e.admin, pv.ID, pv.ConfirmText)
			wantCode(t, err, tt.code)
			e.wantUntouched()
			if ev := e.events(pv.ID); slices.Contains(ev, "started") {
				t.Errorf("Auftrag gestartet: %v", ev)
			}
		})
	}
}

func TestDiskOfLeaf(t *testing.T) {
	t.Parallel()
	inv := &disks.Inventory{Disks: []*disks.Disk{
		{ByID: by + "ata-A", DevPath: "/dev/sda"},
		{ByID: by + "ata-AA", DevPath: "/dev/sdaa"},
		{ByID: by + "nvme-1", DevPath: "/dev/nvme0n1"},
		{ByID: by + "nvme-10", DevPath: "/dev/nvme0n10"},
		{ByID: by + "ata-leer"},
	}}
	tests := []struct {
		path, state, want string
	}{
		{"/dev/sda", "ONLINE", by + "ata-A"},
		{"/dev/sda1", "DEGRADED", by + "ata-A"},
		{"/dev/sdaa1", "ONLINE", by + "ata-AA"},
		{"/dev/sdab1", "ONLINE", ""},
		{"/dev/nvme0n1p1", "ONLINE", by + "nvme-1"},
		{"/dev/nvme0n10p1", "ONLINE", by + "nvme-10"},
		{"/dev/nvme0n10", "ONLINE", by + "nvme-10"},
		{"/dev/nvme0n11p1", "ONLINE", ""},
		{"/dev/nvme0n1p", "ONLINE", ""},
		{"/dev/sda1", "UNAVAIL", ""},
		{"/dev/sda1", "FAULTED", ""},
		{"/dev/sda1", "", ""},
		{by + "ata-A-part1", "UNAVAIL", by + "ata-A"},
		{by + "ata-A", "ONLINE", by + "ata-A"},
		{by + "ata-AB-part1", "ONLINE", ""},
		{by + "ata-A-part1x", "ONLINE", ""},
		{by + "ata-A-part", "ONLINE", ""},
		{"", "ONLINE", ""},
	}
	for _, tt := range tests {
		t.Run(tt.path+" "+tt.state, func(t *testing.T) {
			t.Parallel()
			got := ""
			if d := diskOfLeaf(inv, &zfs.Vdev{Path: tt.path, State: tt.state}); d != nil {
				got = d.ByID
			}
			if got != tt.want {
				t.Errorf("Platte %q, erwartet %q", got, tt.want)
			}
		})
	}
}
