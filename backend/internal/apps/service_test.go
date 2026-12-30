package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"oraos/internal/fakesys"
	"oraos/internal/plans"
	"oraos/internal/storage"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

var (
	admin = plans.Actor{UserID: 1, UserName: "anna", IP: "127.0.0.1", Admin: true}
	user  = plans.Actor{UserID: 2, UserName: "ben", IP: "127.0.0.1"}
)

// failRunner lässt ausgewählte docker-compose-Befehle scheitern.
type failRunner struct {
	fs   *fakesys.System
	mu   sync.Mutex
	fail map[string]bool // z. B. "pull", "up"
}

func (r *failRunner) set(sub string, on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fail[sub] = on
}

func (r *failRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	args := c.Args()
	if c.Program() == sysexec.Docker && len(args) > 7 {
		r.mu.Lock()
		f := r.fail[args[7]]
		r.mu.Unlock()
		if f {
			if err := sysexec.Authorize(ctx, c); err != nil {
				return sysexec.Result{}, err
			}
			return sysexec.Result{ExitCode: 1, Stderr: []byte("simulated failure")},
				&sysexec.ExitError{Cmd: "docker", Code: 1, Stderr: "simulated failure"}
		}
	}
	return r.fs.Run(ctx, c)
}

type env struct {
	s    *Service
	st   *store.Store
	fs   *fakesys.System
	run  *failRunner
	stor *storage.Service
	tmp  string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	st := openTestStore(t, filepath.Join(tmp, "db"))
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateUser(ctx, "anna", "x", store.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(ctx, "ben", "x", store.RoleUser); err != nil {
		t.Fatal(err)
	}
	fs := fakesys.New()
	run := &failRunner{fs: fs, fail: map[string]bool{}}
	stor := &storage.Service{Store: st, Run: run, Disks: fs.Scanner(false)}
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
	cert := filepath.Join(tmp, "cert")
	if err := os.MkdirAll(cert, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(cert, "cert.pem"), []byte("CERT"), 0o600)
	_ = os.WriteFile(filepath.Join(cert, "key.pem"), []byte("KEY"), 0o600)
	s := &Service{
		Store: st, Run: run, Storage: stor,
		Dir:          filepath.Join(tmp, "apps"),
		CertDir:      cert,
		HostPath:     func(p string) string { return filepath.Join(tmp, "host", p) },
		Hostname:     func() string { return "oraos" },
		Addresses:    func() []string { return []string{"192.168.1.10"} },
		DeviceExists: func(string) bool { return false },
		Reserved:     []PortUse{{443, "tcp"}},
		Registry:     offlineRegistry("amd64"),
		Cat:          testCatalog(t),
	}
	t.Cleanup(func() {
		_ = s.Wait(context.Background())
		if _, err := st.VerifyAudit(context.Background()); err != nil {
			t.Errorf("Audit-Kette: %v", err)
		}
	})
	return &env{s: s, st: st, fs: fs, run: run, stor: stor, tmp: tmp}
}

// offlineRegistry: Tests fragen nie das echte Internet.
func offlineRegistry(arch string) *Registry {
	return &Registry{Arch: arch, Client: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("offline")
	})}}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// finish wartet, bis der Auftrag fertig ist, und liefert ihn.
func (e *env) finish(t *testing.T) func(store.Job, error) store.Job {
	return func(j store.Job, err error) store.Job { return e.finishJob(t, j, err) }
}

func (e *env) finishJob(t *testing.T, j store.Job, err error) store.Job {
	t.Helper()
	if err != nil {
		t.Fatalf("Auftrag nicht gestartet: %v", err)
	}
	e.s.wg.Wait()
	got, err := e.st.JobByID(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (e *env) mustDone(t *testing.T) func(store.Job, error) {
	return func(j store.Job, err error) { e.mustDoneJob(t, j, err) }
}

func (e *env) mustDoneJob(t *testing.T, j store.Job, err error) {
	t.Helper()
	got := e.finishJob(t, j, err)
	if got.State != store.JobDone {
		t.Fatalf("Auftrag %s: %s (%s)", got.Kind, got.State, got.Error)
	}
}

func (e *env) app(t *testing.T, id string) App {
	t.Helper()
	a, err := e.s.Get(context.Background(), id, "oraos.local:443")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func status(err error) int {
	var se *svc.Error
	if errors.As(err, &se) {
		return se.Status
	}
	return 0
}

var settingsFor = map[string]map[string]string{
	"nextcloud":     {"admin_password": "geheim12345"},
	"ora-music":     {"admin_password": "geheim12345"},
	"paperless-ngx": {"admin_password": "geheim12345"},
	"frps":          {"token": "tokentoken123", "dashboard_password": "geheim12345"},
	"frpc":          {"server_addr": "frp.example.org", "token": "tokentoken123", "admin_password": "geheim12345"},
}

func TestNginxProxyManagerPorts(t *testing.T) {
	const id = "nginx-proxy-manager"
	e := newEnv(t)
	ctx := context.Background()
	e.s.SetReserved([]PortUse{{80, "tcp"}, {443, "tcp"}})

	// Ein explizit gewählter belegter Port darf nicht still ersetzt werden.
	in := InstallInput{CatalogID: id, Pool: "tank", Ports: map[string]int{"https": 443}}
	if _, err := e.s.Install(ctx, admin, in); status(err) != 409 || !strings.Contains(err.Error(), "443") {
		t.Fatalf("NPM trotz belegtem 443: %v", err)
	}

	// Ohne Vorgabe bleiben Verwaltung und beide Weiterleitungen erreichbar.
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: id, Pool: "tank"}))
	p := e.app(t, id).Ports
	if p["web"] != 81 || p["http"] < 1024 || p["https"] < 1024 || p["http"] == p["https"] {
		t.Fatalf("Portvorschläge bei belegtem 80/443: %v", p)
	}

	e.s.SetReserved([]PortUse{{8080, "tcp"}, {8443, "tcp"}})
	ports := map[string]int{"web": 82, "http": 80, "https": 443}
	e.mustDone(t)(e.s.EditSettings(ctx, admin, id, SettingsInput{Ports: ports}))
	a := e.app(t, id)
	if !strings.Contains(a.WebURL, ":82") || a.Ports["web"] != 82 || a.Ports["http"] != 80 || a.Ports["https"] != 443 {
		t.Fatalf("Geänderte Ports: %v, Verwaltung: %s", a.Ports, a.WebURL)
	}
}

