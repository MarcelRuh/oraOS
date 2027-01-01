package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/apps"
	"oraos/internal/notify"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

var berlin, _ = time.LoadLocation("Europe/Berlin")

func TestDueAndNext(t *testing.T) {
	at := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, berlin) }
	slot := at(20, 3, 0).Unix()
	cases := []struct {
		name            string
		now             time.Time
		lastSlot, since int64
		due             bool
		next            time.Time
	}{
		{"vor dem Zeitfenster", at(20, 2, 59), 0, 0, false, at(20, 3, 0)},
		{"genau im Zeitfenster", at(20, 3, 0), 0, 0, true, at(20, 3, 0)},
		{"verpasst, wird nachgeholt", at(20, 9, 0), 0, 0, true, at(20, 9, 0)},
		{"heute schon gelaufen", at(20, 9, 0), slot, 0, false, at(21, 3, 0)},
		{"erst nach dem Zeitfenster eingeschaltet", at(20, 9, 0), 0, at(20, 8, 0).Unix(), false, at(21, 3, 0)},
		{"vor dem Zeitfenster eingeschaltet", at(20, 3, 5), 0, at(20, 2, 0).Unix(), true, at(20, 3, 5)},
		{"Uhr nach letztem Lauf zurückgestellt", at(20, 7, 0), at(25, 3, 0).Unix(), 0, true, at(20, 7, 0)},
		{"Uhr nach Einschalten zurückgestellt", at(20, 7, 0), 0, at(25, 5, 0).Unix(), true, at(20, 7, 0)},
		{"Trotz Uhrkorrektur schon gesichert", at(20, 7, 0), slot, at(25, 5, 0).Unix(), false, at(21, 3, 0)},
		{"gestern gelaufen", at(20, 3, 1), at(19, 3, 0).Unix(), 0, true, at(20, 3, 1)},
	}
	for _, c := range cases {
		due, _ := Due(c.now, "03:00", berlin, c.lastSlot, c.since)
		if due != c.due {
			t.Errorf("%s: due=%v", c.name, due)
		}
		if n := Next(c.now, "03:00", berlin, c.lastSlot, c.since); !n.Equal(c.next) {
			t.Errorf("%s: next=%s, erwartet %s", c.name, n, c.next)
		}
	}
	// Zeitumstellung: Next bleibt bei 03:00 Ortszeit.
	n := Next(time.Date(2026, 3, 28, 4, 0, 0, 0, berlin), "03:00", berlin, time.Date(2026, 3, 28, 3, 0, 0, 0, berlin).Unix(), 0)
	if n.In(berlin).Hour() != 3 || n.In(berlin).Day() != 29 {
		t.Errorf("Sommerzeit: %s", n)
	}
}

func TestSize(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1,0 KB", 1536: "1,5 KB", 5 << 30: "5,0 GB"} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, erwartet %q", n, got, want)
		}
	}
}

// --- Fakes -----------------------------------------------------------------------

type fakeApps struct {
	mu      sync.Mutex
	dir     string
	fail    map[string]bool
	backups []string
	result  *apps.BackupResult
	hook    func(id string) // läuft vor jeder Sicherung
}

func (f *fakeApps) BackupFolder(_ context.Context, sel string, _ bool) (string, error) {
	if sel != "/tank/sicherung" {
		return "", svc.Bad("invalid_target", "Bitte einen Ordner aus „Dateien“ wählen.")
	}
	return f.dir, nil
}

func (f *fakeApps) BackupApp(_ context.Context, a plans.Actor, id, dest string, stop bool) (apps.BackupResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !a.Admin || dest != f.dir || !stop {
		return apps.BackupResult{}, errors.New("falscher Aufruf")
	}
	if f.fail[id] {
		return apps.BackupResult{}, svc.Bad("disk_full", "Der Zielordner ist voll.")
	}
	if f.hook != nil {
		f.hook(id)
	}
	f.backups = append(f.backups, id)
	if f.result != nil {
		return *f.result, nil
	}
	if err := os.MkdirAll(filepath.Join(dest, id), 0700); err != nil {
		return apps.BackupResult{}, err
	}
	file := id + "/" + id + "-20261220-030000.tar.gz"
	if err := os.WriteFile(filepath.Join(dest, file), make([]byte, 2048), 0600); err != nil {
		return apps.BackupResult{}, err
	}
	return apps.BackupResult{App: id, Name: id, File: file, Size: 2048}, nil
}

