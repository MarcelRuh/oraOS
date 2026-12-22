package zfs

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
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

func TestParseMinDevSize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, field string
		want        uint64
	}{
		{"zahl", `,"rep_dev_size":3985734369280`, 3985734369280},
		{"zahl als text", `,"rep_dev_size":"3985734369280"`, 3985734369280},
		{"gerundet ist unbekannt", `,"rep_dev_size":"3.62T"`, 0},
		{"strich ist unbekannt", `,"rep_dev_size":"-"`, 0},
		{"null ist unbekannt", `,"rep_dev_size":null`, 0},
		{"feld fehlt", ``, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pools, err := ParseStatus([]byte(`{"output_version":{},"pools":{"p":{"name":"p","vdevs":{"p":{"name":"p","vdev_type":"root","vdevs":{
			"9":{"name":"9","vdev_type":"disk","guid":9,"state":"UNAVAIL"` + tt.field + `}}}}}}}`))
			if err != nil {
				t.Fatal(err)
			}
			v := pools["p"].FindByGUID("9")
			if v == nil || v.MinDevSize != tt.want {
				t.Fatalf("Gerät %+v, erwartet MinDevSize %d", v, tt.want)
			}
			// Die Größe ist intern und darf die API-Antwort nicht verändern.
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			if want := `{"name":"9","type":"disk","guid":"9","state":"UNAVAIL","readErrors":0,"writeErrors":0,"checksumErrors":0}`; string(b) != want {
				t.Errorf("JSON %s, erwartet %s", b, want)
			}
		})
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

// scanOf liest eine Prüfung aus zpool status: base, geändert um set
// (Wert nil = Feld fehlt).
func scanOf(t *testing.T, set map[string]any) *Scan {
	t.Helper()
	const mib = 1 << 20
	// Seit 1000 s laufender Scrub, 100 MiB/s, davor 50.000 MiB in einem
	// früheren Durchgang (Neustart dazwischen), 50.000 MiB übrig.
	stats := map[string]any{
		"function": "SCRUB", "state": "SCANNING", "start_time": 1766000000, "end_time": 0,
		"to_examine": 200000 * mib, "examined": 180000 * mib, "skipped": 0, "processed": 0, "errors": 0,
		"bytes_per_scan": 130000 * mib, "pass_start": 1766100000, "scrub_pause": 0, "scrub_spent_paused": 0,
		"issued_bytes_per_scan": 100000 * mib, "issued": 150000 * mib,
	}
	for k, v := range set {
		if _, ok := stats[k]; !ok {
			t.Fatalf("unbekanntes Feld %q", k)
		}
		if stats[k] = v; v == nil {
			delete(stats, k)
		}
	}
	in, err := json.Marshal(map[string]any{"output_version": map[string]any{},
		"pools": map[string]any{"p": map[string]any{"name": "p", "scan_stats": stats, "vdevs": map[string]any{}}}})
	if err != nil {
		t.Fatal(err)
	}
	pools, err := ParseStatus(in)
	if err != nil {
		t.Fatalf("ParseStatus: %v", err)
	}
	if pools["p"].Scan == nil {
		t.Fatal("Scan fehlt")
	}
	return pools["p"].Scan
}