func TestInstallAllCatalogApps(t *testing.T) {
	e := newEnv(t)
	e.s.Cat = nil // hier liest der Dienst den eingebauten Katalog selbst, wie im Betrieb
	ctx := context.Background()
	cat, err := e.s.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat) < minCatalogApps {
		t.Fatalf("Katalog hat %d Apps", len(cat))
	}
	// Alle zusammen installieren nur die Kern-Apps (deren Ports sind aufeinander
	// abgestimmt); jede einzelne Katalog-App prüft TestCatalogAppsRender.
	cat = slices.DeleteFunc(cat, func(c CatalogApp) bool { return !slices.Contains(coreCatalogApps, c.ID) })
	if len(cat) != len(coreCatalogApps) {
		t.Fatalf("Kern-Apps: %d statt %d", len(cat), len(coreCatalogApps))
	}
	e.s.SetReserved([]PortUse{{8443, "tcp"}, {8080, "tcp"}})
	for _, c := range cat {
		if !c.Supported {
			t.Errorf("%s: nicht unterstützt", c.ID)
		}
		e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: c.ID, Pool: "tank", Settings: settingsFor[c.ID]}))
		a := e.app(t, c.ID)
		if a.State != StateRunning || a.Version != c.Version || a.UpdateAvailable {
			t.Errorf("%s: Zustand %s Version %s (%s)", c.ID, a.State, a.Version, a.Message)
		}
		if a.WebURL == "" || !strings.Contains(a.WebURL, "oraos.local:") {
			t.Errorf("%s: WebURL = %q", c.ID, a.WebURL)
		}
		if e.fs.Project("oraos-"+c.ID) != "running" {
			t.Errorf("%s: Projekt läuft nicht", c.ID)
		}
		env, err := os.ReadFile(filepath.Join(e.s.Dir, c.ID, ".env"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(env), "TZ='Etc/UTC'") {
			t.Errorf("%s: .env ohne TZ", c.ID)
		}
	}
	// Alle Ports sind verschieden (außer gleicher Port mit anderem Protokoll).
	seen := map[string]string{}
	apps, err := e.s.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range apps {
		for k, p := range a.Ports {
			key := protoOf(k) + ":" + strconv.Itoa(p)
			if other, dup := seen[key]; dup {
				t.Errorf("Port %s doppelt: %s und %s", key, other, a.ID)
			}
			seen[key] = a.ID
		}
	}
	// Im Katalog gelten jetzt alle Kern-Apps als installiert, die übrigen nicht.
	cat, _ = e.s.Catalog(ctx)
	for _, c := range cat {
		if core := slices.Contains(coreCatalogApps, c.ID); c.Installed != core {
			t.Errorf("%s: nicht als installiert markiert", c.ID)
		}
	}
	// Die Musik-App ist in beiden Rubriken über denselben Katalogeintrag erreichbar.
	for _, c := range cat {
		if c.ID == "ora-music" && (!slices.Contains(c.Category, "ora") || !slices.Contains(c.Category, "media")) {
			t.Errorf("ora-music: Kategorien = %v", c.Category)
		}
	}
	// Vaultwarden bekommt das Zertifikat.
	vw := e.app(t, "vaultwarden")
	if !strings.HasPrefix(vw.WebURL, "https://") {
		t.Errorf("vaultwarden WebURL = %q", vw.WebURL)
	}
	ds, _ := e.stor.Dataset(ctx, vw.Dataset)
	if b, err := os.ReadFile(filepath.Join(e.s.hostPath(ds.Mountpoint), "ssl", "cert.pem")); err != nil || string(b) != "CERT" {
		t.Errorf("Zertifikat fehlt: %v", err)
	}
	// Geheimnis von Nextcloud landet in .env und bleibt bei Updates gleich.
	nc, _ := os.ReadFile(filepath.Join(e.s.Dir, "nextcloud", ".env"))
	if !strings.Contains(string(nc), "ORAOS_SECRET_DB='") || !strings.Contains(string(nc), "192.168.1.10") {
		t.Errorf("nextcloud .env unvollständig:\n%s", nc)
	}
	e.mustDone(t)(e.s.Action(ctx, admin, "nextcloud", "update"))
	nc2, _ := os.ReadFile(filepath.Join(e.s.Dir, "nextcloud", ".env"))
	if string(nc) != string(nc2) {
		t.Error("Update hat die Einstellungen verändert")
	}
}

