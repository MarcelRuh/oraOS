package vmbackup

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/notify"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/vms"
)

const (
	vmA = "aaaaaaaaaaaaaaaa"
	vmB = "bbbbbbbbbbbbbbbb"
)

type fakeVMs struct {
	mu     sync.Mutex
	calls  []string
	host   vms.Overview
	folder error
	errs   map[string][]error // je VM, der Reihe nach
	hook   func()
}

func (f *fakeVMs) List(context.Context) (vms.Overview, error) { return f.host, nil }

func (f *fakeVMs) BackupFolder(_ context.Context, folder string, _ bool) (string, error) {
	return "/ziel" + folder, f.folder
}

func (f *fakeVMs) add(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeVMs) Backup(_ context.Context, a plans.Actor, id, dir string) (vms.BackupFile, error) {
	if !a.Admin || dir != "/ziel/DATA/VMs" {
		return vms.BackupFile{}, errors.New("falscher Aufruf: " + dir)
	}
	f.add("sichern " + id[:1])
	if f.hook != nil {
		f.hook()
	}
	if q := f.errs[id]; len(q) > 0 {
		f.errs[id] = q[1:]
		return vms.BackupFile{}, q[0]
	}
	return vms.BackupFile{File: id + "/neu.vm.tar.gz"}, nil
}

func (f *fakeVMs) PruneBackups(_, latest string, keep int, _ func(string) bool) error {
	id, name, _ := strings.Cut(latest, "/")
	if keep != 3 || name != "neu.vm.tar.gz" {
		return errors.New("falsche Aufbewahrung")
	}
	f.add("aufräumen " + id[:1])
	return nil
}

type fakeNotify []string

func (f *fakeNotify) Notify(_ context.Context, level, title, msg, source string) {
	*f = append(*f, strings.Join([]string{level, title, msg, source}, "|"))
}

var (
	boss  = plans.Actor{UserName: "Test", Admin: true}
	start = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	daily = Settings{Enabled: true, Folder: "/DATA/VMs", Time: "04:00", Keep: 3}
)

