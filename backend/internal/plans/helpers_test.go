package plans

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/disks"
	"oraos/internal/store"
	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

const by = "/dev/disk/by-id/"

// Das Testsystem: sda ist die Systemplatte, sdb und sdc sind leer, auf sdd
// liegt eine NTFS-Partition, sde gehört zum importierten Pool "tank".
const (
	linkSys = by + "ata-Samsung_SSD_870_EVO_500GB_S1SYS0001"
	linkB   = by + "ata-WDC_WD40EFRX-68N32N0_WD-BBB222"
	linkC   = by + "ata-WDC_WD40EFRX-68N32N0_WD-CCC333"
	linkD   = by + "ata-WDC_WD40EFRX-68N32N0_WD-DDD444"
	linkE   = by + "ata-WDC_WD40EFRX-68N32N0_WD-EEE555"
)

const size4TB = 4_000_787_030_016

// leafGUID ist die GUID von sde1 im Pool "tank".
const leafGUID = "1234567890123456789"

// dv beschreibt ein Gerät für den lsblk-Nachbau (wie in internal/disks).
type dv struct {
	Name, Type, MajMin               string
	Size                             uint64
	Serial, Model, PTType, FSType, L string
	Rota                             bool
	Mounts                           []string
	Kids                             []dv
}