func TestInstallErrors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.s.Install(ctx, user, InstallInput{CatalogID: "jellyfin", Pool: "tank"}); status(err) != 403 {
		t.Errorf("Nicht-Admin: %v", err)
	}
	if _, err := e.s.Install(ctx, admin, InstallInput{CatalogID: "gibtsnicht", Pool: "tank"}); status(err) != 404 {
		t.Errorf("unbekannte App: %v", err)
	}
	if _, err := e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "nope"}); status(err) != 404 {
		t.Errorf("unbekannter Pool: %v", err)
	}
	if _, err := e.stor.CreateDataset(ctx, admin, "tank", "filme", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank/filme"}); status(err) != 400 {
		t.Errorf("Ordner statt Pool: %v", err)
	}
	if _, err := e.s.Install(ctx, admin, InstallInput{CatalogID: "nextcloud", Pool: "tank"}); status(err) != 400 ||
		!strings.Contains(err.Error()+userMsg(err), "ausfüllen") {
		t.Errorf("Pflichtfeld: %v", err)
	}
	if _, err := e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank", Settings: map[string]string{"x": "1"}}); status(err) != 400 {
		t.Errorf("unbekannte Einstellung: %v", err)
	}
	if _, err := e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank", Settings: map[string]string{"folder_media": "tank/gibtsnicht"}}); status(err) != 400 {
		t.Errorf("unbekannter Ordner: %v", err)
	}
	if _, err := e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank", Ports: map[string]int{"web": 443}}); status(err) != 409 {
		t.Errorf("reservierter Port: %v", err)
	}
	// Erfolgreich mit gewähltem Ordner, danach doppelt.
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank", Settings: map[string]string{"folder_media": "tank/filme"}}))
	if _, err := e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank"}); status(err) != 409 {
		t.Errorf("doppelt: %v", err)
	}
	envFile, _ := os.ReadFile(filepath.Join(e.s.Dir, "jellyfin", ".env"))
	if !strings.Contains(string(envFile), filepath.Join(e.tmp, "host", sysexec.MountRoot, "tank/filme")) {
		t.Errorf("gewählter Ordner fehlt in .env:\n%s", envFile)
	}
	// Ordner wird von der App genutzt.
	if got := e.s.InUse(ctx, "tank/filme"); len(got) != 1 {
		t.Errorf("InUse(tank/filme) = %v", got)
	}
	if got := e.s.InUse(ctx, "tank"); len(got) != 1 {
		t.Errorf("InUse(tank) = %v", got)
	}
	if got := e.s.InUse(ctx, "tank/anderes"); len(got) != 0 {
		t.Errorf("InUse(tank/anderes) = %v", got)
	}
}

func userMsg(err error) string {
	var se *svc.Error
	if errors.As(err, &se) {
		return se.Message
	}
	return ""
}

func TestPullFailureCleansUp(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.run.set("pull", true)
	j := e.finish(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "syncthing", Pool: "tank"}))
	if j.State != store.JobFailed || !strings.Contains(j.Error, "heruntergeladen") {
		t.Fatalf("Auftrag = %s %q", j.State, j.Error)
	}
	a := e.app(t, "syncthing")
	if a.State != StateError || a.Message == "" {
		t.Fatalf("App = %s %q", a.State, a.Message)
	}
	// Nach Behebung hilft "Aktualisieren".
	e.run.set("pull", false)
	e.mustDone(t)(e.s.Action(ctx, admin, "syncthing", "update"))
	if a := e.app(t, "syncthing"); a.State != StateRunning || a.Version == "" {
		t.Fatalf("nach Update: %s %q", a.State, a.Version)
	}
}

func TestUpdatePullFailureKeepsState(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank"}))
	e.run.set("pull", true)
	j := e.finish(t)(e.s.Action(ctx, admin, "jellyfin", "update"))
	if j.State != store.JobFailed {
		t.Fatalf("Update sollte scheitern")
	}
	if a := e.app(t, "jellyfin"); a.State != StateRunning {
		t.Fatalf("nach gescheitertem Download: %s", a.State)
	}
	e.run.set("pull", false)
	e.run.set("up", true)
	j = e.finish(t)(e.s.Action(ctx, admin, "jellyfin", "update"))
	if j.State != store.JobFailed || !strings.Contains(j.Error, "gestartet") || strings.Contains(j.Error, "Port") {
		t.Fatalf("Update = %s %q", j.State, j.Error)
	}
}

