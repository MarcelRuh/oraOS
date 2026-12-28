package storage

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"oraos/internal/smart"
	"oraos/internal/sysexec"
)

func TestWearSteps(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	d := &wearDisk{}
	step := func(days, used int, want ...string) {
		t.Helper()
		now = now.AddDate(0, 0, days)
		got := d.checkWear("SSD", used, now)
		if len(got) != len(want) {
			t.Fatalf("%d %%: %+v, erwartet %v", used, got, want)
		}
		for i := range got {
			if got[i].level+":"+got[i].title != want[i] {
				t.Fatalf("%d %%: %+v, erwartet %v", used, got[i], want[i])
			}
		}
	}
	const worn, fast = "SSD stark abgenutzt", "warning:SSD nutzt sich ungewöhnlich schnell ab"
	step(0, 10)
	step(7, 13)       // zu kurze Messreihe
	step(8, 14, fast) // 4 Punkte in 15 Tagen
	step(1, 14)       // nur einmal melden
	step(1, 80, "warning:"+worn)
	step(1, 89)
	step(1, 90, "warning:"+worn)
	step(1, 100, "critical:"+worn)
	step(1, 3) // getauscht: neu beginnen
	if d.Level != 0 || d.Fast || len(d.Points) != 1 {
		t.Fatalf("nicht zurückgesetzt: %+v", d)
	}
	slow := &wearDisk{}
	for i := range 80 {
		if got := slow.checkWear("SSD", 20+i/40, now.AddDate(0, 0, i)); len(got) != 0 {
			t.Fatalf("normaler Verschleiß gemeldet: %+v", got)
		}
	}
}

// wornRun gibt sdb eine abgenutzte SSD mit defekten Sektoren vor.
type wornRun struct {
	sysexec.Runner
	id      string
	asleep  bool
	queries int
}

func (w *wornRun) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	args := c.Args()
	if c.Program() != sysexec.Smartctl || args[len(args)-1] != w.id {
		return w.Runner.Run(ctx, c)
	}
	w.queries++
	v := map[string]any{
		"json_format_version": []int{1, 0}, "smartctl": map[string]any{"exit_status": 0}, "device": map[string]any{"protocol": "ATA"},
		"rotation_rate": 0, "smart_support": map[string]any{"available": true, "enabled": true},
		"smart_status": map[string]any{"passed": false},
		"ata_smart_attributes": map[string]any{"table": []any{
			map[string]any{"id": 5, "name": "Reallocated_Sector_Ct", "value": 90, "raw": map[string]any{"value": 12}},
			map[string]any{"id": 177, "name": "Wear_Leveling_Count", "value": 8, "raw": map[string]any{"value": 1500}},
		}},
	}
	if w.asleep {
		v = map[string]any{"json_format_version": []int{1, 0}, "smartctl": map[string]any{"exit_status": 2,
			"messages": []any{map[string]any{"string": "Device is in STANDBY mode, exit(2)", "severity": "information"}}}}
	}
	b, err := json.Marshal(v)
	return sysexec.Result{Stdout: b}, err
}

func TestWearNotifications(t *testing.T) {
	s, fs, now := newService(t)
	ctx := t.Context()
	run := &wornRun{Runner: fs, id: fs.Disk("/dev/sdb").ByID(), asleep: true}
	s.Run = run
	s.SMART = smart.NewService(run, time.Nanosecond, 1)
	if _, err := s.SetDriveLook(ctx, admin, run.id, DriveLook{Name: "Filme"}); err != nil {
		t.Fatal(err)
	}
	n := &notes{}
	s.Tick(ctx, n)
	if run.queries != 0 {
		t.Fatal("direkt nach dem Start abgefragt")
	}
	later := func(d time.Duration) {
		*now = now.Add(d)
		s.watchWear(ctx, *now, n)
	}
	later(6 * time.Minute)
	if run.queries != 1 || len(n.list) != 0 {
		t.Fatalf("schlafend: %d Abfragen, %v", run.queries, n.list)
	}
	run.asleep = false
	later(time.Minute) // noch nicht wieder fällig
	if run.queries != 1 {
		t.Fatal("zu früh erneut abgefragt")
	}
	later(time.Hour)
	want := "critical:Laufwerk droht auszufallen|warning:Defekte Sektoren auf einem Laufwerk|warning:SSD stark abgenutzt"
	if got := strings.Join(n.list, "|"); got != want {
		t.Fatalf("Meldungen: %s", got)
	}
	later(time.Hour)
	if run.queries != 2 {
		t.Fatalf("mehr als einmal am Tag abgefragt: %d", run.queries)
	}
	later(24 * time.Hour)
	if run.queries != 3 || len(n.list) != 3 {
		t.Fatalf("doppelt gemeldet: %d, %v", run.queries, n.list)
	}
	raw, ok, err := s.Store.Setting(ctx, keyWear)
	if err != nil || !ok || !strings.Contains(raw, run.id) {
		t.Fatalf("Merker fehlt: %v %v", ok, err)
	}
}
