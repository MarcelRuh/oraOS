package zfs

import (
	"os"
	"reflect"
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
	if d, err := ParseDatasets([]byte("no datasets available")); err != nil || d != nil {
		t.Errorf("leer: %v %v", d, err)
	}
}