func (f *fakeApps) Location(context.Context) *time.Location { return berlin }

type sent struct{ level, title, text, hook string }

type fakeNotify struct {
	mu      sync.Mutex
	notes   []sent
	discord []sent
	fields  [][]notify.DiscordField
}

func (f *fakeNotify) Notify(_ context.Context, level, title, msg, _ string) {
	f.mu.Lock()
	f.notes = append(f.notes, sent{level: level, title: title, text: msg})
	f.mu.Unlock()
}
func (f *fakeNotify) Seal(p string) (string, error) { return "sealed:" + p, nil }
func (f *fakeNotify) Open(s string) (string, error) {
	p, ok := strings.CutPrefix(s, "sealed:")
	if !ok {
		return "", errors.New("kaputt")
	}
	return p, nil
}
func (f *fakeNotify) SendDiscord(_ context.Context, hook, level, title, text string, fields []notify.DiscordField) error {
	f.mu.Lock()
	f.discord = append(f.discord, sent{level, title, text, hook})
	f.fields = append(f.fields, fields)
	f.mu.Unlock()
	return nil
}

const hook = "https://discord.com/api/webhooks/123456/abc_DEF-ghi"

var admin = plans.Actor{UserID: 1, UserName: "anna", Admin: true}

func setup(t *testing.T) (*Scheduler, *fakeApps, *fakeNotify, *time.Time) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, id := range []string{"jellyfin", "nextcloud", "immich"} {
		if _, err := st.CreateApp(ctx, store.App{ID: id, CatalogID: id, Name: id, Pool: "tank", State: "running"}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 20, 2, 0, 0, 0, berlin)
	fa := &fakeApps{dir: tmp, fail: map[string]bool{}}
	fn := &fakeNotify{}
	s := &Scheduler{Store: st, Apps: fa, Notify: fn, Now: func() time.Time { return now }}
	return s, fa, fn, &now
}

func status(err error) int {
	var se *svc.Error
	if errors.As(err, &se) {
		return se.Status
	}
	return 0
}