func (d dv) toJSON() map[string]any {
	str := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	mp := []any{nil}
	if len(d.Mounts) > 0 {
		mp = nil
		for _, m := range d.Mounts {
			mp = append(mp, m)
		}
	}
	m := map[string]any{
		"name": d.Name, "kname": d.Name, "path": d.Name, "maj:min": d.MajMin,
		"type": d.Type, "size": d.Size, "ro": false, "rm": false, "rota": d.Rota,
		"hotplug": false, "tran": "sata", "serial": str(d.Serial), "wwn": nil,
		"model": str(d.Model), "vendor": nil, "pttype": str(d.PTType), "fstype": str(d.FSType),
		"label": str(d.L), "uuid": nil, "mountpoints": mp, "pkname": nil,
	}
	if d.Type != "disk" {
		m["tran"] = nil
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

// system liefert die lsblk-Ausgabe; serialB ersetzt die Seriennummer von
// sdb (Plattentausch).
func system(serialB string) []byte {
	return systemWithSizeD(serialB, size4TB)
}

func systemWithSizeD(serialB string, sizeD uint64) []byte {
	wd := func(name, mm, serial string, kids ...dv) dv {
		d := dv{Name: name, Type: "disk", MajMin: mm, Size: size4TB, Serial: serial,
			Model: "WDC WD40EFRX-68N32N0", Rota: true, Kids: kids}
		return d
	}
	sdd := wd("/dev/sdd", "8:48", "WD-DDD444",
		dv{Name: "/dev/sdd1", Type: "part", MajMin: "8:49", Size: 2_000_000_000_000, FSType: "ntfs", L: "Backup"})
	sdd.PTType = "dos"
	sdd.Size = sizeD
	sde := wd("/dev/sde", "8:64", "WD-EEE555",
		dv{Name: "/dev/sde1", Type: "part", MajMin: "8:65", Size: 4_000_000_000_000, FSType: "zfs_member", L: "tank"},
		dv{Name: "/dev/sde9", Type: "part", MajMin: "8:73", Size: 8_388_608})
	sde.PTType = "gpt"
	devs := []dv{
		{Name: "/dev/sda", Type: "disk", MajMin: "8:0", Size: 500_107_862_016, Serial: "S1SYS0001",
			Model: "Samsung SSD 870 EVO 500GB", PTType: "gpt", Kids: []dv{
				{Name: "/dev/sda1", Type: "part", MajMin: "8:1", Size: 536_870_912, FSType: "vfat", Mounts: []string{"/boot/efi"}},
				{Name: "/dev/sda2", Type: "part", MajMin: "8:2", Size: 490_000_000_000, FSType: "ext4", Mounts: []string{"/"}},
			}},
		wd("/dev/sdb", "8:16", serialB),
		wd("/dev/sdc", "8:32", "WD-CCC333"),
		sdd, sde,
	}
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

var links = map[string]string{
	linkSys:            "/dev/sda",
	linkSys + "-part1": "/dev/sda1",
	linkSys + "-part2": "/dev/sda2",
	linkB:              "/dev/sdb",
	linkC:              "/dev/sdc",
	linkD:              "/dev/sdd",
	linkD + "-part1":   "/dev/sdd1",
	linkE:              "/dev/sde",
	linkE + "-part1":   "/dev/sde1",
}

func findmnt() []byte {
	b, _ := json.Marshal(map[string]any{"filesystems": []any{
		map[string]any{"target": "/", "source": "/dev/sda2", "fstype": "ext4", "maj:min": "8:2"},
		map[string]any{"target": "/boot/efi", "source": "/dev/sda1", "fstype": "vfat", "maj:min": "8:1"},
		map[string]any{"target": "/mnt/tank", "source": "tank", "fstype": "zfs", "maj:min": "0:40"},
	}})
	return b
}

func zpoolStatus() []byte {
	leaf := linkE + "-part1"
	b, _ := json.Marshal(map[string]any{
		"output_version": map[string]any{"command": "zpool status", "vers_major": 0, "vers_minor": 1},
		"pools": map[string]any{"tank": map[string]any{
			"name": "tank", "state": "ONLINE", "pool_guid": 1,
			"vdevs": map[string]any{"tank": map[string]any{
				"name": "tank", "vdev_type": "root", "state": "ONLINE",
				"vdevs": map[string]any{leaf: map[string]any{
					"name": leaf, "vdev_type": "disk", "path": leaf, "state": "ONLINE", "guid": leafGUID,
				}},
			}},
		}},
	})
	return b
}

func zpoolList(names ...string) []byte {
	pools := map[string]any{}
	prop := func(v uint64) map[string]any {
		return map[string]any{"value": v, "source": map[string]any{"type": "NONE", "data": "-"}}
	}
	for _, n := range names {
		pools[n] = map[string]any{"name": n, "type": "POOL", "state": "ONLINE", "properties": map[string]any{
			"size": prop(size4TB), "allocated": prop(0), "free": prop(size4TB),
		}}
	}
	b, _ := json.Marshal(map[string]any{
		"output_version": map[string]any{"command": "zpool list", "vers_major": 0, "vers_minor": 1},
		"pools":          pools,
	})
	return b
}

const noSwap = "Filename\t\t\t\tType\t\tSize\t\tUsed\t\tPriority\n"

// world beantwortet lsblk und zpool list aus einem veränderbaren Zustand;
// alles andere (vor allem die verändernden Befehle) geht an den Fake.
type world struct {
	*sysexectest.Fake
	mu     sync.Mutex
	nLsblk int
	lsblk  func(n int) []byte // n = laufende Nummer des lsblk-Aufrufs
	pools  []string
}

func (w *world) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	switch c.String() {
	case sysexec.LsblkJSON().String():
		if err := sysexec.Authorize(ctx, c); err != nil {
			return sysexec.Result{}, err
		}
		w.mu.Lock()
		w.nLsblk++
		n, f := w.nLsblk, w.lsblk
		w.mu.Unlock()
		return sysexec.Result{Stdout: f(n)}, nil
	case sysexec.ZpoolListJSON().String():
		if err := sysexec.Authorize(ctx, c); err != nil {
			return sysexec.Result{}, err
		}
		w.mu.Lock()
		ps := slices.Clone(w.pools)
		w.mu.Unlock()
		return sysexec.Result{Stdout: zpoolList(ps...)}, nil
	}
	return w.Fake.Run(ctx, c)
}

// swapAt tauscht sdb ab dem n-ten lsblk-Aufruf gegen eine andere Platte.
func (w *world) swapAt(n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lsblk = func(i int) []byte {
		if i >= n {
			return system("WD-ZZZ999")
		}
		return system("WD-BBB222")
	}
}

func (w *world) setPools(names ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pools = names
}

type env struct {
	t     *testing.T
	st    *store.Store
	w     *world
	svc   *Service
	admin Actor

	mu   sync.Mutex
	busy map[string]bool
	jobs []store.Job
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	f := sysexectest.New()
	f.On(sysexec.FindmntJSON(), sysexectest.Response{Stdout: findmnt()})
	f.On(sysexec.ZpoolStatusJSON(), sysexectest.Response{Stdout: zpoolStatus()})
	for l := range links {
		id, err := sysexec.ParseByID(l)
		if err != nil {
			continue // Partitionen
		}
		c, _ := sysexec.WipefsScan(id)
		r := sysexectest.Response{}
		if l == linkD {
			r.Stdout = []byte(`{"signatures":[{"device":"/dev/sdd","offset":"0x1fe","type":"dos","uuid":null,"label":null}]}`)
		}
		f.On(c, r)
	}
	w := &world{Fake: f, pools: []string{"tank"}}
	w.swapAt(1 << 30)

	scanner := &disks.Scanner{
		Run: w,
		ReadFile: func(p string) ([]byte, error) {
			if p != "/proc/swaps" {
				return nil, fmt.Errorf("unerwartete Datei %s", p)
			}
			return []byte(noSwap), nil
		},
		ByIDLinks: func() (map[string]string, error) { return maps.Clone(links), nil },
		Resolve: func(p string) (string, error) {
			if r, ok := links[p]; ok {
				return r, nil
			}
			return "", fmt.Errorf("kein Link: %s", p)
		},
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	}
	e := &env{t: t, st: st, w: w, busy: map[string]bool{}}
	e.svc = &Service{
		Store: st, Disks: scanner, Run: w,
		MountpointBusy: func(p string) (bool, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.busy[p], nil
		},
		OnJob: func(j store.Job) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.jobs = append(e.jobs, j)
		},
	}
	e.admin = e.user("admin", true)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := e.svc.Wait(ctx); err != nil {
			t.Errorf("Aufträge laufen noch: %v", err)
		}
		if _, err := st.VerifyAudit(context.Background()); err != nil {
			t.Errorf("Audit-Kette kaputt: %v", err)
		}
	})
	return e
}

