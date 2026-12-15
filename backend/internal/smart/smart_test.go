package smart

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

var t0 = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func hasText(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		code    int
		health  Health
		reasons []string // Teilstrings, die in Reasons vorkommen müssen
		notes   []string
		nReason int // -1 = egal
		standby bool
	}{
		{"ATA in Ordnung", ataOK, 0, HealthOK, nil, nil, 0, false},
		{"ATA defekte Sektoren", ataPending, 64, HealthWarning,
			[]string{"8 defekte Sektoren", "2 Sektoren sind unlesbar"},
			[]string{"3 Übertragungsfehler", "Fehlerprotokoll"}, 2, false},
		{"ATA fällt aus", ataFailing, 24, HealthFailing,
			[]string{"bevorstehenden Ausfall", "Kritischer Wert unter der Grenze: Reallocated_Sector_Ct", "4024 defekte Sektoren"}, nil, 3, false},
		{"ATA früher unter Grenze + Selbsttest", ataPastSelftest, 32, HealthWarning,
			[]string{"früher schon einmal unter der Grenze: Spin_Up_Time", "Selbsttest"}, nil, 2, false},
		{"NVMe in Ordnung", nvmeOK, 0, HealthOK, nil, []string{"Fehlerprotokoll der SSD"}, 0, false},
		{"NVMe kritisch", nvmeCritical, 8, HealthFailing,
			[]string{"Ersatzspeicher", "nur lesen", "Lebensdauer ist erreicht", "bevorstehenden Ausfall"}, nil, 4, false},
		{"NVMe verschlissen", nvmeWorn, 0, HealthWarning,
			[]string{"zu 93 % verbraucht", "2 Datenfehler"}, nil, 2, false},
		{"ruht", standby, 2, HealthUnknown, []string{"ruht gerade"}, nil, 1, true},
		{"virtio", virtio, 1, HealthUnknown, []string{"lassen sich nicht abfragen (/dev/disk/by-id/virtio-abc: Unable to detect device type)"}, nil, 1, false},
		{"Öffnen scheitert", openFailed, 2, HealthUnknown, []string{"lassen sich nicht abfragen"}, nil, 1, false},
		{"kein SMART", noSMART, 4, HealthUnknown, []string{"unterstützt kein SMART"}, nil, 1, false},
		{"SMART aus", smartOff, 0, HealthUnknown, []string{"ausgeschaltet"}, nil, 1, false},
		{"QEMU-Platte", qemuDisk, 0, HealthOK, nil, nil, 0, false},
		{"SCSI Defekte + warm", scsiDefects, 0, HealthWarning, []string{"14 defekte Bereiche", "sehr warm (56 °C)"}, nil, 2, false},
		{"Exit-Code aus JSON zählt", ataFailing, 0, HealthFailing, nil, nil, -1, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Parse([]byte(tc.in), tc.code, t0)
			if err != nil {
				t.Fatal(err)
			}
			if r.Health != tc.health {
				t.Fatalf("Health = %s, erwartet %s (Gründe %q)", r.Health, tc.health, r.Reasons)
			}
			if r.Summary != tc.health.Summary() {
				t.Errorf("Summary = %q", r.Summary)
			}
			if r.Standby != tc.standby {
				t.Errorf("Standby = %v", r.Standby)
			}
			if tc.nReason >= 0 && len(r.Reasons) != tc.nReason {
				t.Errorf("%d Gründe, erwartet %d: %q", len(r.Reasons), tc.nReason, r.Reasons)
			}
			for _, w := range tc.reasons {
				if !hasText(r.Reasons, w) {
					t.Errorf("Grund %q fehlt in %q", w, r.Reasons)
				}
			}
			for _, w := range tc.notes {
				if !hasText(r.Notes, w) {
					t.Errorf("Hinweis %q fehlt in %q", w, r.Notes)
				}
			}
			if r.Reasons == nil || r.Notes == nil {
				t.Error("Reasons/Notes dürfen nicht nil sein (JSON: [])")
			}
			if !r.CheckedAt.Equal(t0) {
				t.Errorf("CheckedAt = %v", r.CheckedAt)
			}
		})
	}
}