func TestUpdateProtectionIndependentOfSchedule(t *testing.T) {
	s, _, _, _ := setup(t)
	ctx := context.Background()
	on := true
	u := Update{Time: "03:00", Keep: 7, ProtectUpdates: &on}
	if _, err := s.Save(ctx, admin, u); status(err) != 400 {
		t.Fatalf("ohne Ziel: %v", err)
	}
	u.Folder = "/tank/sicherung"
	if v, err := s.Save(ctx, admin, u); err != nil || v.Enabled || !v.ProtectUpdates {
		t.Fatalf("Schutz ohne Zeitplan: %+v %v", v, err)
	}
	u.ProtectUpdates = nil
	if v, err := s.Save(ctx, admin, u); err != nil || !v.ProtectUpdates {
		t.Fatalf("alter Client schaltet Schutz ab: %+v %v", v, err)
	}
	if got, err := s.UpdateFolder(ctx); err != nil || got != u.Folder {
		t.Fatalf("Ordner %q: %v", got, err)
	}
	on = false
	u.ProtectUpdates = &on
	u.Folder = ""
	if _, err := s.Save(ctx, admin, u); err != nil {
		t.Fatal(err)
	}
	if got, err := s.UpdateFolder(ctx); err != nil || got != "" {
		t.Fatalf("Schutz blieb aktiv: %q, %v", got, err)
	}
	if err := s.Store.SetSetting(ctx, keySettings, "{"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFolder(ctx); err == nil {
		t.Fatal("fehlerhafte Einstellung als ausgeschaltet gewertet")
	}
}

func TestDisableWithOfflineTarget(t *testing.T) {
	s, _, _, _ := setup(t)
	ctx := t.Context()
	if err := s.Store.SetSetting(ctx, keySettings, `{"enabled":true,"folder":"@backup:offline","protectUpdates":true,"time":"03:00","keep":7}`); err != nil {
		t.Fatal(err)
	}
	u := Update{Time: "03:00", Keep: 7, Folder: "@backup:offline"}
	if v, err := s.Save(ctx, admin, u); err != nil || v.Enabled || !v.ProtectUpdates {
		t.Fatalf("Zeitplan abschalten: %+v %v", v, err)
	}
	off := false
	u.ProtectUpdates = &off
	if v, err := s.Save(ctx, admin, u); err != nil || v.ProtectUpdates || v.Folder != u.Folder {
		t.Fatalf("Schutz abschalten: %+v %v", v, err)
	}
	u.Enabled = true
	if _, err := s.Save(ctx, admin, u); err == nil {
		t.Fatal("Zeitplan trotz fehlendem Ziel eingeschaltet")
	}
}

func TestSaveValidation(t *testing.T) {
	s, _, _, _ := setup(t)
	ctx := context.Background()
	ok := Update{Enabled: true, Folder: "/tank/sicherung", Time: "03:00", Keep: 7, Stop: true}
	bad := func(name string, mod func(*Update), code int) {
		u := ok
		mod(&u)
		if _, err := s.Save(ctx, admin, u); status(err) != code {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad("Uhrzeit", func(u *Update) { u.Time = "24:00" }, 400)
	bad("Uhrzeit Format", func(u *Update) { u.Time = "3:00" }, 400)
	bad("behalten 0", func(u *Update) { u.Keep = 0 }, 400)
	bad("behalten zu viel", func(u *Update) { u.Keep = 366 }, 400)
	bad("Discord-Modus", func(u *Update) { u.Discord = "laut" }, 400)
	bad("App-Kennung", func(u *Update) { u.Apps = []string{"../etc"} }, 400)
	bad("ohne Ordner", func(u *Update) { u.Folder = "" }, 400)
	bad("falscher Ordner", func(u *Update) { u.Folder = "/etc" }, 400)
	evil := "https://evil.example/api/webhooks/1/x"
	bad("fremder Webhook", func(u *Update) { u.Webhook = &evil }, 400)
	if _, err := s.Save(ctx, plans.Actor{UserName: "ben"}, ok); status(err) != 403 {
		t.Errorf("Nicht-Admin: %v", err)
	}

	h := hook
	u := ok
	u.Webhook = &h
	u.Apps = []string{"jellyfin", "jellyfin"}
	v, err := s.Save(ctx, admin, u)
	if err != nil {
		t.Fatal(err)
	}
	if !v.HasWebhook || len(v.Apps) != 1 || v.Timezone != "Europe/Berlin" || v.Discord != DiscordAlways {
		t.Errorf("View = %+v", v)
	}
	if want := time.Date(2026, 12, 20, 3, 0, 0, 0, berlin).Unix(); v.NextRun != want {
		t.Errorf("NextRun = %d, erwartet %d", v.NextRun, want)
	}
	raw, _, _ := s.Store.Setting(ctx, keySettings)
	if strings.Contains(raw, "abc_DEF") && !strings.Contains(raw, "sealed:") {
		t.Error("Webhook unverschlüsselt gespeichert")
	}
	// Ohne webhook bleibt er erhalten, "" entfernt ihn.
	u.Webhook = nil
	if v, _ := s.Save(ctx, admin, u); !v.HasWebhook {
		t.Error("Webhook verloren")
	}
	empty := ""
	u.Webhook = &empty
	if v, _ := s.Save(ctx, admin, u); v.HasWebhook {
		t.Error("Webhook nicht entfernt")
	}
}

// Wird oraOS während der Sicherung beendet, holt der nächste Start sie nach.
func TestTickRepeatsInterruptedRun(t *testing.T) {
	s, fa, _, now := setup(t)
	if _, err := s.Save(context.Background(), admin, Update{Enabled: true, Folder: "/tank/sicherung", Time: "03:00", Keep: 3, Stop: true,
		Apps: []string{"jellyfin", "nextcloud"}, Discord: DiscordOff}); err != nil {
		t.Fatal(err)
	}
	*now = time.Date(2026, 12, 20, 3, 0, 30, 0, berlin)
	ctx, cancel := context.WithCancel(context.Background())
	fa.hook = func(string) { cancel() }
	s.Tick(ctx)
	if len(fa.backups) != 1 {
		t.Fatalf("gesichert: %v", fa.backups)
	}
	fa.hook = nil
	*now = now.Add(5 * time.Minute)
	s.Tick(context.Background())
	if len(fa.backups) != 3 {
		t.Fatalf("abgebrochene Sicherung nicht nachgeholt: %v", fa.backups)
	}
	s.Tick(context.Background())
	if len(fa.backups) != 3 {
		t.Fatalf("doppelt gesichert: %v", fa.backups)
	}
}

func TestTickRunsOncePerDay(t *testing.T) {
	s, fa, fn, now := setup(t)
	ctx := context.Background()
	h := hook
	if _, err := s.Save(ctx, admin, Update{Enabled: true, Folder: "/tank/sicherung", Time: "03:00", Keep: 3, Stop: true,
		Apps: []string{"jellyfin", "nextcloud"}, Discord: DiscordAlways, Webhook: &h}); err != nil {
		t.Fatal(err)
	}
	s.Tick(ctx) // 02:00 – noch nicht fällig
	if len(fa.backups) != 0 {
		t.Fatal("zu früh gesichert")
	}
	*now = time.Date(2026, 12, 20, 3, 0, 30, 0, berlin)
	fa.fail["nextcloud"] = true
	s.Tick(ctx)
	s.Tick(ctx) // zweiter Tick in derselben Minute: kein zweiter Lauf
	if len(fa.backups) != 1 || fa.backups[0] != "jellyfin" {
		t.Fatalf("gesichert: %v", fa.backups)
	}
	v, _ := s.Get(ctx)
	if v.Last == nil || v.Last.OK != 1 || v.Last.Failed != 1 || !v.Last.Scheduled || len(v.Last.Items) != 2 {
		t.Fatalf("Status = %+v", v.Last)
	}
	if want := time.Date(2026, 12, 21, 3, 0, 0, 0, berlin).Unix(); v.NextRun != want {
		t.Errorf("NextRun = %d", v.NextRun)
	}
	if len(fn.notes) != 1 || fn.notes[0].level != notify.Warning || !strings.Contains(fn.notes[0].text, "voll") {
		t.Errorf("Meldungen = %+v", fn.notes)
	}
	if len(fn.discord) != 1 || fn.discord[0].hook != hook || len(fn.fields[0]) != 2 ||
		!strings.HasPrefix(fn.fields[0][0].Value, "✅ 2,0 KB") || !strings.HasPrefix(fn.fields[0][1].Value, "❌") {
		t.Errorf("Discord = %+v %+v", fn.discord, fn.fields)
	}

	// Discord meldet nur Fehler, für die übrigen Kanäle gilt deren eigene Schwelle.
	if _, err := s.Save(ctx, admin, Update{Enabled: true, Folder: "/tank/sicherung", Time: "03:00", Keep: 3, Stop: true,
		Discord: DiscordErrors}); err != nil {
		t.Fatal(err)
	}
	fa.fail["nextcloud"] = false
	*now = time.Date(2026, 12, 21, 3, 1, 0, 0, berlin)
	s.Tick(ctx)
	if len(fa.backups) != 4 { // jellyfin + alle drei
		t.Errorf("gesichert: %v", fa.backups)
	}
	if len(fn.discord) != 1 || len(fn.notes) != 2 || fn.notes[1].level != notify.Info || strings.Contains(fn.notes[1].text, "/tank") {
		t.Errorf("bei Erfolg gemeldet: %d Discord, %d Meldungen", len(fn.discord), len(fn.notes))
	}
}

func TestBackupSuccessNotice(t *testing.T) {
	s, _, fn, now := setup(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	st := Settings{}
	s.report(ctx, st, Status{OK: 1}, *now)
	s.report(t.Context(), st, Status{}, *now)
	if len(fn.notes) != 0 || len(fn.discord) != 0 {
		t.Fatalf("Leerer oder abgebrochener Lauf meldet Erfolg: %+v", fn)
	}
}

func TestEnableAfterSlotWaitsForTomorrow(t *testing.T) {
	s, fa, _, now := setup(t)
	ctx := context.Background()
	*now = time.Date(2026, 12, 20, 10, 0, 0, 0, berlin)
	if _, err := s.Save(ctx, admin, Update{Enabled: true, Folder: "/tank/sicherung", Time: "03:00", Keep: 3}); err != nil {
		t.Fatal(err)
	}
	s.Tick(ctx)
	if len(fa.backups) != 0 {
		t.Error("vergangenes Zeitfenster sofort nachgeholt")
	}
}

func TestRunNowAndWebhookTest(t *testing.T) {
	s, fa, fn, _ := setup(t)
	ctx := context.Background()
	if err := s.RunNow(ctx, admin); status(err) != 400 {
		t.Errorf("ohne Ordner: %v", err)
	}
	if err := s.TestWebhook(ctx, admin, ""); status(err) != 400 {
		t.Errorf("ohne Webhook: %v", err)
	}
	if err := s.TestWebhook(ctx, admin, "http://discord.com/api/webhooks/1/x"); status(err) != 400 {
		t.Errorf("http: %v", err)
	}
	if err := s.TestWebhook(ctx, admin, hook); err != nil || len(fn.discord) != 1 {
		t.Errorf("Test: %v", err)
	}
	if _, err := s.Save(ctx, admin, Update{Folder: "/tank/sicherung", Time: "03:00", Keep: 3, Stop: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.RunNow(ctx, admin); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for s.Running() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	fa.mu.Lock()
	n := len(fa.backups)
	fa.mu.Unlock()
	if n != 3 {
		t.Errorf("Jetzt sichern: %d Apps", n)
	}
	v, _ := s.Get(ctx)
	if v.Last == nil || v.Last.Scheduled || v.NextRun != 0 {
		t.Errorf("Status = %+v, NextRun %d", v.Last, v.NextRun)
	}
}
func TestScheduleKeepsVerifiedBackup(t *testing.T) {
	for _, tc := range []struct {
		name    string
		missing bool
	}{{"Uhr zurückgestellt", false}, {"neues Archiv verschwunden", true}} {
		t.Run(tc.name, func(t *testing.T) {
			s, fa, _, now := setup(t)
			const id = "jellyfin"
			dir := filepath.Join(fa.dir, id)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			put := func(name string, stamp time.Time) string {
				p := filepath.Join(dir, name)
				if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(p, stamp, stamp); err != nil {
					t.Fatal(err)
				}
				return p
			}
			older := put("jellyfin-20261219-010000.tar.gz", now.Add(-24*time.Hour))
			future := put("jellyfin-20261221-010000.tar.gz", now.Add(24*time.Hour))
			name := "jellyfin-20261220-010000.tar.gz.age"
			fa.result = &apps.BackupResult{App: id, Name: id, File: id + "/" + name, Size: 1}
			if !tc.missing {
				put(name, *now)
			}
			s.run(t.Context(), Settings{Folder: "/tank/sicherung", Stop: true, Keep: 1, Apps: []string{id}}, now.Unix(), true)
			st := s.status(t.Context())
			if tc.missing {
				if st.Failed != 1 || st.OK != 0 || st.Pruned != 0 {
					t.Errorf("fehlende Sicherung als Erfolg gezählt: %+v", st)
				}
				if _, err := os.Stat(older); err != nil {
					t.Error(err)
				}
			} else {
				if st.OK != 1 || st.Pruned != 1 {
					t.Errorf("Aufbewahrung: %+v", st)
				}
				if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
					t.Error(err)
				}
			}
			if _, err := os.Stat(future); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestNextAfterSkippedHour(t *testing.T) {
	// Am 29. März gibt es in Berlin keine 02:30 Uhr. Nach dem Lauf
	// an diesem Tag muss die Anzeige wieder den eingestellten Wert liefern.
	now := time.Date(2026, 3, 29, 12, 0, 0, 0, berlin)
	_, last := Due(now, "02:30", berlin, 0, 0)
	got := Next(now, "02:30", berlin, last.Unix(), 0)
	want := time.Date(2026, 3, 30, 2, 30, 0, 0, berlin)
	if !got.Equal(want) {
		t.Fatalf("nächste Sicherung %v, erwartet %v", got, want)
	}
}
