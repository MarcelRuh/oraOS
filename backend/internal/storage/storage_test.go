package storage

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/disks"
	"oraos/internal/fakesys"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

var admin = plans.Actor{UserID: 1, UserName: "anna", IP: "127.0.0.1", Admin: true}

type notes struct {
	mu   sync.Mutex
	list []string
}

func (n *notes) Notify(_ context.Context, level, title, _, _ string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.list = append(n.list, level+":"+title)
}

func newService(t *testing.T) (*Service, *fakesys.System, *time.Time) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	fs := fakesys.New()
	now := time.Date(2026, 3, 1, 1, 0, 0, 0, time.Local) // Sonntag
	fs.Clock = func() time.Time { return now }
	s := &Service{Store: st, Run: fs, Disks: fs.Scanner(false), Now: func() time.Time { return now }}

	// Pool "tank" aus sdb+sdc anlegen (wie es ein bestätigter Plan täte).
	b, _ := sysexec.ParseByID(fs.Disk("/dev/sdb").ByID())
	c, _ := sysexec.ParseByID(fs.Disk("/dev/sdc").ByID())
	cmd, err := sysexec.ZpoolCreate("tank", []sysexec.Vdev{{Kind: sysexec.VdevMirror, Disks: []sysexec.ByID{b, c}}}, sysexec.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pctx := sysexec.WithPermit(ctx, sysexec.Permit{PlanID: "test", Op: "pool.create",
		Check: func(context.Context, sysexec.Cmd) error { return nil }})
	if _, err := fs.Run(pctx, cmd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := st.VerifyAudit(context.Background()); err != nil {
			t.Errorf("Audit-Kette: %v", err)
		}
	})
	return s, fs, &now
}

func status(err error) int {
	var se *svc.Error
	if errors.As(err, &se) {
		return se.Status
	}
	return 0
}

func TestDatasetsAndQuota(t *testing.T) {
	s, fs, _ := newService(t)
	ctx := context.Background()

	d, err := s.CreateDataset(ctx, admin, "tank", "fotos", 0)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "tank/fotos" || d.Kind != "folder" || d.Pool != "tank" {
		t.Fatalf("Ordner: %+v", d)
	}
	if _, err := s.CreateDataset(ctx, admin, "tank", "fotos", 0); status(err) != http.StatusConflict {
		t.Fatalf("doppelt anlegen: %v", err)
	}
	if _, err := s.CreateDataset(ctx, admin, "gibtsnicht", "x", 0); status(err) != http.StatusNotFound {
		t.Fatalf("unbekannter Pool: %v", err)
	}
	if _, err := s.CreateDataset(ctx, admin, "tank", "../etc", 0); status(err) != http.StatusBadRequest {
		t.Fatalf("ungültiger Name: %v", err)
	}

	fs.SetUsed("tank/fotos", 5<<30)
	if _, err := s.SetQuota(ctx, admin, "tank/fotos", 1<<30); status(err) != http.StatusBadRequest {
		t.Fatalf("Grenze unter Belegung: %v", err)
	}
	d, err = s.SetQuota(ctx, admin, "tank/fotos", 100<<30)
	if err != nil || d.QuotaBytes != 100<<30 {
		t.Fatalf("Grenze setzen: %+v %v", d, err)
	}
	if _, err := s.SetQuota(ctx, admin, "tank", 1<<30); status(err) != http.StatusForbidden {
		t.Fatalf("Grenze auf Pool: %v", err)
	}

	all, err := s.Datasets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, d := range all {
		names = append(names, d.Name)
	}
	if !slices.Contains(names, "tank") || !slices.Contains(names, "tank/fotos") {
		t.Fatalf("Liste: %v", names)
	}
}

func TestDisabledSnapshotsSkipInventory(t *testing.T) {
	s, fs, now := newService(t)
	ctx := t.Context()
	if err := s.Store.SetPolicy(ctx, store.SnapshotPolicy{Dataset: "tank", Enabled: false, Hourly: 2}); err != nil {
		t.Fatal(err)
	}
	before := len(fs.Calls())
	s.autoSnapshots(ctx, *now, nil)
	if calls := fs.Calls()[before:]; len(calls) != 0 {
		t.Fatalf("Befehle ohne aktiven Zeitplan: %v", calls)
	}
	if err := s.Store.SetPolicy(ctx, store.SnapshotPolicy{Dataset: "tank", Enabled: true, Hourly: 2}); err != nil {
		t.Fatal(err)
	}
	s.autoSnapshots(ctx, *now, nil)
	if len(fs.Calls()) == before {
		t.Fatal("Aktiver Zeitplan übergangen")
	}
}