func TestScanRate(t *testing.T) {
	t.Parallel()
	const (
		mib     = 1 << 20
		rate    = 100 * mib
		seconds = 500
		now     = 1766101000
	)
	type fields = map[string]any
	for _, tc := range []struct {
		name          string
		set           fields
		now           int64 // 0 = now
		rate, seconds uint64
	}{
		{name: "Scrub nach Neustart: nur der laufende Durchgang zählt", rate: rate, seconds: seconds},
		{name: "Resilver mit geschriebenen Daten", set: fields{"function": "RESILVER", "processed": 5 * mib}, rate: rate, seconds: seconds},
		{name: "Zahlen als Text", set: fields{"pass_start": "1766100000", "scrub_pause": "0", "scrub_spent_paused": "0",
			"issued_bytes_per_scan": "104857600000", "issued": "157286400000", "skipped": "0"}, rate: rate, seconds: seconds},
		{name: "Klartext-Startzeit stört nicht", set: fields{"start_time": "Mon Dec  1 00:00:00 2025"}, rate: rate, seconds: seconds},
		{name: "Pausen zählen nicht als Laufzeit", set: fields{"scrub_spent_paused": 500}, rate: 2 * rate, seconds: seconds / 2},
		{name: "Übersprungenes zählt nicht als Rest", set: fields{"skipped": 40000 * mib}, rate: rate, seconds: 100},
		{name: "Restzeit wird aufgerundet", set: fields{"to_examine": 150000*mib + 1}, rate: rate, seconds: 1},
		{name: "genau 10 MiB/s", set: fields{"issued_bytes_per_scan": 10000 * mib}, rate: 10 * mib, seconds: 5000},
		{name: "kürzeste Laufzeit", now: 1766100010, rate: 10000 * mib, seconds: 5},

		// Rate ja, Restzeit nein.
		{name: "unter 10 MiB/s", set: fields{"issued_bytes_per_scan": 10000*mib - 1000}, rate: 10*mib - 1},
		{name: "Resilver ohne geschriebene Daten", set: fields{"function": "RESILVER"}, rate: rate},
		{name: "Resilver ohne processed", set: fields{"function": "RESILVER", "processed": nil}, rate: rate},
		{name: "alles ausgegeben", set: fields{"to_examine": 150000 * mib}, rate: rate},
		{name: "mehr ausgegeben als erwartet", set: fields{"to_examine": 140000 * mib}, rate: rate},
		{name: "Gesamtmenge fehlt", set: fields{"to_examine": nil}, rate: rate},
		{name: "skipped fehlt", set: fields{"skipped": nil}, rate: rate},

		// Gar keine Angabe.
		{name: "angehalten", set: fields{"scrub_pause": 1766100900}},
		{name: "scrub_pause unlesbar", set: fields{"scrub_pause": "Mon Dec  1 00:00:00 2025"}},
		{name: "scrub_pause -", set: fields{"scrub_pause": "-"}},
		{name: "scrub_pause fehlt", set: fields{"scrub_pause": nil}},
		{name: "scrub_spent_paused fehlt", set: fields{"scrub_spent_paused": nil}},
		{name: "pass_start fehlt", set: fields{"pass_start": nil}},
		{name: "pass_start 0", set: fields{"pass_start": 0, "start_time": 0}},
		{name: "pass_start negativ", set: fields{"pass_start": -5}},
		{name: "pass_start Kommazahl", set: fields{"pass_start": 1766100000.5}},
		{name: "issued_bytes_per_scan fehlt", set: fields{"issued_bytes_per_scan": nil}},
		{name: "issued_bytes_per_scan gerundet", set: fields{"issued_bytes_per_scan": "97.7G"}},
		{name: "issued fehlt", set: fields{"issued": nil}},
		{name: "Durchgang größer als Gesamtstand", set: fields{"issued": 90000 * mib}},
		{name: "noch nichts ausgegeben", set: fields{"issued_bytes_per_scan": 0}},
		{name: "zu kurz", now: 1766100009},
		{name: "zu kurz nach Abzug der Pause", set: fields{"scrub_spent_paused": 991}},
		{name: "mehr Pause als Laufzeit", set: fields{"scrub_spent_paused": 1001}},
		{name: "Uhr steht vor dem Start", now: 1766099999},
		{name: "Uhr nicht gestellt", now: -1},
		{name: "Durchgang vor der Prüfung", set: fields{"start_time": 1766100001}},
		{name: "Start mit ungestellter Uhr", set: fields{"start_time": 1000, "pass_start": 1000}},
		{name: "fertig", set: fields{"state": "FINISHED", "end_time": 1766100900}},
		{name: "abgebrochen", set: fields{"state": "CANCELED", "end_time": 1766100900}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			at := tc.now
			if at == 0 {
				at = now
			}
			r, s := scanOf(t, tc.set).Rate(time.Unix(at, 0))
			if r != tc.rate || s != tc.seconds {
				t.Errorf("Rate = %d B/s, %d s; erwartet %d B/s, %d s", r, s, tc.rate, tc.seconds)
			}
		})
	}
	t.Run("ohne Scan", func(t *testing.T) {
		t.Parallel()
		if r, s := (*Scan)(nil).Rate(time.Unix(now, 0)); r != 0 || s != 0 {
			t.Errorf("Rate = %d, %d; erwartet 0, 0", r, s)
		}
	})
}

func TestScanProgress(t *testing.T) {
	t.Parallel()
	type fields = map[string]any
	for _, tc := range []struct {
		name string
		set  fields
		want float64
	}{
		{"ausgegeben", fields{"to_examine": 1000, "examined": 400, "issued": 250}, 0.25},
		{"Übersprungenes zählt nicht mit", fields{"to_examine": 1000, "skipped": 500, "issued": 250}, 0.5},
		{"noch nichts ausgegeben", fields{"to_examine": 1000, "examined": 400, "issued": 0}, 0},
		{"ohne issued zählt examined", fields{"to_examine": 1000, "examined": 400, "issued": nil}, 0.4},
		{"abgebrochen ohne issued", fields{"state": "CANCELED", "to_examine": 1000, "examined": 400, "issued": 0}, 0.4},
		{"höchstens 1", fields{"to_examine": 1000, "issued": 1500}, 1},
		{"unsinniges skipped", fields{"to_examine": 1000, "skipped": 2000, "issued": 250}, 0.25},
		{"ohne Gesamtmenge", fields{"to_examine": 0}, 0},
		{"fertig", fields{"state": "FINISHED", "to_examine": 1000, "issued": 250}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := scanOf(t, tc.set).Progress; got != tc.want {
				t.Errorf("Progress = %v, erwartet %v", got, tc.want)
			}
		})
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