// setup liefert einen gespeicherten Zeitplan, zum Anlegen war es start.
func setup(t *testing.T, in Settings) (*Scheduler, *fakeVMs, *fakeNotify, *time.Time) {
	t.Helper()
	st, err := store.Open(t.Context(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fakeVMs{errs: map[string][]error{}, host: vms.Overview{Available: true}}
	for id, name := range map[string]string{vmA: "Alpha", vmB: "Beta"} {
		f.host.Items = append(f.host.Items, vms.VM{ID: id, Config: vms.Config{Name: name}})
	}
	slices.SortFunc(f.host.Items, func(a, b vms.VM) int { return strings.Compare(a.ID, b.ID) })
	n, now := &fakeNotify{}, start
	s := &Scheduler{Store: st, VMs: f, Notify: n, Retry: time.Millisecond, Now: func() time.Time { return now },
		Location: func(context.Context) *time.Location { return time.UTC }}
	if _, err := s.Save(t.Context(), boss, in); err != nil {
		t.Fatal(err)
	}
	return s, f, n, &now
}

func (f *fakeVMs) want(t *testing.T, calls ...string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.calls, calls) {
		t.Errorf("Aufrufe %v, erwartet %v", f.calls, calls)
	}
	f.calls = nil
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var se *svc.Error
	if !errors.As(err, &se) || se.Code != code {
		t.Errorf("Fehler %v, erwartet %q", err, code)
	}
}

func view(t *testing.T, s *Scheduler) View {
	t.Helper()
	v, err := s.Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestTick(t *testing.T) {
	s, f, n, now := setup(t, daily)
	ctx := t.Context()
	s.Tick(ctx) // heutige Uhrzeit war beim Speichern schon vorbei
	f.want(t)
	*now = start.Add(16*time.Hour + time.Minute) // 04:01
	s.Tick(ctx)
	f.want(t, "sichern a", "aufräumen a", "sichern b", "aufräumen b")
	if v := view(t, s); v.LastRun != now.Unix() || v.LastError != "" || v.Running || len(*n) != 1 || (*n)[0] != "info|VM-Sicherung fertig|Gesicherte VMs: 2.|backup" {
		t.Errorf("Status %+v, Meldungen %v", v, *n)
	}
	s.Tick(ctx)
	f.want(t)

	if len(*n) != 1 {
		t.Fatal(*n)
	}
	*n = nil
	// Am nächsten Tag läuft Alpha: melden, nicht aufräumen, Beta trotzdem.
	*now = now.Add(24 * time.Hour)
	f.errs[vmA] = []error{svc.Conflict("vm_running", "Bitte zuerst herunterfahren.")}
	s.Tick(ctx)
	f.want(t, "sichern a", "sichern b", "aufräumen b")
	const text = "„Alpha“: Bitte zuerst herunterfahren."
	if v := view(t, s); v.LastError != text {
		t.Errorf("Fehler %q", v.LastError)
	}
	if want := string(notify.Warning) + "|VM-Sicherung mit Fehlern|" + text + "|backup"; !slices.Equal(*n, []string{want}) {
		t.Errorf("Meldungen %q", *n)
	}

	// Ohne Zielplatte schlägt alles fehl.
	*now, *n = now.Add(24*time.Hour), nil
	f.folder = svc.Bad("invalid_target", "Laufwerk fehlt.")
	s.Tick(ctx)
	f.want(t)
	if len(*n) != 1 || !strings.HasPrefix((*n)[0], string(notify.Critical)+"|VM-Sicherung fehlgeschlagen|Laufwerk fehlt.") {
		t.Errorf("Meldungen %q", *n)
	}
}

func TestTickSelection(t *testing.T) {
	in := daily
	in.VMs = []string{vmB, "cccccccccccccccc", vmB}
	s, f, _, now := setup(t, in)
	*now = start.Add(17 * time.Hour)
	busy := svc.Conflict("vm_busy", "Es läuft eine andere Aktion.")
	f.errs[vmB] = []error{busy, busy}
	s.Tick(t.Context())
	f.want(t, "sichern b", "sichern b", "sichern b", "aufräumen b")
	if v := view(t, s); v.LastError != "Die ausgewählte VM cccccccccccccccc gibt es nicht mehr." {
		t.Errorf("Fehler %q", v.LastError)
	}

	f.host.Items = nil
	in.VMs = nil
	if _, err := s.Save(t.Context(), boss, in); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(24 * time.Hour)
	s.Tick(t.Context())
	if v := view(t, s); !strings.Contains(v.LastError, "keine virtuellen Maschinen") || v.LastRun != now.Unix() {
		t.Errorf("Ohne VMs: %+v", v)
	}
}

func TestTickCatchesUpAfterShutdown(t *testing.T) {
	s, f, n, now := setup(t, daily)
	*now = start.Add(17 * time.Hour)
	ctx, cancel := context.WithCancel(t.Context())
	f.hook = cancel
	f.errs[vmA] = []error{context.Canceled}
	s.Tick(ctx)
	f.want(t, "sichern a")
	if v := view(t, s); v.LastRun != 0 || v.LastError != "" || len(*n) > 0 {
		t.Errorf("Abbruch gilt als Lauf: %+v, %v", v, *n)
	}
	f.hook = nil
	s.Tick(t.Context())
	f.want(t, "sichern a", "aufräumen a", "sichern b", "aufräumen b")
}

func TestRunNow(t *testing.T) {
	in := daily
	in.Enabled = false
	s, f, _, now := setup(t, in)
	ctx := t.Context()
	*now = start.Add(17 * time.Hour)
	s.Tick(ctx)
	f.want(t) // ausgeschaltet
	wantCode(t, s.RunNow(ctx, plans.Actor{}), "forbidden")

	entered, release := make(chan struct{}), make(chan struct{})
	f.hook = func() { entered <- struct{}{}; <-release }
	reqCtx, cancel := context.WithCancel(ctx)
	if err := s.RunNow(reqCtx, boss); err != nil {
		t.Fatal(err)
	}
	cancel() // die Anfrage ist beantwortet, der Lauf geht weiter
	<-entered
	if !view(t, s).Running {
		t.Error("Lauf nicht gemeldet")
	}
	wantCode(t, s.RunNow(ctx, boss), "backup_running")
	release <- struct{}{}
	<-entered
	release <- struct{}{}
	for end := time.Now().Add(5 * time.Second); s.Running(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("Lauf endet nicht")
		}
	}
	f.want(t, "sichern a", "aufräumen a", "sichern b", "aufräumen b")
	if v := view(t, s); v.LastRun != now.Unix() || v.LastError != "" {
		t.Errorf("Status %+v", v)
	}

	f.host = vms.Overview{Reason: "KVM fehlt."}
	wantCode(t, s.RunNow(ctx, boss), "vm_unavailable")
	in.Folder = ""
	if _, err := s.Save(ctx, boss, in); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.RunNow(ctx, boss), "no_folder")
}

func TestDisableWithOfflineTarget(t *testing.T) {
	in := daily
	in.Folder = "@backup:offline"
	s, f, _, _ := setup(t, in)
	f.folder = svc.Conflict("target_offline", "Ziel fehlt.")
	in.Enabled = false
	if v, err := s.Save(t.Context(), boss, in); err != nil || v.Enabled || v.Folder != in.Folder {
		t.Fatalf("Zeitplan abschalten: %+v %v", v, err)
	}
	in.Enabled = true
	_, err := s.Save(t.Context(), boss, in)
	wantCode(t, err, "target_offline")
}

func TestSave(t *testing.T) {
	s, f, _, _ := setup(t, daily)
	ctx := t.Context()
	for code, change := range map[string]func(*Settings){
		"invalid_time":  func(in *Settings) { in.Time = "24:00" },
		"invalid_keep":  func(in *Settings) { in.Keep = 366 },
		"no_folder":     func(in *Settings) { in.Folder = "  " },
		"invalid_input": func(in *Settings) { in.VMs = []string{"../x"} },
	} {
		in := daily
		change(&in)
		_, err := s.Save(ctx, boss, in)
		wantCode(t, err, code)
	}
	_, err := s.Save(ctx, plans.Actor{}, daily)
	wantCode(t, err, "forbidden")
	f.folder = svc.Bad("invalid_target", "Kein Ordner.")
	_, err = s.Save(ctx, boss, daily)
	wantCode(t, err, "invalid_target")
	if v := view(t, s); v.Folder != daily.Folder || v.Time != "04:00" || v.Keep != 3 || v.VMs == nil {
		t.Errorf("Gespeichert: %+v", v)
	}
}