func TestParseFields(t *testing.T) {
	r, err := Parse([]byte(ataOK), 0, t0)
	if err != nil {
		t.Fatal(err)
	}
	if r.Model != "WDC WD40EFRX-68N32N0" || r.Serial != "WD-AAA111" || r.Firmware != "82.00A82" || r.Protocol != "ATA" {
		t.Errorf("Kopfdaten: %+v", r)
	}
	if r.CapacityBytes != 4000787030016 || *r.RotationRPM != 5400 || *r.TemperatureC != 34 ||
		*r.PowerOnHours != 21345 || *r.PowerCycles != 57 || !r.Supported {
		t.Errorf("Werte: %+v", r)
	}
	if len(r.Attributes) != 7 || r.Attributes[1].ID != 5 || !r.Attributes[1].Prefailure || r.Attributes[2].Raw != 21345 {
		t.Errorf("Attribute: %+v", r.Attributes)
	}

	n, err := Parse([]byte(nvmeWorn), 0, t0)
	if err != nil {
		t.Fatal(err)
	}
	if *n.TemperatureC != 44 || *n.PowerOnHours != 30000 || *n.PowerCycles != 12 || *n.PercentageUsed != 93 {
		t.Errorf("NVMe-Werte aus dem Health-Log: %+v", n)
	}
}