func TestSnapshotsAndPolicies(t *testing.T) {
	s, fs, now := newService(t)
	ctx := context.Background()
	if _, err := s.CreateDataset(ctx, admin, "tank", "fotos", 0); err != nil {
		t.Fatal(err)
	}
	snap, err := s.CreateSnapshot(ctx, admin, "tank/fotos", "vor-umbau")
	if err != nil || snap.Name != "tank/fotos@vor-umbau" || snap.Auto {
		t.Fatalf("Schnappschuss: %+v %v", snap, err)
	}
	if _, err := s.CreateSnapshot(ctx, admin, "tank/fotos", "vor-umbau"); status(err) != http.StatusConflict {
		t.Fatalf("doppelt: %v", err)
	}
	if _, err := s.CreateSnapshot(ctx, admin, "tank/fotos", AutoPrefix+"x"); status(err) != http.StatusBadRequest {
		t.Fatalf("Auto-Präfix muss gesperrt sein: %v", err)
	}

	if _, err := s.SetPolicy(ctx, admin, store.SnapshotPolicy{Dataset: "tank/fotos", Enabled: true, Hourly: 500}); status(err) != http.StatusBadRequest {
		t.Fatalf("Grenze 168: %v", err)
	}
	if _, err := s.SetPolicy(ctx, admin, store.SnapshotPolicy{Dataset: "tank/fotos", Enabled: true, Hourly: 2}); err != nil {
		t.Fatal(err)
	}
	n := &notes{}
	for i := 0; i < 4; i++ {
		s.Tick(ctx, n)
		*now = now.Add(time.Hour)
	}
	auto := 0
	for _, name := range fs.Snapshots() {
		if strings.Contains(name, "@"+AutoPrefix+"hourly-") {
			auto++
		}
	}
	if auto != 2 {
		t.Fatalf("stündlich behalten 2, gefunden %d: %v", auto, fs.Snapshots())
	}
	if !slices.Contains(fs.Snapshots(), "tank/fotos@vor-umbau") {
		t.Fatal("manueller Schnappschuss darf nie automatisch gelöscht werden")
	}
	if len(n.list) != 0 {
		t.Fatalf("unerwartete Meldungen: %v", n.list)
	}
}

func TestScrubAndSmart(t *testing.T) {
	s, fs, now := newService(t)
	ctx := context.Background()
	if err := s.StartScrub(ctx, admin, "tank"); err != nil {
		t.Fatal(err)
	}
	if err := s.StartScrub(ctx, admin, "tank"); status(err) != http.StatusConflict {
		t.Fatalf("zweiter Scrub: %v", err)
	}
	if err := s.StopScrub(ctx, admin, "tank"); err != nil {
		t.Fatal(err)
	}
	if s.Schedules(ctx).LastScrubAt == "" {
		t.Fatal("letzter Scrub fehlt")
	}

	sdb := fs.Disk("/dev/sdb").ByID()
	name := strings.TrimPrefix(sdb, sysexec.ByIDDir)
	if err := s.SmartTest(ctx, admin, name, "short"); err != nil {
		t.Fatal(err)
	}
	// Regel 4: Seriennummer hat sich geändert → Abbruch.
	fs.SetSerial("/dev/sdb", "WD-ANDERS")
	if err := s.SmartTest(ctx, admin, name, "short"); err == nil {
		t.Fatal("Test trotz vertauschter Platte gestartet")
	}
	if err := s.SmartTest(ctx, admin, "../../sda", "short"); err == nil {
		t.Fatal("ungültige Kennung angenommen")
	}

	// Zeitplan: am ersten Sonntag ab 02:00 einmal Scrub.
	if _, err := s.SetSchedules(ctx, admin, true, false); err != nil {
		t.Fatal(err)
	}
	_ = s.Store.SetSetting(ctx, keyLastScrub, "0")
	*now = time.Date(2026, 3, 1, 2, 30, 0, 0, time.Local)
	before := len(fs.Calls())
	s.Tick(ctx, &notes{})
	scrubs := 0
	for _, c := range fs.Calls()[before:] {
		if strings.Contains(c, "zpool scrub") {
			scrubs++
		}
	}
	if scrubs != 1 {
		t.Fatalf("geplanter Scrub: %d Aufrufe", scrubs)
	}
}