// user legt einen Nutzer mit Sitzung an.
func (e *env) user(name string, admin bool) Actor {
	e.t.Helper()
	role := store.RoleUser
	if admin {
		role = store.RoleAdmin
	}
	u, err := e.st.CreateUser(context.Background(), name, "x", role)
	if err != nil {
		e.t.Fatal(err)
	}
	a := Actor{UserID: u.ID, UserName: u.Name, IP: "127.0.0.1", Admin: admin}
	return e.session(a)
}

// session gibt demselben Nutzer eine neue Sitzung.
func (e *env) session(a Actor) Actor {
	e.t.Helper()
	tok := make([]byte, 32)
	_, _ = rand.Read(tok)
	u, err := e.st.UserByID(context.Background(), a.UserID)
	if err != nil {
		e.t.Fatal(err)
	}
	s, err := e.st.CreateSession(context.Background(), tok, u, "csrf", a.IP, "test", 3600, 86400)
	if err != nil {
		e.t.Fatal(err)
	}
	a.SessionID = s.ID
	return a
}

func (e *env) preview(a Actor, name, kind string, ids ...string) (*Preview, error) {
	return e.svc.PreviewPoolCreate(context.Background(), a, PoolCreateParams{Name: name, Layout: kind, Disks: ids})
}

func (e *env) mustPreview(name, kind string, ids ...string) (*Preview, PoolCreateSummary) {
	e.t.Helper()
	pv, err := e.preview(e.admin, name, kind, ids...)
	if err != nil {
		e.t.Fatalf("Vorschau: %v", err)
	}
	var sum PoolCreateSummary
	if err := json.Unmarshal(pv.Summary, &sum); err != nil {
		e.t.Fatal(err)
	}
	if d := e.w.Destructive(); len(d) > 0 {
		e.t.Fatalf("Vorschau hat verändernde Befehle ausgeführt: %v", d)
	}
	return pv, sum
}

// planCmds liefert die gespeicherten Befehle eines Plans.
func (e *env) planCmds(id string) []sysexec.Cmd {
	e.t.Helper()
	p, err := e.st.PlanByID(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	cmds, _, err := decodePlan(p)
	if err != nil {
		e.t.Fatal(err)
	}
	return cmds
}

// allow lässt die Befehle eines Plans im Fake erfolgreich laufen.
func (e *env) allow(id string) []sysexec.Cmd {
	cmds := e.planCmds(id)
	for _, c := range cmds {
		e.w.On(c, sysexectest.Response{})
	}
	return cmds
}

func (e *env) execute(a Actor, id, confirm string) (store.Job, error) {
	return e.svc.Execute(context.Background(), a, id, confirm)
}

func (e *env) plan(id string) store.Plan {
	e.t.Helper()
	p, err := e.st.PlanByID(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

// waitJob wartet, bis der Auftrag fertig ist und seine Sperren frei sind.
func (e *env) waitJob(id string) store.Job {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j, err := e.st.JobByID(context.Background(), id)
		if err != nil {
			e.t.Fatal(err)
		}
		if (j.State == store.JobDone || j.State == store.JobFailed) && e.svc.locks.size() == 0 {
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatalf("Auftrag %s wurde nicht fertig", id)
	return store.Job{}
}

// events liefert die Audit-Ereignisse eines Plans in zeitlicher Folge.
func (e *env) events(planID string) []string {
	e.t.Helper()
	list, err := e.st.AuditList(context.Background(), 0, 500)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].PlanID == planID {
			out = append(out, list[i].Event)
		}
	}
	return out
}

func (e *env) auditEntries(planID, event string) []store.AuditEntry {
	e.t.Helper()
	list, err := e.st.AuditList(context.Background(), 0, 500)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []store.AuditEntry
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].PlanID == planID && list[i].Event == event {
			out = append(out, list[i])
		}
	}
	return out
}

func wantCode(t *testing.T, err error, code string) *Error {
	t.Helper()
	if err == nil {
		t.Fatalf("Fehler %q erwartet, aber kein Fehler", code)
	}
	pe := AsError(err)
	if pe.Code != code {
		t.Fatalf("Code %q (%v), erwartet %q", pe.Code, err, code)
	}
	return pe
}

func strs(cmds []sysexec.Cmd, onlyDestructive bool) []string {
	var out []string
	for _, c := range cmds {
		if !onlyDestructive || c.Destructive() {
			out = append(out, c.String())
		}
	}
	return out
}

func contains(list []string, part string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return strings.Contains(s, part) })
}

func (l *lockTable) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.held)
}