func TestActionsAndLogs(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank"}))
	e.mustDone(t)(e.s.Action(ctx, admin, "jellyfin", "stop"))
	if a := e.app(t, "jellyfin"); a.State != StateStopped {
		t.Fatalf("nach stop: %s", a.State)
	}
	e.mustDone(t)(e.s.Action(ctx, admin, "jellyfin", "start"))
	if a := e.app(t, "jellyfin"); a.State != StateRunning || len(a.Containers) != 1 {
		t.Fatalf("nach start: %s %v", a.State, a.Containers)
	}
	e.mustDone(t)(e.s.Action(ctx, admin, "jellyfin", "restart"))
	if _, err := e.s.Action(ctx, admin, "jellyfin", "explode"); status(err) != 400 {
		t.Errorf("unbekannte Aktion: %v", err)
	}
	if _, err := e.s.Action(ctx, user, "jellyfin", "stop"); status(err) != 403 {
		t.Errorf("Nicht-Admin: %v", err)
	}
	if _, err := e.s.Action(ctx, admin, "nope", "stop"); status(err) != 404 {
		t.Errorf("unbekannte App: %v", err)
	}
	lines, err := e.s.Logs(ctx, "jellyfin", 200)
	if err != nil || len(lines) == 0 {
		t.Fatalf("Logs = %v, %v", lines, err)
	}
	if lines, _ := e.s.Logs(ctx, "jellyfin", 1); len(lines) != 1 {
		t.Errorf("Logs(1) = %v", lines)
	}
	if _, err := e.s.Logs(ctx, "jellyfin", 0); status(err) != 400 {
		t.Errorf("Logs(0): %v", err)
	}
	// Belegt: zweite Aktion während der ersten.
	if err := e.s.acquire("jellyfin", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Action(ctx, admin, "jellyfin", "stop"); status(err) != 409 {
		t.Errorf("belegt: %v", err)
	}
	if !e.app(t, "jellyfin").Busy {
		t.Error("Busy nicht gesetzt")
	}
	if _, err := e.s.AppRef(ctx, "jellyfin"); status(err) != 409 {
		t.Errorf("AppRef belegt: %v", err)
	}
	e.s.release("jellyfin")
	ref, err := e.s.AppRef(ctx, "jellyfin")
	if err != nil || ref.Dataset != "tank/appdata/jellyfin" || ref.Project.File() == "" {
		t.Errorf("AppRef = %+v, %v", ref, err)
	}
}

func TestRemoveKeepsData(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "nextcloud", Pool: "tank", Settings: settingsFor["nextcloud"]}))
	ds, err := e.stor.Dataset(ctx, "tank/appdata/nextcloud")
	if err != nil || ds.Kind != "app" {
		t.Fatalf("Dataset = %+v, %v", ds, err)
	}
	secrets, _ := os.ReadFile(filepath.Join(e.s.hostPath(ds.Mountpoint), secretsFile))
	if _, err := e.s.Remove(ctx, user, "nextcloud"); status(err) != 403 {
		t.Errorf("Nicht-Admin: %v", err)
	}
	e.mustDone(t)(e.s.Remove(ctx, admin, "nextcloud"))
	if _, err := e.s.Get(ctx, "nextcloud", ""); status(err) != 404 {
		t.Errorf("nach Entfernen: %v", err)
	}
	if e.fs.Project("oraos-nextcloud") != "" {
		t.Error("Container noch vorhanden")
	}
	if _, err := os.Stat(filepath.Join(e.s.Dir, "nextcloud")); !errors.Is(err, os.ErrNotExist) {
		t.Error("Projektordner noch vorhanden")
	}
	if _, err := e.stor.Dataset(ctx, "tank/appdata/nextcloud"); err != nil {
		t.Error("Daten wurden gelöscht")
	}
	// Neu installieren nutzt dieselben Geheimnisse (Datenbank passt weiter).
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "nextcloud", Pool: "tank", Settings: settingsFor["nextcloud"]}))
	again, _ := os.ReadFile(filepath.Join(e.s.hostPath(ds.Mountpoint), secretsFile))
	if string(secrets) != string(again) || len(secrets) == 0 {
		t.Error("Geheimnisse haben sich geändert")
	}
	if _, err := e.s.Remove(ctx, admin, "nope"); status(err) != 404 {
		t.Errorf("unbekannte App: %v", err)
	}
}

func TestSystemDisk(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	in := InstallInput{CatalogID: "nextcloud", Pool: SystemDisk, Settings: settingsFor["nextcloud"]}
	if _, err := e.s.Install(ctx, admin, in); status(err) != 400 {
		t.Fatalf("ohne SystemDir: %v", err)
	}
	e.s.SystemDir = filepath.Join(e.tmp, "appdata")
	dir := filepath.Join(e.s.SystemDir, "nextcloud")

	e.mustDone(t)(e.s.Install(ctx, admin, in))
	a := e.app(t, "nextcloud")
	if a.Pool != SystemDisk || a.Dataset != "" || a.State != StateRunning {
		t.Fatalf("App = %+v", a)
	}
	if _, err := e.stor.Dataset(ctx, "tank/appdata/nextcloud"); status(err) != 404 {
		t.Errorf("Dataset angelegt: %v", err)
	}
	secrets, err := os.ReadFile(filepath.Join(dir, secretsFile))
	if err != nil || len(secrets) == 0 {
		t.Fatalf("Geheimnisse: %v", err)
	}
	env, _ := os.ReadFile(filepath.Join(e.s.Dir, "nextcloud", ".env"))
	if !strings.Contains(string(env), dir+"/") {
		t.Errorf(".env nutzt den Ordner nicht:\n%s", env)
	}
	e.mustDone(t)(e.s.Action(ctx, admin, "nextcloud", "update"))

	// Entfernen ohne Daten: Ordner bleibt, Neuinstallation nutzt ihn weiter.
	e.mustDone(t)(e.s.Remove(ctx, admin, "nextcloud"))
	e.mustDone(t)(e.s.Install(ctx, admin, in))
	if again, _ := os.ReadFile(filepath.Join(dir, secretsFile)); string(again) != string(secrets) {
		t.Error("Geheimnisse haben sich geändert")
	}

	ref, err := e.s.AppRef(ctx, "nextcloud")
	if err != nil || ref.DataDir != dir || ref.DataBytes == 0 || ref.Dataset != "" || ref.Pool != "" {
		t.Fatalf("AppRef = %+v, %v", ref, err)
	}

	// Ein fremder Ordner im Plan wird nie gelöscht.
	other := filepath.Join(e.tmp, "fremd")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	plan := func(dataDir string) store.Plan {
		b, _ := json.Marshal(plans.AppPlanParams{ID: "nextcloud", Name: "Nextcloud", DataDir: dataDir, DeleteData: true})
		return store.Plan{Action: plans.ActionAppRemove, Params: b}
	}
	if err := e.s.composeDown(ctx, "nextcloud"); err != nil {
		t.Fatal(err)
	}
	if err := e.s.AfterRemovePlan(ctx, plan(other)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("fremder Ordner wurde gelöscht")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Error("Datenordner wurde trotz falschem Plan gelöscht")
	}

	// Mit passendem Plan sind die Daten weg.
	e.mustDone(t)(e.s.Install(ctx, admin, in))
	if err := e.s.composeDown(ctx, "nextcloud"); err != nil {
		t.Fatal(err)
	}
	if err := e.s.AfterRemovePlan(ctx, plan(dir)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Datenordner noch da: %v", err)
	}
	if _, err := e.s.Get(ctx, "nextcloud", ""); status(err) != 404 {
		t.Errorf("App noch eingetragen: %v", err)
	}

	// Eigene App auf der Systemplatte.
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "meine-seite", Compose: customCompose, Pool: SystemDisk}))
	env, _ = os.ReadFile(filepath.Join(e.s.Dir, "meine-seite", ".env"))
	if !strings.Contains(string(env), filepath.Join(e.s.SystemDir, "meine-seite")) {
		t.Errorf(".env der eigenen App:\n%s", env)
	}
}

