package backup

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/backupcrypt"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

type fakeSource struct {
	mu      sync.Mutex
	folder  string
	dirErr  error
	list    []Stored
	errs    map[string][]error // "<Modus> <Datei>", der Reihe nach
	calls   []string
	blocked chan struct{} // hält die erste Prüfung an
}

func (f *fakeSource) source(kind string) Source {
	do := func(mode string) func(context.Context, string, string) error {
		return func(ctx context.Context, dir, file string) error {
			if dir != "/ziel"+f.folder {
				return errors.New("falscher Ordner: " + dir)
			}
			if f.blocked != nil {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-f.blocked:
				}
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			key := mode + " " + file
			f.calls = append(f.calls, key)
			if q := f.errs[key]; len(q) > 0 {
				f.errs[key] = q[1:]
				return q[0]
			}
			return nil
		}
	}
	return Source{
		Kind:    kind,
		Folder:  func(context.Context) (string, error) { return f.folder, nil },
		Dir:     func(_ context.Context, folder string) (string, error) { return "/ziel" + folder, f.dirErr },
		List:    func(context.Context, string) ([]Stored, error) { return slices.Clone(f.list), nil },
		Check:   do(ModeCheck),
		Restore: do(ModeRestore),
	}
}

func (f *fakeSource) want(t *testing.T, calls ...string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.calls, calls) {
		t.Fatalf("Aufrufe = %v, erwartet %v", f.calls, calls)
	}
	f.calls = nil
}

type fakeProtection backupcrypt.Settings

func (f *fakeProtection) Settings(context.Context) (backupcrypt.Settings, error) {
	return backupcrypt.Settings(*f), nil
}

type messages struct {
	mu   sync.Mutex
	list []string
}

func (m *messages) Notify(_ context.Context, level, title, msg, source string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list = append(m.list, strings.Join([]string{level, title, msg, source}, "|"))
}

var (
	checkAdmin = plans.Actor{UserName: "Test", Admin: true}
	invalid    = svc.Bad("backup_invalid", "Die Sicherung ist beschädigt.")
)

type checkEnv struct {
	*Checker
	app, vm *fakeSource
	cfg     *fakeProtection
	msg     *messages
	clock   time.Time
}

