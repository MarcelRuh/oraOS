package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oraos/internal/backupcrypt"
	"oraos/internal/store"
	"oraos/internal/sysexec"
)

func TestCarePreflight(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	e.s.SystemDir = t.TempDir()
	input := InstallInput{CatalogID: "radarr", Pool: SystemDisk}
	if _, err := e.s.Preflight(ctx, user, input); status(err) != 403 {
		t.Fatalf("Rechte: %v", err)
	}
	for _, pool := range []string{SystemDisk, "tank"} {
		res, err := e.s.Preflight(ctx, admin, InstallInput{CatalogID: "radarr", Pool: pool})
		if err != nil || res.FreeBytes == nil || res.Warnings == nil {
			t.Fatalf("%s: %+v %v", pool, res, err)
		}
	}
	custom := CustomInput{Name: "demo", Pool: SystemDisk, Compose: "services:\n  web:\n    image: nginx:latest\n    ports: ['12345:80']\n"}
	if _, err := e.s.PreflightCustom(ctx, admin, custom); err != nil {
		t.Fatal(err)
	}
	e.s.SetReserved([]PortUse{{Port: 12345, Proto: "tcp"}})
	if _, err := e.s.PreflightCustom(ctx, admin, custom); status(err) != 409 {
		t.Fatalf("belegt: %v", err)
	}
	if rows, err := e.st.ListApps(ctx); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	for _, base := range []string{e.s.Dir, e.s.SystemDir} {
		if list, _ := os.ReadDir(base); len(list) > 0 {
			t.Fatalf("Vorprüfung hat %v angelegt", list)
		}
	}
	base := filepath.Join(e.s.SystemDir, "radarr")
	if err := os.Mkdir(base, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "movies"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Preflight(ctx, admin, input); status(err) != 409 || !strings.Contains(userMsg(err), "movies") {
		t.Fatalf("movies: %v", err)
	}
}

func TestCareSettingsAndSchedule(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	notes := &recNotifier{}
	e.s.Notify = notes
	const id = "radarr"
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: id, Pool: "tank"}))
	if len(notes.msgs) != 1 || !strings.Contains(notes.msgs[0], "Radarr") {
		t.Fatal(notes.msgs)
	}
	if err := e.s.SetCare(ctx, user, id, Care{}); status(err) != 403 {
		t.Fatal(err)
	}
	for _, bad := range []Care{{CPU: -1}, {RAM: -1}, {Days: []int{1, 1}}, {Days: []int{0}}, {Days: []int{8}}, {Time: "1:01"}, {Time: "26:60"}} {
		if err := e.s.SetCare(ctx, admin, id, bad); status(err) != 400 {
			t.Fatalf("%v: %v", bad, err)
		}
	}
	if err := e.s.SetCare(ctx, admin, id, Care{Rollback: true}); status(err) != 409 {
		t.Fatal(err)
	}
	c := Care{Time: "03:10", Days: []int{1}, CPU: 70, RAM: 50}
	if err := e.s.SetCare(ctx, admin, id, c); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 27, 3, 10, 0, 0, time.UTC)
	u := &UpdateChecker{S: e.s, Now: func() time.Time { return now }, Location: func(context.Context) *time.Location { return time.UTC }}
	if u.claim(ctx, id, true) {
		t.Fatal("Sonntag")
	}
	now = now.Add(24*time.Hour - time.Minute)
	if u.claim(ctx, id, true) {
		t.Fatal("zu früh")
	}
	now = now.Add(time.Minute)
	if u.claim(ctx, id, false) || !u.claim(ctx, id, true) || u.claim(ctx, id, true) {
		t.Fatal("Zeitfenster oder Wiederholung falsch")
	}
	now = now.Add(7*24*time.Hour + 15*time.Minute)
	if u.claim(ctx, id, true) {
		t.Fatal("Zeitfenster überschritten")
	}
	if e.app(t, id).Care.CPU != 70 {
		t.Fatal("Einstellung fehlt")
	}
}