const customCompose = `services:
  web:
    image: nginx:1.27
    ports: ["8099:80"]
    volumes: ["${ORAOS_DATA}/html:/usr/share/nginx/html:ro"]
`

func TestCustomApp(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "meine-seite", Compose: customCompose, Pool: "tank"}))
	a := e.app(t, "meine-seite")
	if !a.Custom || a.State != StateRunning || a.Ports["p8099"] != 8099 || a.WebURL != "http://oraos.local:8099/" {
		t.Fatalf("App = %+v", a)
	}
	e.mustDone(t)(e.s.Action(ctx, admin, "meine-seite", "update"))

	for name, c := range map[string]CustomInput{
		"name":    {Name: "Meine Seite", Compose: customCompose, Pool: "tank"},
		"katalog": {Name: "jellyfin", Compose: customCompose, Pool: "tank"},
		"build":   {Name: "zwei", Compose: "services:\n  a:\n    build: .\n    image: x:1\n", Pool: "tank"},
	} {
		if _, err := e.s.InstallCustom(ctx, admin, c); status(err) < 400 || status(err) >= 500 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.s.InstallCustom(ctx, admin, CustomInput{Name: "meine-seite", Compose: customCompose, Pool: "tank"}); status(err) != 409 {
		t.Errorf("doppelt: %v", err)
	}

	bad := map[string]string{
		"privileged": "services:\n  a:\n    image: x:1\n    privileged: true\n",
		"socket":     "services:\n  a:\n    image: x:1\n    volumes: [\"/var/run/docker.sock:/s\"]\n",
		"etc":        "services:\n  a:\n    image: x:1\n    volumes: [\"/etc:/h\"]\n",
		"port":       "services:\n  a:\n    image: x:1\n    ports: [\"8099:80\"]\n",
		"system":     "services:\n  a:\n    image: x:1\n    ports: [\"445:445\"]\n",
	}
	for name, compose := range bad {
		t.Run(name, func(t *testing.T) {
			j := e.finish(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "boese-" + name, Compose: compose, Pool: "tank"}))
			if j.State != store.JobFailed || j.Error == "" {
				t.Fatalf("Auftrag = %s %q", j.State, j.Error)
			}
			if _, err := e.s.Get(ctx, "boese-"+name, ""); status(err) != 404 {
				t.Errorf("abgelehnte App ist noch eingetragen: %v", err)
			}
			if e.fs.Project("oraos-boese-"+name) != "" {
				t.Error("abgelehnte App wurde gestartet")
			}
		})
	}
}

// Apps aus oraOS 0.3 behalten ihren alten Ordner, neue landen in AppData.
func TestSystemDiskLegacyDir(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.s.SystemDir = filepath.Join(e.tmp, "DATA", "AppData")
	e.s.LegacySystemDir = filepath.Join(e.tmp, "appdata")
	old := filepath.Join(e.s.LegacySystemDir, "nextcloud")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, secretsFile), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "nextcloud", Pool: SystemDisk, Settings: settingsFor["nextcloud"]}))
	if ref, err := e.s.AppRef(ctx, "nextcloud"); err != nil || ref.DataDir != old {
		t.Errorf("alte App: %+v, %v", ref, err)
	}
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "neu", Compose: customCompose, Pool: SystemDisk}))
	if ref, err := e.s.AppRef(ctx, "neu"); err != nil || ref.DataDir != filepath.Join(e.s.SystemDir, "neu") {
		t.Errorf("neue App: %+v, %v", ref, err)
	}
}

// casaCompose ist eine Compose-Datei, wie sie in CasaOS- oder Portainer-
// Vorlagen üblich ist: env_file, relative Pfade, /DATA/AppData, Zeitzone.
const casaCompose = `name: vorlage-kino
services:
  app:
    image: lscr.io/linuxserver/jellyfin:latest
    container_name: kino
    env_file:
      - .env
      - ./stack.env
    environment:
      - PUID=${PUID}
      - TZ=${TZ}
      - SECRET=$${KEEP}
    ports:
      - "8096:8096"
    volumes:
      - ./config:/config
      - /DATA/AppData/$AppID/cache:/cache
      - /etc/localtime:/etc/localtime:ro
      - /DATA/Media:/media
    restart: unless-stopped
`