// noZfsList lässt „zfs list“ scheitern, solange on gesetzt ist.
type noZfsList struct {
	*fakesys.System
	on bool
}

func (r *noZfsList) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if args := c.Args(); r.on && c.Program() == sysexec.Zfs && len(args) > 0 && args[0] == "list" {
		return sysexec.Result{ExitCode: 1}, &sysexec.ExitError{Cmd: "zfs", Code: 1, Stderr: "simulated failure"}
	}
	return r.System.Run(ctx, c)
}

// Sind die Pools zum Termin nicht lesbar, fällt die Datenprüfung nicht für
// einen ganzen Monat aus, sondern läuft beim nächsten Takt.
func TestScheduledScrubRetriesAfterReadError(t *testing.T) {
	s, fs, now := newService(t)
	ctx := context.Background()
	run := &noZfsList{System: fs, on: true}
	s.Run = run
	if _, err := s.SetSchedules(ctx, admin, true, false); err != nil {
		t.Fatal(err)
	}
	*now = time.Date(2026, 3, 1, 2, 30, 0, 0, time.Local)
	scrubs := func() (n int) {
		for _, c := range fs.Calls() {
			if strings.Contains(c, "zpool scrub") {
				n++
			}
		}
		return n
	}
	s.Tick(ctx, &notes{})
	if n := scrubs(); n != 0 {
		t.Fatalf("Scrub trotz Lesefehler: %d", n)
	}
	run.on = false
	*now = now.Add(time.Minute)
	s.Tick(ctx, &notes{})
	s.Tick(ctx, &notes{})
	if n := scrubs(); n != 1 {
		t.Fatalf("geplanter Scrub nach Lesefehler: %d Aufrufe", n)
	}
}

type unreadableDisks struct{}

func (unreadableDisks) Identify(context.Context) (*disks.Inventory, error) {
	return nil, errors.New("Platten nicht lesbar")
}

func TestScheduledSmartRetriesAfterReadError(t *testing.T) {
	s, _, now := newService(t)
	ctx := context.Background()
	*now = time.Date(2026, 3, 7, 3, 5, 0, 0, time.Local)
	scanner := s.Disks
	s.Disks = unreadableDisks{}
	s.Tick(ctx, &notes{})
	if s.unixSetting(ctx, keyLastSmart) != 0 {
		t.Fatal("Plattentest trotz Lesefehler als erledigt markiert")
	}
	s.Disks = scanner
	*now = now.Add(time.Minute)
	s.Tick(ctx, &notes{})
	if s.unixSetting(ctx, keyLastSmart) != now.Unix() {
		t.Error("Plattentest nicht nachgeholt")
	}
}

func TestDue(t *testing.T) {
	loc := time.Local
	sun := time.Date(2026, 3, 1, 2, 0, 0, 0, loc) // erster Sonntag
	if !scrubDue(sun, 0) {
		t.Error("erster Sonntag 02:00 sollte fällig sein")
	}
	if scrubDue(sun.Add(-time.Hour), 0) {
		t.Error("vor 02:00 nicht fällig")
	}
	if scrubDue(sun.AddDate(0, 0, 7), 0) {
		t.Error("zweiter Sonntag nicht fällig")
	}
	if scrubDue(sun, sun.Add(-time.Hour).Unix()) {
		t.Error("gerade gelaufen – nicht nochmal")
	}
	sat := time.Date(2026, 3, 7, 3, 5, 0, 0, loc)
	if !smartDue(sat, 0) || smartDue(sat.Add(-2*time.Hour), 0) || smartDue(sat, sat.Add(-time.Hour).Unix()) {
		t.Error("Plattentest-Zeitplan falsch")
	}
}