func TestCareSustainedLoad(t *testing.T) {
	e := newEnv(t)
	notes := &recNotifier{}
	e.s.Notify = notes
	now := time.Unix(1_800_000_000, 0)
	e.s.Now = func() time.Time { return now }
	cpu, mem := 90.0, int64(61<<20)
	hot := AppUsage{CPUPercent: &cpu, MemoryBytes: &mem}
	sample := func(row AppUsage) {
		e.s.observe(t.Context(), store.App{ID: "test", Name: "Demo"}, Care{CPU: 80, RAM: 60}, row, "healthy")
		now = now.Add(time.Minute)
	}
	sample(hot)
	sample(hot)
	sample(AppUsage{})
	for range 3 {
		sample(hot)
	}
	if len(notes.msgs) > 0 {
		t.Fatal(notes.msgs)
	}
	sample(hot)
	sample(hot)
	if len(notes.msgs) != 2 {
		t.Fatal(notes.msgs)
	}
	now = now.Add(5 * time.Minute)
	sample(hot)
	if len(notes.msgs) != 2 {
		t.Fatal(notes.msgs)
	}
	for range 3 {
		sample(hot)
	}
	if len(notes.msgs) != 4 {
		t.Fatal(notes.msgs)
	}
}

func TestCareProbe(t *testing.T) {
	e := newEnv(t)
	app := store.App{ID: "radarr", CatalogID: "radarr", Ports: map[string]int{}}
	cat, err := e.s.catalog()
	if err != nil {
		t.Fatal(err)
	}
	m, _ := cat.Get(app.ID)
	setPort := func(s *httptest.Server) {
		for _, p := range m.Ports {
			app.Ports[portKey(p)] = s.Listener.Addr().(*net.TCPAddr).Port
		}
	}
	for code, want := range map[int]string{401: "healthy", 302: "healthy", 503: "unhealthy"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "http://127.0.0.1:1")
			w.WriteHeader(code)
		}))
		setPort(srv)
		got := e.s.probe(t.Context(), app, []listedContainer{{State: "running"}})
		srv.Close()
		if got != want {
			t.Fatalf("%d: %s", code, got)
		}
	}
	if v := e.s.probe(t.Context(), app, []listedContainer{{State: "running"}}); v != "unreachable" {
		t.Fatal(v)
	}
	if v := e.s.probe(t.Context(), app, []listedContainer{{State: "restarting"}}); v != "restarting" {
		t.Fatal(v)
	}
}

type pruneRun struct{ calls int }

func (p *pruneRun) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if strings.Join(c.Args(), " ") != "image prune --force --filter until=168h" {
		return sysexec.Result{}, fmt.Errorf("unerlaubter Befehl")
	}
	if err := sysexec.Authorize(ctx, c); err != nil {
		return sysexec.Result{}, err
	}
	p.calls++
	return sysexec.Result{}, nil
}

func TestCareCleanup(t *testing.T) {
	e := newEnv(t)
	p := &pruneRun{}
	e.s.Run = p
	u := &UpdateChecker{S: e.s}
	ctx := t.Context()
	if err := e.s.SetCleanup(ctx, user, true); status(err) != 403 {
		t.Fatal(err)
	}
	u.cleanup(ctx)
	if err := e.s.SetCleanup(ctx, admin, true); err != nil {
		t.Fatal(err)
	}
	if err := e.s.acquire("demo", "update"); err != nil {
		t.Fatal(err)
	}
	u.cleanup(ctx)
	if p.calls != 0 {
		t.Fatal("unerwartete Bereinigung")
	}
	e.s.release("demo")
	u.cleanup(ctx)
	u.cleanup(ctx)
	if p.calls != 1 {
		t.Fatalf("%d Bereinigungen", p.calls)
	}
}

func TestCareDownload(t *testing.T) {
	var got download
	var p float64
	meter := downloadMeter{emit: func(f float64, d download) {
		if f < p || f > .8 {
			t.Fatal(f)
		}
		p, got = f, d
	}}
	meter.layer("init", 1, 1, false)
	if p != 0 {
		t.Fatal("Erste kleine Schicht darf den Balken nicht ans Ende springen lassen", p)
	}
	meter.layer("a", 10, 100, false)
	meter.last = time.Now().Add(-time.Second)
	meter.layer("a", 50, 100, false)
	if got.Received != 51 || got.Total != 101 || got.Speed <= 0 || got.ETA <= 0 {
		t.Fatal(got)
	}
	meter.layer("a", 0, 0, true)
	meter.last = time.Now().Add(-time.Second)
	meter.layer("b", 20, 200, false)
	if got.Received != 121 || got.Total != 301 {
		t.Fatal(got)
	}
	meter.layer("b", 0, 0, true)
	if got.Received != got.Total || got.ETA != 0 || got.Speed != 0 {
		t.Fatal(got)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "layer") {
		t.Fatal(string(raw))
	}
}