func TestCustomAppRealCompose(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	in := CustomInput{Name: "kino", Compose: casaCompose, Env: "DB_PASS=\"geh eim\"\nPUID=1234\n", Pool: "tank"}
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, in))
	a := e.app(t, "kino")
	if a.State != StateRunning || a.Ports["p8096"] != 8096 || e.fs.Project("oraos-kino") == "" {
		t.Fatalf("App = %+v", a)
	}
	dir := filepath.Join(e.tmp, "apps", "kino")
	read := func() string {
		b, err := os.ReadFile(filepath.Join(dir, "compose.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	first := read()
	var doc struct {
		Services map[string]struct {
			ContainerName string            `json:"container_name"`
			Environment   map[string]string `json:"environment"`
			Volumes       []struct {
				Source   string `json:"source"`
				ReadOnly bool   `json:"read_only"`
			} `json:"volumes"`
		} `json:"services"`
	}
	if err := json.Unmarshal([]byte(first), &doc); err != nil {
		t.Fatalf("compose.yaml: %v", err)
	}
	app := doc.Services["app"]
	if app.ContainerName != "kino" || app.Environment["DB_PASS"] != "geh eim" || app.Environment["PUID"] != "1234" ||
		app.Environment["TZ"] == "" || app.Environment["SECRET"] != "$${KEEP}" {
		t.Errorf("Dienst = %+v", app)
	}
	host := filepath.Join(e.tmp, "host") + string(filepath.Separator)
	if len(app.Volumes) != 4 {
		t.Fatalf("Volumes = %+v", app.Volumes)
	}
	for i, v := range app.Volumes {
		if v.Source == "/etc/localtime" {
			if !v.ReadOnly {
				t.Error("/etc/localtime beschreibbar")
			}
			continue
		}
		if !strings.HasPrefix(v.Source, host) {
			t.Errorf("Volume %d liegt nicht im Datenordner der App: %s", i, v.Source)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "stack.env")); !os.IsNotExist(err) {
		t.Errorf("Hilfsdatei stack.env liegt noch im Projektordner: %v", err)
	}

	// Ein Update rendert dieselbe Datei wieder.
	e.mustDone(t)(e.s.Action(ctx, admin, "kino", "update"))
	if got := read(); got != first {
		t.Errorf("Update ändert compose.yaml:\n%s\n---\n%s", first, got)
	}

	for name, c := range map[string]CustomInput{
		"env kaputt":    {Name: "zwei", Compose: casaCompose, Env: "nur text", Pool: "tank"},
		"env_file pfad": {Name: "drei", Compose: "services:\n  a:\n    image: x:1\n    env_file: /etc/shadow\n", Pool: "tank"},
	} {
		if _, err := e.s.InstallCustom(ctx, admin, c); status(err) < 400 || status(err) >= 500 {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Fremde Container-Namen anderer oraOS-Apps bleiben tabu.
	j := e.finish(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "vier", Pool: "tank",
		Compose: "services:\n  a:\n    image: x:1\n    container_name: oraos-kino\n"}))
	if j.State != store.JobFailed {
		t.Errorf("fremder Container-Name: %s", j.State)
	}
}

func TestRecover(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, id := range []string{"a1", "a2", "a3", "a4"} {
		if _, err := e.st.CreateApp(ctx, store.App{ID: id, Name: id, Pool: "tank", Dataset: "tank/apps/" + id,
			Ports: map[string]int{}, Settings: map[string]string{}, State: StateRunning}); err != nil {
			t.Fatal(err)
		}
	}
	_ = e.st.SetAppState(ctx, "a1", StateInstalling, "")
	_ = e.st.SetAppState(ctx, "a2", StateUpdating, "")
	_ = e.st.SetAppState(ctx, "a3", StateRemoving, "")
	if err := e.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"a1": StateError, "a2": StateError, "a3": StateError, "a4": StateRunning} {
		a, _ := e.st.AppByID(ctx, id)
		if a.State != want {
			t.Errorf("%s: %s, erwartet %s", id, a.State, want)
		}
	}
}

func TestShutdownRejectsNewJobs(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.s.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank"}); status(err) != 503 {
		t.Errorf("beim Herunterfahren: %v", err)
	}
}

func TestUnavailable(t *testing.T) {
	s := &Service{}
	if _, err := s.List(context.Background(), ""); status(err) != 503 {
		t.Errorf("ohne Abhängigkeiten: %v", err)
	}
	if s.InUse(context.Background(), "tank") != nil {
		t.Error("InUse ohne Store")
	}
}

func TestPortsOfInstalledAppsAreTaken(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "adguardhome", Pool: "tank"}))
	cat, err := e.s.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(cat, func(c CatalogApp) bool { return c.ID == "jellyfin" })
	if i < 0 {
		t.Fatal("jellyfin fehlt")
	}
	web := cat[i].Ports[0]
	if web.Suggested == 0 {
		t.Fatalf("kein Vorschlag: %+v", web)
	}
	ag := e.app(t, "adguardhome")
	if _, err := e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank", Ports: map[string]int{"web": ag.Ports["web"]}}); status(err) != 409 ||
		!strings.Contains(userMsg(err), "AdGuard") {
		t.Errorf("Port einer anderen App: %v (%s)", err, userMsg(err))
	}
}