func TestParseTemperature(t *testing.T) {
	mk := func(rpm, temp int) string {
		return fmt.Sprintf(`{"json_format_version":[1,0],"smartctl":{"exit_status":0},"rotation_rate":%d,"smart_status":{"passed":true},"temperature":{"current":%d}}`, rpm, temp)
	}
	tests := []struct {
		rpm, temp int
		want      Health
	}{
		{7200, 54, HealthOK},
		{7200, 55, HealthWarning},
		{0, 60, HealthOK}, // SSD verträgt mehr
		{0, 70, HealthWarning},
		{0, 255, HealthOK}, // Unsinnswert wird ignoriert
	}
	for _, tc := range tests {
		r, err := Parse([]byte(mk(tc.rpm, tc.temp)), 0, t0)
		if err != nil {
			t.Fatal(err)
		}
		if r.Health != tc.want {
			t.Errorf("%d U/min, %d °C: %s, erwartet %s", tc.rpm, tc.temp, r.Health, tc.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for name, in := range map[string]string{
		"leer":            "",
		"kaputt":          "{",
		"kein JSON":       "smartctl 7.4\nUnable to detect device type",
		"falsche Fassung": `{"json_format_version":[2,0]}`,
		"ohne Fassung":    `{"smartctl":{"exit_status":0}}`,
	} {
		if _, err := Parse([]byte(in), 0, t0); !errors.Is(err, ErrNoJSON) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestParseCleansText(t *testing.T) {
	long := strings.Repeat("ä", 400)
	in := fmt.Sprintf(`{"json_format_version":[1,0],"smartctl":{"exit_status":0},"model_name":"A\u001b[31mB\n","serial_number":%q,"smart_status":{"passed":true}}`, long)
	r, err := Parse([]byte(in), 0, t0)
	if err != nil {
		t.Fatal(err)
	}
	if r.Model != "A[31mB" {
		t.Errorf("Model = %q", r.Model)
	}
	if !strings.HasSuffix(r.Serial, "…") || len(r.Serial) > maxMessageText+len("…") || !utf8Valid(r.Serial) {
		t.Errorf("Serial nicht sauber gekürzt: %d Bytes", len(r.Serial))
	}
}

func utf8Valid(s string) bool { return strings.ToValidUTF8(s, "�") == s }

// ---- Dienst ----

const byA = "/dev/disk/by-id/ata-WDC_WD40EFRX-68N32N0_WD-AAA111"

func smartCmd(t *testing.T, byID string) sysexec.Cmd {
	t.Helper()
	d, err := sysexec.ParseByID(byID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := sysexec.SmartctlAll(d)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newSvc(f *sysexectest.Fake) (*Service, *clock) {
	s := NewService(f, 5*time.Minute, 2)
	c := &clock{t: t0}
	s.now = c.now
	return s, c
}

func TestServiceCache(t *testing.T) {
	f := sysexectest.New()
	f.On(smartCmd(t, byA), sysexectest.Response{Stdout: []byte(ataOK)}).
		On(smartCmd(t, byA), sysexectest.Response{Stdout: []byte(ataPending), ExitCode: 64})
	s, clk := newSvc(f)
	tg := Target{ByID: byA, Serial: "WD-AAA111"}
	ctx := t.Context()

	if _, ok := s.Cached(tg); ok {
		t.Fatal("leerer Speicher meldet Treffer")
	}
	r, err := s.Check(ctx, tg)
	if err != nil || r.Health != HealthOK {
		t.Fatalf("erste Prüfung: %v %+v", err, r)
	}
	// Aufrufer ändert die Kopie – der Speicher bleibt unberührt.
	r.Reasons = append(r.Reasons, "manipuliert")
	*r.TemperatureC = 99

	clk.t = t0.Add(4 * time.Minute)
	r2, _ := s.Check(ctx, tg)
	if len(f.Calls()) != 1 || len(r2.Reasons) != 0 || *r2.TemperatureC != 34 {
		t.Fatalf("Speicher nicht genutzt oder verändert: %d Aufrufe, %+v", len(f.Calls()), r2)
	}

	clk.t = t0.Add(6 * time.Minute)
	r3, err := s.Check(ctx, tg)
	if err != nil || r3.Health != HealthWarning || len(f.Calls()) != 2 {
		t.Fatalf("nach Ablauf: %v %s %d", err, r3.Health, len(f.Calls()))
	}
	if !r3.CheckedAt.Equal(clk.t) {
		t.Errorf("CheckedAt = %v", r3.CheckedAt)
	}

	// Refresh fragt sofort neu.
	if _, err := s.Refresh(ctx, tg); err != nil || len(f.Calls()) != 3 {
		t.Fatalf("Refresh: %v, %d Aufrufe", err, len(f.Calls()))
	}
	// Getauschte Platte (andere Seriennummer) → eigener Eintrag.
	if _, err := s.Check(ctx, Target{ByID: byA, Serial: "ANDERE"}); err != nil || len(f.Calls()) != 4 {
		t.Fatalf("andere Seriennummer: %v, %d Aufrufe", err, len(f.Calls()))
	}
	if c, ok := s.Cached(tg); !ok || c.Health != HealthWarning {
		t.Fatalf("Cached: %v %+v", ok, c)
	}
}

func TestServiceStandby(t *testing.T) {
	f := sysexectest.New()
	f.On(smartCmd(t, byA), sysexectest.Response{Stdout: []byte(standby), ExitCode: 2}).
		On(smartCmd(t, byA), sysexectest.Response{Stdout: []byte(ataOK)}).
		On(smartCmd(t, byA), sysexectest.Response{Stdout: []byte(standby), ExitCode: 2})
	s, clk := newSvc(f)
	tg := Target{ByID: byA, Serial: "WD-AAA111"}

	// Ruht ohne frühere Werte → unbekannt.
	r, err := s.Check(t.Context(), tg)
	if err != nil || r.Health != HealthUnknown || !r.Standby {
		t.Fatalf("1: %v %+v", err, r)
	}
	clk.t = t0.Add(time.Hour)
	if r, _ = s.Check(t.Context(), tg); r.Health != HealthOK || r.Standby {
		t.Fatalf("2: %+v", r)
	}
	clk.t = t0.Add(2 * time.Hour)
	r, err = s.Check(t.Context(), tg)
	if err != nil || r.Health != HealthOK || !r.Standby || !hasText(r.Notes, "letzten Prüfung") {
		t.Fatalf("3: letzte Werte erwartet: %v %+v", err, r)
	}
	if !r.CheckedAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("CheckedAt sollte von der letzten echten Prüfung stammen: %v", r.CheckedAt)
	}
	if r.TemperatureC == nil || *r.TemperatureC != 34 {
		t.Errorf("Werte fehlen: %+v", r)
	}
}

func TestServiceRunErrors(t *testing.T) {
	tests := []struct {
		name    string
		resp    sysexectest.Response
		reason  string
		wantErr bool
	}{
		{"smartmontools fehlt", sysexectest.Response{Err: fmt.Errorf("smartctl: %w", sysexec.ErrProgramMissing)}, "nicht installiert", false},
		{"Zeitlimit", sysexectest.Response{Err: sysexec.ErrTimeout}, "nicht rechtzeitig", false},
		{"Unsinn", sysexectest.Response{Stdout: []byte("kaputt"), ExitCode: 1}, "keine lesbare Antwort", false},
		{"Programm unsicher", sysexectest.Response{Err: sysexec.ErrUnsafeProgram}, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := sysexectest.New().On(smartCmd(t, byA), tc.resp)
			s, _ := newSvc(f)
			r, err := s.Check(t.Context(), Target{ByID: byA})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Fehler erwartet, bekam %+v", r)
				}
				return
			}
			if err != nil || r.Health != HealthUnknown || !hasText(r.Reasons, tc.reason) {
				t.Fatalf("%v %+v", err, r)
			}
		})
	}
}

func TestServiceRejectsBadPath(t *testing.T) {
	s, _ := newSvc(sysexectest.New())
	for _, p := range []string{"/dev/sda", "/dev/disk/by-id/../../sda", "", "/dev/disk/by-id/a b"} {
		if _, err := s.Check(t.Context(), Target{ByID: p}); err == nil {
			t.Errorf("%q angenommen", p)
		}
	}
}

func TestServiceCanceled(t *testing.T) {
	f := sysexectest.New().On(smartCmd(t, byA), sysexectest.Response{Stdout: []byte(ataOK)})
	s, _ := newSvc(f)
	// Alle Plätze belegt → wartet, bis der Kontext endet.
	s.sem <- struct{}{}
	s.sem <- struct{}{}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.Check(ctx, Target{ByID: byA}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if len(f.Calls()) != 0 {
		t.Error("smartctl lief trotz Abbruch")
	}
}

func TestServiceCheckMany(t *testing.T) {
	ids := []string{
		"/dev/disk/by-id/ata-A_1", "/dev/disk/by-id/ata-B_2", "/dev/disk/by-id/ata-C_3",
		"/dev/disk/by-id/nvme-D_4", "/dev/disk/by-id/ata-E_5",
	}
	f := sysexectest.New()
	var ts []Target
	for i, id := range ids {
		out := ataOK
		if i == 3 {
			out = nvmeWorn
		}
		f.On(smartCmd(t, id), sysexectest.Response{Stdout: []byte(out)})
		ts = append(ts, Target{ByID: id, Serial: fmt.Sprint(i)})
	}
	ts = append(ts, Target{ByID: "/dev/disk/by-id/ata-unbekannt_9"}) // Fake kennt ihn nicht → Fehler
	s, _ := newSvc(f)

	got, err := s.CheckMany(t.Context(), ts)
	if err == nil {
		t.Error("Fehler der unbekannten Platte fehlt")
	}
	if len(got) != 5 || got[ids[3]].Health != HealthWarning || got[ids[0]].Health != HealthOK {
		t.Fatalf("Ergebnis: %d Einträge", len(got))
	}
}

func TestServiceParallelLimit(t *testing.T) {
	var mu sync.Mutex
	cur, peak := 0, 0
	r := runnerFunc(func(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
		mu.Lock()
		cur++
		if cur > peak {
			peak = cur
		}
		mu.Unlock()
		time.Sleep(10 * time.Millisecond)
		mu.Lock()
		cur--
		mu.Unlock()
		return sysexec.Result{Stdout: []byte(ataOK)}, nil
	})
	s := NewService(r, time.Minute, 3)
	var ts []Target
	for i := range 12 {
		ts = append(ts, Target{ByID: fmt.Sprintf("/dev/disk/by-id/ata-X_%d", i)})
	}
	if _, err := s.CheckMany(t.Context(), ts); err != nil {
		t.Fatal(err)
	}
	if peak > 3 || peak < 2 {
		t.Errorf("gleichzeitig %d, erlaubt 3", peak)
	}
}

func TestServiceEvicts(t *testing.T) {
	r := runnerFunc(func(context.Context, sysexec.Cmd) (sysexec.Result, error) {
		return sysexec.Result{Stdout: []byte(ataOK)}, nil
	})
	s := NewService(r, time.Minute, 1)
	for i := range maxCache + 10 {
		if _, err := s.Check(t.Context(), Target{ByID: fmt.Sprintf("/dev/disk/by-id/ata-X_%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.cache) != maxCache {
		t.Errorf("Speicher hat %d Einträge", len(s.cache))
	}
}

func TestDefaults(t *testing.T) {
	s := NewService(sysexectest.New(), 0, 0)
	if s.ttl != DefaultTTL || cap(s.sem) != DefaultParallel {
		t.Errorf("ttl %v, parallel %d", s.ttl, cap(s.sem))
	}
	for h, want := range map[Health]string{HealthOK: "In Ordnung", HealthWarning: "Beobachten", HealthFailing: "Tauschen", HealthUnknown: "Unbekannt", "x": "Unbekannt"} {
		if h.Summary() != want {
			t.Errorf("%s → %q", h, h.Summary())
		}
	}
}

type runnerFunc func(context.Context, sysexec.Cmd) (sysexec.Result, error)

func (f runnerFunc) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) { return f(ctx, c) }