func checker(t *testing.T) *checkEnv {
	t.Helper()
	st, err := store.Open(t.Context(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	at := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	cfg := fakeProtection(backupcrypt.Defaults())
	e := &checkEnv{cfg: &cfg, msg: &messages{}, clock: at,
		app: &fakeSource{folder: "/DATA/Apps", errs: map[string][]error{}, list: []Stored{
			{File: "a/alt", Name: "A", Created: at.Add(-2 * time.Hour)},
			{File: "a/neu", Name: "A", Created: at.Add(-time.Hour)},
			{File: "b/neu", Name: "B", Created: at.Add(-3 * time.Hour)},
		}},
		vm: &fakeSource{folder: "/DATA/VMs", errs: map[string][]error{}, list: []Stored{{File: "v/neu", Name: "V", Created: at}}},
	}
	e.Checker = &Checker{Store: st, Protection: e.cfg, Notify: e.msg, Retry: time.Millisecond,
		Sources:  []Source{e.app.source(KindApp), e.vm.source(KindVM)},
		Location: func(context.Context) *time.Location { return time.UTC }, Now: func() time.Time { return e.clock }}
	return e
}

func (e *checkEnv) wait(t *testing.T) CheckView {
	t.Helper()
	for range 2000 {
		if !e.Running() {
			v, err := e.Get(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("Prüfung endet nicht")
	return CheckView{}
}

func (e *checkEnv) find(t *testing.T, v CheckView, kind, file string) Check {
	t.Helper()
	for _, r := range v.Checks {
		if r.Kind == kind && r.File == file {
			return r
		}
	}
	t.Fatalf("kein Ergebnis für %s in %+v", file, v.Checks)
	return Check{}
}

func wantErr(t *testing.T, err error, code string) {
	t.Helper()
	if errCode(err) != code {
		t.Fatalf("Fehler = %v, erwartet %q", err, code)
	}
}

func TestScheduledChecks(t *testing.T) {
	e := checker(t)
	ctx := t.Context()
	every := []string{"check a/neu", "check a/alt", "check b/neu"}

	// Der erste Lauf kommt erst im nächsten Zeitfenster.
	e.Tick(ctx)
	e.Tick(ctx)
	e.app.want(t)
	v := e.wait(t)
	if want := time.Date(2026, 3, 2, 4, 30, 0, 0, time.UTC).Unix(); v.NextRun != want || v.Last != nil || v.Checks == nil {
		t.Fatalf("Ansicht = %+v", v)
	}
	e.clock = time.Date(2026, 3, 2, 4, 31, 0, 0, time.UTC)
	e.Busy = func() bool { return true }
	e.Tick(ctx) // eine Sicherung läuft noch
	e.app.want(t)
	e.Busy = nil
	e.app.errs["check a/alt"] = []error{invalid}
	e.Tick(ctx)
	e.Tick(ctx)
	e.app.want(t, every...)
	e.vm.want(t, "check v/neu")
	v = e.wait(t)
	if v.Last == nil || !v.Last.Scheduled || v.Last.Checked != 4 || v.Last.Failed != 1 || v.Last.Restored != 0 || v.Last.Error != "" {
		t.Fatalf("Lauf = %+v", v.Last)
	}
	if want := time.Date(2026, 3, 9, 4, 30, 0, 0, time.UTC).Unix(); v.NextRun != want {
		t.Fatalf("nächster Lauf = %v", time.Unix(v.NextRun, 0).UTC())
	}
	if r := e.find(t, v, KindApp, "a/alt"); r.OK || r.Code != "backup_invalid" || r.CheckedAt != e.clock.Unix() || r.Folder != "/DATA/Apps" {
		t.Fatalf("Ergebnis = %+v", r)
	}
	if len(e.msg.list) != 1 || !strings.HasPrefix(e.msg.list[0], "critical|") || !strings.Contains(e.msg.list[0], "a/alt") {
		t.Fatalf("Meldungen = %v", e.msg.list)
	}
	// Das Aufräumen lässt beschädigte Sicherungen liegen.
	skip := e.Failed(ctx, KindApp, "/DATA/Apps/")
	if !skip("a/alt") || skip("a/neu") || e.Failed(ctx, KindVM, "/DATA/Apps")("a/alt") {
		t.Fatal("falsche Auswahl beschädigter Sicherungen")
	}

	e.clock = e.clock.AddDate(0, 0, 6)
	e.Tick(ctx)
	e.app.want(t)
	// Beim nächsten Lauf ist die beschädigte Sicherung gelöscht.
	e.app.list = e.app.list[1:]
	e.cfg.CheckRestore = true
	e.clock = e.clock.AddDate(0, 0, 1)
	e.Tick(ctx)
	e.app.want(t, "restore a/neu", "restore b/neu")
	v = e.wait(t)
	if !v.Last.RestoreRequested || v.Last.Skipped != 0 || v.Last.Restored != 3 || v.Last.Failed != 0 || len(v.Checks) != 3 {
		t.Fatalf("Ansicht = %+v", v)
	}
	e.cfg.CheckDays = 0
	e.clock = e.clock.AddDate(0, 1, 0)
	e.Tick(ctx)
	e.app.want(t)
	if v := e.wait(t); v.NextRun != 0 {
		t.Fatalf("ausgeschaltet, aber nächster Lauf %d", v.NextRun)
	}
}

func TestTrialReportPartial(t *testing.T) {
	e := checker(t)
	e.vm.errs["restore v/neu"] = []error{svc.Conflict("restore_test_no_space", "Kein Platz.")}
	if err := e.Start(t.Context(), checkAdmin, CheckRequest{Mode: ModeRestore}); err != nil {
		t.Fatal(err)
	}
	v := e.wait(t)
	if v.Last == nil || !v.Last.RestoreRequested || v.Last.Checked != 4 || v.Last.Failed != 0 || v.Last.Restored != 2 || v.Last.Skipped != 1 {
		t.Fatalf("unvollständiger Probelauf: %+v", v.Last)
	}
}

func TestCheckUnreachableFolder(t *testing.T) {
	e := checker(t)
	ctx := t.Context()
	all := CheckRequest{Mode: ModeCheck}
	e.vm.dirErr = svc.NotFound("not_found", "Den Ordner gibt es nicht.")
	if err := e.Start(ctx, checkAdmin, all); err != nil {
		t.Fatal(err)
	}
	if v := e.wait(t); v.Last.Error != "" || v.Last.Checked != 3 || v.Last.Scheduled {
		t.Fatalf("Lauf = %+v", v.Last)
	}
	// Waren dort schon Sicherungen, fehlt vermutlich das Laufwerk.
	e.app.dirErr = e.vm.dirErr
	e.vm.dirErr = nil
	if err := e.Start(ctx, checkAdmin, all); err != nil {
		t.Fatal(err)
	}
	v := e.wait(t)
	if !strings.Contains(v.Last.Error, "/DATA/Apps") || v.Last.Checked != 1 || len(v.Checks) != 4 {
		t.Fatalf("Ansicht = %+v, %+v", v.Last, v.Checks)
	}
	if len(e.msg.list) != 1 || !strings.HasPrefix(e.msg.list[0], "warning|") {
		t.Fatalf("Meldungen = %v", e.msg.list)
	}
	// Ein leerer Ordner löscht keine Ergebnisse.
	e.app.dirErr, e.app.list = nil, nil
	if err := e.Start(ctx, checkAdmin, all); err != nil {
		t.Fatal(err)
	}
	if v := e.wait(t); len(v.Checks) != 4 {
		t.Fatalf("Ergebnisse = %+v", v.Checks)
	}
}

func TestStartSingleCheck(t *testing.T) {
	e := checker(t)
	ctx := t.Context()
	one := CheckRequest{Kind: KindVM, Folder: "/Andere/", File: "v/neu", Mode: ModeRestore}
	e.vm.folder = "/Andere/"
	wantErr(t, e.Start(ctx, plans.Actor{}, one), "forbidden")
	for _, in := range []CheckRequest{{}, {Mode: "x"}, {Kind: KindApp, Mode: ModeCheck}, {Kind: "x", File: "v/neu", Mode: ModeCheck}} {
		wantErr(t, e.Start(ctx, checkAdmin, in), "invalid_input")
	}
	wantErr(t, e.Start(ctx, checkAdmin, CheckRequest{Kind: KindVM, Folder: "/Andere/", File: "v/fehlt", Mode: ModeCheck}), "backup_not_found")

	busy := svc.Conflict("vm_busy", "Es läuft schon eine Aktion.")
	e.vm.errs["restore v/neu"] = []error{busy, busy}
	if err := e.Start(ctx, checkAdmin, one); err != nil {
		t.Fatal(err)
	}
	r := e.find(t, e.wait(t), KindVM, "v/neu")
	if !r.OK || r.Mode != ModeRestore || r.Folder != "/Andere" || r.Note != "" {
		t.Fatalf("Ergebnis = %+v", r)
	}
	e.vm.want(t, "restore v/neu", "restore v/neu", "restore v/neu")

	// Fehlt nur Platz für den Test, wird wenigstens die Datei geprüft.
	e.vm.errs["restore v/neu"] = []error{svc.Conflict("restore_test_no_space", "Kein Platz.")}
	if err := e.Start(ctx, checkAdmin, one); err != nil {
		t.Fatal(err)
	}
	if r := e.find(t, e.wait(t), KindVM, "v/neu"); !r.OK || r.Mode != ModeCheck || r.Note != "Kein Platz." {
		t.Fatalf("Ergebnis = %+v", r)
	}
	e.vm.want(t, "restore v/neu", "check v/neu")

	e.vm.errs["restore v/neu"] = []error{invalid}
	if err := e.Start(ctx, checkAdmin, one); err != nil {
		t.Fatal(err)
	}
	v := e.wait(t)
	if r := e.find(t, v, KindVM, "v/neu"); r.OK || r.Mode != ModeRestore || r.Error == "" || len(v.Checks) != 1 {
		t.Fatalf("Ergebnis = %+v", v.Checks)
	}
	// Verschwindet die Datei während der Prüfung, bleibt das Ergebnis, wie es war.
	e.vm.errs["restore v/neu"] = []error{svc.NotFound("backup_not_found", "weg")}
	e.clock = e.clock.Add(time.Hour)
	if err := e.Start(ctx, checkAdmin, one); err != nil {
		t.Fatal(err)
	}
	if after := e.find(t, e.wait(t), KindVM, "v/neu"); after != v.Checks[0] || len(e.msg.list) != 0 {
		t.Fatalf("Ergebnis = %+v, Meldungen %v", after, e.msg.list)
	}
}

func TestStopCheck(t *testing.T) {
	e := checker(t)
	ctx := t.Context()
	wantErr(t, e.Stop(ctx, checkAdmin), "check_not_running")
	e.app.blocked = make(chan struct{})
	if err := e.Start(ctx, checkAdmin, CheckRequest{Mode: ModeRestore}); err != nil {
		t.Fatal(err)
	}
	wantErr(t, e.Start(ctx, checkAdmin, CheckRequest{Mode: ModeCheck}), "check_running")
	wantErr(t, e.Stop(ctx, plans.Actor{}), "forbidden")
	for range 2000 {
		if v, err := e.Get(ctx); err != nil || (v.Running && v.Progress != nil && v.Progress.Total == 4 && v.Progress.Mode == ModeRestore) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err := e.Stop(ctx, checkAdmin); err != nil {
		t.Fatal(err)
	}
	v := e.wait(t)
	if v.Last == nil || v.Last.Checked != 0 || v.Last.Error == "" || len(v.Checks) != 0 || v.Progress != nil || len(e.msg.list) != 0 {
		t.Fatalf("Ansicht = %+v, %v", v, e.msg.list)
	}
}

// Beim Beenden von oraOS gilt der Lauf nicht als erledigt.
func TestShutdownRepeatsCheck(t *testing.T) {
	e := checker(t)
	e.Tick(t.Context())
	e.clock = e.clock.AddDate(0, 0, 1)
	e.app.blocked = make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); e.Run(ctx) }()
	for range 2000 {
		if v, _ := e.Get(t.Context()); v.Progress != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	e.app.blocked = nil
	if v := e.wait(t); v.Last != nil {
		t.Fatalf("Lauf = %+v", v.Last)
	}
	e.base = nil
	e.Tick(t.Context())
	if v := e.wait(t); v.Last == nil || v.Last.Checked != 4 {
		t.Fatalf("Lauf = %+v", v.Last)
	}
}

func TestFailedIsConservative(t *testing.T) {
	var none *Checker
	if none.Failed(t.Context(), KindApp, "/x") != nil || none.Running() {
		t.Fatal("ohne Prüfung darf nichts übergangen werden")
	}
	e := checker(t)
	if err := e.Store.SetSetting(t.Context(), keyChecks, "{kaputt"); err != nil {
		t.Fatal(err)
	}
	if !e.Failed(t.Context(), KindApp, "/x")("a/neu") {
		t.Fatal("ohne lesbare Ergebnisse darf nichts gelöscht werden")
	}
}

func TestTrialReportBoot(t *testing.T) {
	e := checker(t)
	req := CheckRequest{Kind: KindApp, Folder: e.app.folder, File: "a/neu", Mode: ModeRestore, Boot: true}
	for _, expected := range []string{"passed", "failed", "skipped"} {
		e.Sources[0].Boot = func(context.Context, string, string) error {
			switch expected {
			case "failed":
				return svc.Conflict("trial_failed", "HTTP")
			case "skipped":
				return svc.Conflict("trial_unsupported", "unknown")
			}
			return nil
		}
		if err := e.Start(t.Context(), checkAdmin, req); err != nil {
			t.Fatal(err)
		}
		result := e.find(t, e.wait(t), KindApp, "a/neu")
		if result.Boot != expected || !result.OK || result.RestoredAt == 0 {
			t.Fatal(result)
		}
	}
	req.Mode = ModeCheck
	wantErr(t, e.Start(t.Context(), checkAdmin, req), "invalid_input")
}