func TestReservedPortsCanMove(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// Standard: 443 gehört oraOS, 80 ist frei (z. B. für einen Reverse-Proxy).
	pp, err := e.s.usedPorts(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if pp.free(PortUse{443, "tcp"}) || !pp.free(PortUse{80, "tcp"}) {
		t.Errorf("Standard: %+v", pp.used)
	}
	// Nach dem Wechsel der Weboberfläche auf 8443 ist 443 frei.
	e.s.SetReserved([]PortUse{{8443, "tcp"}})
	if pp, _ = e.s.usedPorts(ctx, ""); !pp.free(PortUse{443, "tcp"}) || pp.free(PortUse{8443, "tcp"}) {
		t.Errorf("nach Wechsel: %+v", pp.used)
	}
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "adguardhome", Pool: "tank"}))
	ag := e.app(t, "adguardhome")
	if got := e.s.PortOwner(ctx, ag.Ports["web"]); got == "" {
		t.Error("PortOwner kennt AdGuard nicht")
	}
	if got := e.s.PortOwner(ctx, 1); got != "" {
		t.Errorf("PortOwner(1) = %q", got)
	}
}

// listContainer ist ein Container, wie ihn docker ps und compose ps melden.
type listContainer struct {
	project, names, image, state, status string
	name, health                         string // Angaben von compose ps
}

// listDocker beantwortet docker ps und docker compose ps aus derselben Liste.
type listDocker struct {
	list  []listContainer
	calls []string
	ps    func() (string, error) // ersetzt die Antwort auf docker ps
}

func (d *listDocker) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if err := sysexec.Authorize(ctx, c); err != nil {
		return sysexec.Result{}, err
	}
	args := c.Args()
	d.calls = append(d.calls, args[0])
	if args[0] == "ps" && d.ps != nil {
		out, err := d.ps()
		return sysexec.Result{Stdout: []byte(out)}, err
	}
	var out []byte
	for i, c := range d.list {
		var e map[string]string
		switch {
		case args[0] == "ps":
			e = map[string]string{"id": strconv.Itoa(i), "name": c.names, "image": c.image, "state": c.state, "status": c.status, "project": c.project}
		case args[0] == "compose" && args[7] == "ps" && args[2] == c.project:
			e = map[string]string{"Name": c.name, "Image": c.image, "State": c.state, "Status": c.status, "Health": c.health}
		default:
			continue
		}
		b, _ := json.Marshal(e)
		out = append(append(out, b...), '\n')
	}
	return sysexec.Result{Stdout: out}, nil
}

func newListEnv(t *testing.T, d *listDocker, apps ...store.App) *env {
	t.Helper()
	e := newEnv(t)
	for _, a := range apps {
		a.Name, a.Custom = a.ID, true
		addUsageApp(t, e, a)
	}
	e.s.Run = d
	return e
}

// listText fasst Zustand und Container der App-Liste lesbar zusammen.
func listText(t *testing.T, s *Service) string {
	t.Helper()
	list, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range list {
		if a.Containers == nil {
			t.Errorf("%s: containers wäre null statt []", a.ID)
		}
		line := a.ID + " " + a.State
		for _, c := range a.Containers {
			line += " " + strings.Join([]string{c.Name, c.State, c.Health, c.Image}, "|")
		}
		out = append(out, line)
	}
	return strings.Join(out, "; ")
}

func TestListContainers(t *testing.T) {
	const run, digest = "running", "ghcr.io/x/web:1@sha256:abc"
	tests := []struct {
		name   string
		stored string
		list   []listContainer
		want   string
	}{
		{"Gesundheit, Image und Reihenfolge", StateRunning, []listContainer{
			{"oraos-foo", "oraos-foo-web-1", digest, run, "Up 2 hours (healthy)", "oraos-foo-web-1", "healthy"},
			{"oraos-foo", "oraos-foo-db-1", "postgres:16", run, "Up 3 seconds (health: starting)", "oraos-foo-db-1", "starting"},
			{"oraos-foo", "oraos-foo-api-1", "api", run, "Up Less than a second (unhealthy)", "oraos-foo-api-1", "unhealthy"},
			{"oraos-foo", "oraos-foo-zz-1", "zz", run, "Up 5 minutes", "oraos-foo-zz-1", ""},
		}, "foo running oraos-foo-api-1|running|unhealthy|api oraos-foo-db-1|running|starting|postgres:16 " +
			"oraos-foo-web-1|running|healthy|" + digest + " oraos-foo-zz-1|running||zz"},
		{"Verlinkte Container behalten ihren Namen", StateRunning, []listContainer{
			{"oraos-foo", "oraos-foo-web-1/db,db_eigen", "db", run, "Up 1 second", "db_eigen", ""},
		}, "foo running db_eigen|running||db"},
		{"Pausiert ist keine Gesundheit", StateRunning, []listContainer{
			{"oraos-foo", "p", "x", "paused", "Up 2 hours (Paused)", "p", ""},
			{"oraos-foo", "r", "x", "restarting", "Restarting (1) 3 seconds ago", "r", ""},
		}, "foo partial p|paused||x r|restarting||x"},
		{"Beendet", StateRunning, []listContainer{
			{"oraos-foo", "a", "x", "exited", "Exited (0) 2 days ago", "a", ""},
		}, "foo stopped a|exited||x"},
		{"Fremde und ähnlich benannte Projekte", StateRunning, []listContainer{
			{"foo", "a", "x", run, "Up 1 second", "a", ""},
			{"oraos-foo-bar", "b", "x", run, "Up 1 second", "b", ""},
			{"", "c", "x", run, "Up 1 second", "c", ""},
		}, "foo stopped"},
		{"Fehler ohne Container bleibt Fehler", StateError, nil, "foo error"},
		{"Laufende Aktion behält ihren Zustand", StateUpdating, []listContainer{
			{"oraos-foo", "a", "x", "exited", "Exited (0) 1 second ago", "a", ""},
		}, "foo updating a|exited||x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &listDocker{list: tt.list}
			e := newListEnv(t, d, store.App{ID: "foo", State: tt.stored})
			if got := listText(t, e.s); got != tt.want {
				t.Errorf("Liste = %q\nerwartet %q", got, tt.want)
			}
			// Die Details fragen weiterhin compose ps und zeigen dasselbe.
			list, _ := e.s.List(context.Background(), "")
			one, err := e.s.Get(context.Background(), "foo", "")
			l, _ := json.Marshal(list[0])
			if g, _ := json.Marshal(one); err != nil || string(l) != string(g) {
				t.Errorf("Liste und Details verschieden: %v\n%s\n%s", err, l, g)
			}
		})
	}
}

