package zfs

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseStatus(t *testing.T) {
	pools, err := ParseStatus(read(t, "status_two_pools.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(pools) != 2 {
		t.Fatalf("Pools = %d, erwartet 2", len(pools))
	}
	tank := pools["tank"]
	if tank.GUID != "13579246801357924680" {
		t.Errorf("GUID verliert Stellen: %q", tank.GUID)
	}
	if len(tank.Vdevs) != 1 || tank.Vdevs[0].Type != "mirror" || len(tank.Vdevs[0].Children) != 2 {
		t.Fatalf("Wurzel-vdev nicht aufgelöst: %+v", tank.Vdevs)
	}
	if got := tank.Vdevs[0].Children[1]; got.ReadErrors != 3 || got.ChecksumErrors != 7 {
		t.Errorf("Fehlerzähler falsch: %+v", got)
	}
	want := []string{
		"/dev/disk/by-id/ata-WDC_WD40EFRX_WD-AAA111-part1",
		"/dev/disk/by-id/ata-WDC_WD40EFRX_WD-BBB222-part1",
		"/dev/disk/by-id/nvme-Samsung_SSD_980_S1LOG-part1",
	}
	if got := tank.LeafPaths(); !reflect.DeepEqual(got, want) {
		t.Errorf("LeafPaths = %v", got)
	}
	r := pools["rpool"]
	if r.State != "DEGRADED" || r.Status == "" || r.GUID != "42" {
		t.Errorf("rpool falsch: %+v", r)
	}
	if got := r.LeafPaths(); !reflect.DeepEqual(got, []string{"/dev/sda3"}) {
		t.Errorf("rpool LeafPaths = %v", got)
	}
}

func TestParseStatusEmptyAndBroken(t *testing.T) {
	for _, in := range []string{"", "  \n", "no pools available\n", `{"output_version":{"command":"zpool status"},"pools":{}}`} {
		p, err := ParseStatus([]byte(in))
		if err != nil || len(p) != 0 {
			t.Errorf("%q: %v %v", in, p, err)
		}
	}
	for _, in := range []string{
		`{"pools":{}}`, // ohne output_version
		`{"output_version":{},"pools":{"a":null}}`,
		`not json`,
		`{"output_version":{},"pools":{"a":{"vdevs":{"a":{"read_errors":"x"}}}}}`,
	} {
		if _, err := ParseStatus([]byte(in)); err == nil {
			t.Errorf("%q: Fehler erwartet", in)
		}
	}
}

func TestParseStatusDepthLimit(t *testing.T) {
	v := `{"name":"leaf","path":"/dev/x"}`
	for i := 0; i < 12; i++ {
		v = `{"vdevs":{"x":` + v + `}}`
	}
	in := `{"output_version":{},"pools":{"a":{"vdevs":{"a":` + v + `}}}}`
	if _, err := ParseStatus([]byte(in)); err == nil {
		t.Error("zu tiefer Baum muss abgelehnt werden")
	}
}

func TestParsePoolList(t *testing.T) {
	m, err := ParsePoolList(read(t, "list_pools.json"))
	if err != nil {
		t.Fatal(err)
	}
	u := m["tank"]
	if u == nil || u.SizeBytes != 3985729650688 || u.AllocBytes != 1099511627776 ||
		u.Fragmentation != 3 || u.Capacity != 27 || u.Health != "ONLINE" {
		t.Fatalf("falsch: %+v", u)
	}
}

func TestParseDatasets(t *testing.T) {
	ds, err := ParseDatasets(read(t, "list_datasets.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 3 || ds[0].Name != "old/stuff" || ds[1].Name != "tank" || ds[2].Name != "tank/fotos" {
		t.Fatalf("Sortierung/Anzahl falsch: %+v", ds)
	}
	if ds[0].Pool != "old" || ds[0].Managed || ds[0].UsedBytes != 1000 {
		t.Errorf("old/stuff falsch: %+v", ds[0])
	}
	if !ds[2].Managed || ds[2].Mountpoint != "/mnt/tank/fotos" || ds[2].AvailBytes != 2000000000000 {
		t.Errorf("tank/fotos falsch: %+v", ds[2])
	}
	if ds[2].Unmounted {
		t.Error("tank/fotos ist eingehängt")
	}
	out := `{"output_version":{"command":"zfs list","vers_major":0,"vers_minor":1},"datasets":{"tank/a":{"name":"tank/a","type":"FILESYSTEM","pool":"tank","properties":{"mountpoint":{"value":"/mnt/tank/a"},"mounted":{"value":"no"}}}}}`
	if d, err := ParseDatasets([]byte(out)); err != nil || len(d) != 1 || !d[0].Unmounted {
		t.Errorf("nicht eingehängt: %+v %v", d, err)
	}
	// Ohne Angabe lieber nicht vertrauen: Sonst landet etwas auf der Systemplatte.
	out = strings.Replace(out, `,"mounted":{"value":"no"}`, "", 1)
	if d, err := ParseDatasets([]byte(out)); err != nil || len(d) != 1 || !d[0].Unmounted {
		t.Errorf("ohne Angabe: %+v %v", d, err)
	}
	if d, err := ParseDatasets([]byte("no datasets available")); err != nil || d != nil {
		t.Errorf("leer: %v %v", d, err)
	}
}

func TestParseScanAndGUID(t *testing.T) {
	in := []byte(`{"output_version":{"command":"zpool status"},"pools":{"p":{"name":"p","state":"ONLINE",
	"scan_stats":{"function":"SCRUB","state":"SCANNING","start_time":1700000000,"end_time":0,"to_examine":1000,"examined":400,"issued":250,"errors":0},
	"vdevs":{"p":{"name":"p","vdev_type":"root","guid":"1","vdevs":{"raidz1-0":{"name":"raidz1-0","vdev_type":"raidz","guid":"77","vdevs":{
	"/dev/disk/by-id/ata-X_S1-part1":{"name":"/dev/disk/by-id/ata-X_S1-part1","vdev_type":"disk","guid":"18446744073709551615","path":"/dev/disk/by-id/ata-X_S1-part1","state":"ONLINE"}}}}}}}}}`)
	pools, err := ParseStatus(in)
	if err != nil {
		t.Fatal(err)
	}
	p := pools["p"]
	if p.Scan == nil || p.Scan.Function != "scrub" || p.Scan.State != "scanning" || p.Scan.Progress != 0.25 || p.Scan.StartUnix != 1700000000 {
		t.Fatalf("Scan falsch: %+v", p.Scan)
	}
	if v := p.FindByGUID("18446744073709551615"); v == nil || v.Path != "/dev/disk/by-id/ata-X_S1-part1" {
		t.Fatalf("GUID nicht gefunden: %+v", v)
	}
	if v := p.FindByGUID("77"); v == nil || v.Name != "raidz1-0" {
		t.Fatal("Gruppe nicht per GUID gefunden")
	}
	if l := p.Leaves(); len(l) != 1 {
		t.Fatalf("Blätter = %d", len(l))
	}
	// Klartext-Zeiten (ohne --json-int) werden ignoriert, nicht abgelehnt.
	in2 := []byte(`{"output_version":{},"pools":{"q":{"name":"q","scan_stats":{"function":"RESILVER","state":"FINISHED","start_time":"Mon Dec  1 00:00:00 2025","errors":"0"},"vdevs":{}}}}`)
	pools, err = ParseStatus(in2)
	if err != nil {
		t.Fatal(err)
	}
	if s := pools["q"].Scan; s == nil || s.Progress != 1 || s.StartUnix != 0 {
		t.Fatalf("Scan q falsch: %+v", s)
	}
	in3 := []byte(`{"output_version":{},"pools":{"r":{"name":"r","scan_stats":{"function":"NONE","state":"NONE"},"vdevs":{}}}}`)
	pools, _ = ParseStatus(in3)
	if pools["r"].Scan != nil {
		t.Fatal("NONE-Scan muss nil sein")
	}
}

func TestParseSnapshotsAndDatasetProps(t *testing.T) {
	in := []byte(`{"output_version":{"command":"zfs list"},"datasets":{
	"tank/a@oraos-auto-daily-20250101-0000":{"name":"tank/a@oraos-auto-daily-20250101-0000","properties":{"used":{"value":10},"creation":{"value":1735689600}}},
	"tank/a@vorher":{"name":"tank/a@vorher","properties":{"used":{"value":"20"},"creation":{"value":"1735600000"}}}}}`)
	s, err := ParseSnapshots(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 2 || s[0].Label != "vorher" || s[1].UsedBytes != 10 || s[1].Dataset != "tank/a" {
		t.Fatalf("Schnappschüsse falsch: %+v", s)
	}
	ds := []byte(`{"output_version":{},"datasets":{"tank/b":{"name":"tank/b","properties":{"quota":{"value":5000},"compressratio":{"value":"1.53"},"org.oraos:kind":{"value":"folder"}}},
	"tank/c":{"name":"tank/c","properties":{"quota":{"value":0},"compressratio":{"value":"1.00x"},"org.oraos:kind":{"value":"-"}}}}}`)
	d, err := ParseDatasets(ds)
	if err != nil {
		t.Fatal(err)
	}
	if d[0].QuotaBytes != 5000 || d[0].CompressRatio != 1.53 || d[0].Kind != "folder" || d[1].Kind != "" || d[1].CompressRatio != 1 {
		t.Fatalf("Eigenschaften falsch: %+v", d)
	}
}