func TestCareUpdateRollback(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	const id = "nextcloud"
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: id, Pool: "tank", Settings: settingsFor[id]}))
	ds, err := e.stor.Dataset(ctx, "tank/appdata/"+id)
	if err != nil {
		t.Fatal(err)
	}
	data := e.s.hostPath(ds.Mountpoint)
	putLive(t, data, "alt")
	raw, err := e.s.composeConfig(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	images, _, err := composeImages(raw, id)
	if err != nil {
		t.Fatal(err)
	}
	r := &protectionRunner{next: e.s.Run, digests: map[string]string{}}
	for name, ref := range images {
		cid := fmt.Sprintf("%064x", len(r.entries)+1)
		r.entries = append(r.entries, psEntry{ID: cid, Service: name, State: "running", Image: ref})
		repo, _, _ := strings.Cut(ref, ":")
		r.digests["sha256:"+cid] = repo + "@sha256:" + cid
	}
	e.s.Run = r
	dest := t.TempDir()
	e.s.UpdateFolder = func(context.Context) (string, error) { return "/tank/sicherungen", nil }
	e.s.EnsureFolder = func(context.Context, string, bool) (string, error) { return dest, nil }
	if err := e.s.SetAutoUpdate(ctx, admin, id, true); err != nil {
		t.Fatal(err)
	}
	if err := e.s.SetCare(ctx, admin, id, Care{Rollback: true}); err != nil {
		t.Fatal(err)
	}
	e.run.set("up", true)
	job := e.finish(t)(e.s.Action(ctx, SystemActor, id, "update"))
	if job.State != store.JobFailed || !strings.Contains(job.Error, "wiederhergestellt") || len(r.overrides) != 2 {
		t.Fatalf("Update: %+v, %v", job, r.overrides)
	}
	if d := e.s.lastIssue(ctx, id); d == nil || d.Code != "update_reverted" {
		t.Fatalf("Diagnose %+v", d)
	}
	wantFiles(t, data, "alt", liveFiles...)
	if app := e.app(t, id); app.AutoUpdate || app.State != StateRunning {
		t.Fatalf("Status: %s auto=%v", app.State, app.AutoUpdate)
	}
}

func TestCareRestartLoops(t *testing.T) {
	var m careMonitor
	now := time.Now()
	for i, count := range []int{20, 21, 22, 22, 24, 0, 1, 1} {
		got := m.trackRestarts(now.Add(time.Duration(i)*time.Minute), map[string]containerDetail{"web": {RestartCount: count}})
		if got["web"] != (i == 2 || i == 4) {
			t.Fatalf("Runde %d, Zähler %d: %v", i, count, got)
		}
	}
}

// Auch ein anderes, für sich gültiges Archiv mit denselben App- und
// Versionsangaben darf beim automatischen Zurücksetzen nicht einspringen.
func TestCareRejectDifferentBackup(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	dest, src, live := t.TempDir(), t.TempDir(), t.TempDir()
	putLive(t, live, "bestehend")
	app := store.App{ID: "testapp", Custom: true}
	write := func(content string) BackupResult {
		t.Helper()
		putLive(t, src, content)
		b, err := e.s.writeBackup(ctx, app, src, true, dest, map[string]string{"app": "vorher"}, backupcrypt.Plan{}, func() {})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	one := write("erste")
	two := write("andere")
	f, err := OpenBackupFile(dest, two.File)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ar, err := openArchive(ctx, e.s.Crypt, f)
	if err != nil {
		t.Fatal(err)
	}
	man := ar.man
	ar.Close()
	check := func(expected []byte) error {
		_, err := e.s.extractBackup(context.WithValue(ctx, rollbackDigest{}, expected), dest, two.File, live, man)
		return err
	}
	if err := check(one.digest); err == nil || !strings.Contains(err.Error(), "geändert") {
		t.Fatalf("Ersetzung nicht erkannt: %v", err)
	}
	wantFiles(t, live, "bestehend", liveFiles...)
	if err := check(two.digest); err != nil {
		t.Fatal(err)
	}
}