func TestListAsksDockerOnce(t *testing.T) {
	up := func(id string) listContainer {
		return listContainer{project: "oraos-" + id, names: id, image: "x", state: "exited", status: "Exited (0) 1 second ago"}
	}
	apps := []store.App{{ID: "a", State: StateRunning}, {ID: "b", State: StateRunning}, {ID: "c", State: StateError}, {ID: "weg", State: StateRunning}}
	const stored = "a running; b running; c error; weg running"
	tests := []struct {
		name  string
		apps  []store.App
		ps    func() (string, error)
		want  string
		calls string
	}{
		{"Keine Apps: kein Aufruf", nil, nil, "", ""},
		{"Ohne Compose-Datei gilt der gespeicherte Zustand", apps, nil, "a stopped a|exited||x; b stopped b|exited||x; c error; weg running", "ps"},
		{"Docker nicht erreichbar", apps, func() (string, error) { return "", errGone }, stored, "ps"},
		{"Unlesbare Antwort", apps, func() (string, error) { return "kaputt\n", nil }, stored, "ps"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &listDocker{list: []listContainer{up("a"), up("b"), up("weg")}, ps: tt.ps}
			e := newListEnv(t, d, tt.apps...)
			if len(tt.apps) > 0 {
				p, _ := e.s.project("weg")
				if err := os.Remove(p.File()); err != nil {
					t.Fatal(err)
				}
			}
			if got := listText(t, e.s); got != tt.want {
				t.Errorf("Liste = %q, erwartet %q", got, tt.want)
			}
			if got := strings.Join(d.calls, " "); got != tt.calls {
				t.Errorf("Docker-Aufrufe = %q, erwartet %q", got, tt.calls)
			}
		})
	}
}

func TestListLinkHost(t *testing.T) {
	ports := map[string]int{"a": 8080, "b": 8081}
	tests := []struct {
		name, host, want string
		calls            int
	}{
		{"Name aus der Anfrage", "nas.lan:8443", "nas.lan", 0},
		{"IPv6 aus der Anfrage", "[fd00::1]:8443", "[fd00::1]", 0},
		{"Leer: Rechnername nur einmal", "", "oraos.local", 1},
		{"Ungültig: Rechnername nur einmal", "a/b", "oraos.local", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newListEnv(t, &listDocker{}, store.App{ID: "a"}, store.App{ID: "b"})
			for id, port := range ports {
				if err := e.st.UpdateAppPorts(context.Background(), id, map[string]int{"web": port}); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			e.s.Hostname = func() string { calls++; return "oraos" }
			list, err := e.s.List(context.Background(), tt.host)
			if err != nil || len(list) != 2 {
				t.Fatalf("List = %v, %v", list, err)
			}
			for _, a := range list {
				if want := fmt.Sprintf("http://%s:%d/", tt.want, ports[a.ID]); a.WebURL != want {
					t.Errorf("%s: WebURL = %q, erwartet %q", a.ID, a.WebURL, want)
				}
			}
			if calls != tt.calls {
				t.Errorf("Rechnername %d-mal abgefragt, erwartet %d", calls, tt.calls)
			}
		})
	}
}

// Home muss parallele Installationen auch nach einem Neuladen und ohne
// Auswertung der (für alle Apps gleichen) Fortschrittstexte zuordnen können.
func TestInstallProgressAppID(t *testing.T) {
	for _, id := range []string{"radarr", "demo"} {
		t.Run(id, func(t *testing.T) {
			e := newEnv(t)
			e.s.SystemDir = t.TempDir()
			var events []store.Job
			e.s.OnJob = func(j store.Job) { events = append(events, j) }
			var first store.Job
			var err error
			if id == "demo" {
				first, err = e.s.InstallCustom(t.Context(), admin, CustomInput{Name: id, Pool: SystemDisk, Compose: "services:\n  web:\n    image: nginx:latest\n"})
			} else {
				first, err = e.s.Install(t.Context(), admin, InstallInput{CatalogID: id, Pool: SystemDisk})
			}
			e.mustDoneJob(t, first, err)
			var progress bool
			for _, j := range append(events, first) {
				var result map[string]string
				if j.Kind != JobInstall || j.ID != first.ID || json.Unmarshal(j.Result, &result) != nil || len(result) != 1 || result["appId"] != id {
					t.Fatalf("%s bei %.2f: Ergebnis %s, erwartet nur appId %q", j.State, j.Progress, j.Result, id)
				}
				if j.State == store.JobRunning && j.Progress > 0 && j.Progress < 1 {
					progress = true
				}
			}
			if !progress || events[len(events)-1].State != store.JobDone {
				t.Fatal("Fortschritt oder Abschluss fehlt")
			}
		})
	}
}
