package apps

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/store"
	"oraos/internal/sysexec"
)

func TestParseImageRef(t *testing.T) {
	for _, c := range []struct {
		in             string
		reg, repo, tag string
		ok             bool
	}{
		{"postgres:17-alpine", dockerHubRegistry, "library/postgres", "17-alpine", true},
		{"nginx", dockerHubRegistry, "library/nginx", "latest", true},
		{"docker.io/jc21/nginx-proxy-manager:latest", dockerHubRegistry, "jc21/nginx-proxy-manager", "latest", true},
		{"ghcr.io/immich-app/immich-server:release", "ghcr.io", "immich-app/immich-server", "release", true},
		{"lscr.io/linuxserver/sonarr", "lscr.io", "linuxserver/sonarr", "latest", true},
		{"localhost:5000/app:1", "localhost:5000", "app", "1", true},
		{"nginx@sha256:" + strings.Repeat("a", 64), "", "", "", false},
		{"Nginx:latest", "", "", "", false},
		{"nginx:-x", "", "", "", false},
		{"", "", "", "", false},
	} {
		r, ok := parseImageRef(c.in)
		if ok != c.ok || (ok && (r.Registry != c.reg || r.Repo != c.repo || r.Tag != c.tag)) {
			t.Errorf("parseImageRef(%q) = %+v %v", c.in, r, ok)
		}
	}
	k, d, ok := repoDigest("postgres@sha256:" + strings.Repeat("b", 64))
	if !ok || k != dockerHubRegistry+"/library/postgres" || !strings.HasSuffix(d, "bbbb") {
		t.Errorf("repoDigest = %q %q %v", k, d, ok)
	}
}

func TestLabelVersionAndBestTag(t *testing.T) {
	if v := labelVersion(map[string]string{"org.opencontainers.image.version": "v1.2.3"}); v != "v1.2.3" {
		t.Errorf("oci = %q", v)
	}
	if v := labelVersion(map[string]string{"org.opencontainers.image.version": "latest", "build_version": "Linuxserver.io version:- 4.0.14.2939-ls270 Build-date:- 2025-01-01"}); v != "4.0.14.2939-ls270" {
		t.Errorf("lsio = %q", v)
	}
	if v := labelVersion(map[string]string{"version": "eine Beschreibung"}); v != "" {
		t.Errorf("Text = %q", v)
	}
	if v := bestVersionTag([]string{"17", "17-alpine", "17.2-alpine", "17.2"}, "17-alpine"); v != "17.2-alpine" {
		t.Errorf("alpine = %q", v)
	}
	if v := bestVersionTag([]string{"2", "2.0", "2.0.2", "2.0.2-slim"}, "latest"); v != "2.0.2" {
		t.Errorf("latest = %q", v)
	}
}

// fakeRegistry ahmt eine Registry mit Bearer-Anmeldung nach. Jedes Repo
// zeigt mit jedem Tag auf digest (änderbar), Version steht im Label.
type fakeRegistry struct {
	mu      sync.Mutex
	srv     *httptest.Server
	digest  string
	version string
	hubTag  string // Docker-Hub-Tag mit Versionsnummer ("" = keiner)
	heads   int
	gets    int
	down    bool
	arch    []string // Architekturen im Index (nil = arm64 und amd64)
}

const (
	dgA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	dgB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	dgP = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	dgC = "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	dgE = "sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	dgF = "sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
)

func newFakeRegistry(t *testing.T) *fakeRegistry {
	f := &fakeRegistry{digest: dgB, version: "2.1.0"}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRegistry) set(digest, version string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.digest, f.version = digest, version
}

func (f *fakeRegistry) registry() *Registry {
	return &Registry{Client: f.srv.Client(), Base: func(string) string { return f.srv.URL }, HubAPI: f.srv.URL, Arch: "amd64"}
}

func (f *fakeRegistry) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	p := r.URL.Path
	switch {
	case p == "/token":
		if !strings.HasPrefix(r.URL.Query().Get("scope"), "repository:") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "tok"})
		return
	case strings.HasPrefix(p, "/v2/repositories/"):
		res := []map[string]string{{"name": "latest", "digest": f.digest}}
		if f.hubTag != "" {
			res = append(res, map[string]string{"name": f.hubTag, "digest": f.digest})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": res})
		return
	}
	if r.Header.Get("Authorization") != "Bearer tok" {
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+f.srv.URL+`/token",service="fake"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	i := strings.LastIndex(p, "/")
	ref := p[i+1:]
	switch {
	case strings.Contains(p, "/manifests/") && r.Method == http.MethodHead:
		f.heads++
		w.Header().Set("Docker-Content-Digest", f.digest)
	case strings.Contains(p, "/manifests/") && ref == f.digest:
		f.gets++
		arch := f.arch
		if arch == nil {
			arch = []string{"arm64", "amd64"}
		}
		list := []map[string]any{}
		for _, a := range arch {
			dg := dgP
			if a == "arm64" {
				dg = dgA
			}
			list = append(list, map[string]any{"digest": dg, "platform": map[string]string{"os": "linux", "architecture": a}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"mediaType": mtOCIIndex, "manifests": list})
	case strings.Contains(p, "/manifests/") && ref == dgP:
		f.gets++
		_ = json.NewEncoder(w).Encode(map[string]any{"mediaType": mtOCIManifest, "config": map[string]string{"digest": dgC}})
	case strings.Contains(p, "/blobs/") && ref == dgC:
		_ = json.NewEncoder(w).Encode(map[string]any{"config": map[string]any{"Labels": map[string]string{"org.opencontainers.image.version": f.version}}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestRegistryDigestAndVersion(t *testing.T) {
	f := newFakeRegistry(t)
	reg := f.registry()
	ctx := context.Background()
	ref, _ := parseImageRef("ghcr.io/x/app:release")
	d, err := reg.Digest(ctx, ref)
	if err != nil || d != dgB {
		t.Fatalf("Digest = %q %v", d, err)
	}
	v, err := reg.Version(ctx, ref, d)
	if err != nil || v != "2.1.0" {
		t.Fatalf("Version = %q %v", v, err)
	}
	// Docker Hub: Versionsnummer aus dem passenden Tag (ohne Manifest-Abruf).
	f.hubTag = "2.1.1"
	hub, _ := parseImageRef("louislam/uptime-kuma:2")
	before := f.gets
	if v, err := reg.Version(ctx, hub, dgB); err != nil || v != "2.1.1" || f.gets != before {
		t.Fatalf("Hub-Version = %q %v (gets %d→%d)", v, err, before, f.gets)
	}
	// Fester Tag ohne weiteren Tag mit Nummer: der Tag selbst ist die Version.
	f.hubTag = "v0.72.1"
	fixed, _ := parseImageRef("fatedier/frps:v0.72.1")
	if v, err := reg.Version(ctx, fixed, dgB); err != nil || v != "v0.72.1" {
		t.Fatalf("Version fester Tag = %q %v", v, err)
	}
	missing, _ := parseImageRef("ghcr.io/x/app:nope")
	f.digest = ""
	if _, err := reg.Digest(ctx, missing); err == nil {
		t.Fatal("Digest ohne Header sollte scheitern")
	}
}

// digestRunner liefert für „docker image inspect“ lokale Digests und setzt
// sie bei „compose pull“ auf den Stand der Registry.
type digestRunner struct {
	inner  sysexec.Runner
	reg    *fakeRegistry
	mu     sync.Mutex
	local  string
	labels map[string]string
	prunes int
}

func (d *digestRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	args := c.Args()
	if c.Program() == sysexec.Docker && len(args) == 5 && args[0] == "image" && args[1] == "inspect" {
		if err := sysexec.Authorize(ctx, c); err != nil {
			return sysexec.Result{}, err
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		name := args[4]
		if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
			name = name[:i]
		}
		labels := d.labels
		if labels == nil {
			labels = map[string]string{}
		}
		b, _ := json.Marshal(map[string]any{"RepoDigests": []string{name + "@" + d.local}, "Config": map[string]any{"Labels": labels}})
		return sysexec.Result{Stdout: b}, nil
	}
	if c.Program() == sysexec.Docker && len(args) > 1 && args[0] == "image" && args[1] == "prune" {
		d.mu.Lock()
		d.prunes++
		d.mu.Unlock()
	}
	if c.Program() == sysexec.Docker && len(args) > 7 && args[7] == "pull" {
		d.reg.mu.Lock()
		dg := d.reg.digest
		d.reg.mu.Unlock()
		d.mu.Lock()
		d.local = dg
		d.mu.Unlock()
	}
	return d.inner.Run(ctx, c)
}

func TestCheckUpdatesAndAutoUpdate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	f := newFakeRegistry(t)
	dr := &digestRunner{inner: e.run, reg: f, local: dgA}
	e.s.Run = dr
	e.s.Registry = f.registry()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank"}))
	// Nach der Installation ist das Image aktuell.
	if found, err := e.s.CheckUpdates(ctx); err != nil || len(found) != 0 {
		t.Fatalf("erste Prüfung = %v %v", found, err)
	}
	if a := e.app(t, "jellyfin"); a.ImageUpdate || a.UpdateAvailable {
		t.Fatalf("sollte aktuell sein: %+v", a)
	}
	// Der Hersteller veröffentlicht eine neue Version.
	f.set(dgE, "10.11.0")
	found, err := e.s.CheckUpdates(ctx)
	if err != nil || len(found) != 1 || found[0] != "jellyfin" {
		t.Fatalf("Prüfung = %v %v", found, err)
	}
	a := e.app(t, "jellyfin")
	if !a.ImageUpdate || !a.UpdateAvailable || a.NewVersion != "10.11.0" {
		t.Fatalf("Update nicht erkannt: %+v", a)
	}
	// Nur einmal melden.
	if found, _ := e.s.CheckUpdates(ctx); len(found) != 0 {
		t.Fatalf("doppelt gemeldet: %v", found)
	}
	if st := e.s.UpdatesStatus(ctx); st.Available != 1 || st.CheckedAt == 0 || st.Checking {
		t.Fatalf("Status = %+v", st)
	}
	// Auto-Update einschalten: nur für Administratoren.
	if err := e.s.SetAutoUpdate(ctx, user, "jellyfin", true); status(err) != 403 {
		t.Fatalf("Benutzer: %v", err)
	}
	if err := e.s.SetAutoUpdate(ctx, admin, "jellyfin", true); err != nil {
		t.Fatal(err)
	}
	if !e.app(t, "jellyfin").AutoUpdate {
		t.Fatal("AutoUpdate nicht gesetzt")
	}
	// Täglicher Lauf: neue Version → Meldung und automatisches Update.
	f.set(dgF, "10.12.0")
	n := &recNotifier{}
	now := time.Now()
	u := &UpdateChecker{S: e.s, Notify: n, Now: func() time.Time { return now },
		Location: func(context.Context) *time.Location { return time.UTC }}
	// Letzte Prüfung liegt vor dem Termin.
	e.s.upd.mu.Lock()
	st := e.s.loadStateLocked(ctx)
	st.CheckedAt, st.TriedAt = 0, 0
	e.s.saveStateLocked(ctx, st)
	e.s.upd.mu.Unlock()
	u.Tick(ctx)
	e.s.wg.Wait()
	if len(n.msgs) == 0 || !strings.Contains(n.msgs[0], "10.12.0") || !strings.Contains(n.msgs[0], "automatisch") {
		t.Fatalf("Meldungen = %v", n.msgs)
	}
	a = e.app(t, "jellyfin")
	if a.ImageUpdate || a.UpdateAvailable || a.ImageVersion != "10.12.0" || a.State != StateRunning {
		t.Fatalf("nach Auto-Update: %+v", a)
	}
	if dr.prunes != 0 {
		t.Fatal("ohne aktivierte Bereinigung wurden Images entfernt")
	}
	jobs, _ := e.st.ListJobs(ctx, 50)
	if len(jobs) == 0 || jobs[0].State != store.JobDone {
		t.Fatalf("Auftrag: %+v", jobs)
	}
	// Gleicher Tag: keine zweite Prüfung.
	heads := f.heads
	u.Tick(ctx)
	if f.heads != heads {
		t.Fatal("zweite Prüfung am selben Tag")
	}
	// Registry nicht erreichbar: alter Stand bleibt, Fehler wird gemeldet.
	f.mu.Lock()
	f.down = true
	f.mu.Unlock()
	if _, err := e.s.CheckUpdates(ctx); err == nil {
		t.Fatal("Prüfung ohne Registry sollte scheitern")
	}
	if st := e.s.UpdatesStatus(ctx); st.Error == "" {
		t.Fatalf("kein Fehler im Status: %+v", st)
	}
}

type recNotifier struct {
	mu   sync.Mutex
	msgs []string
}

func (r *recNotifier) Notify(_ context.Context, _, title, msg, _ string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, title+": "+msg)
}

// Die echte Version steht gleich nach der Installation fest – auch bei
// „latest“ und ohne tägliche Prüfung.
func TestVersionRightAfterInstall(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	f := newFakeRegistry(t)
	f.hubTag = "10.10.7"
	dr := &digestRunner{inner: e.run, reg: f, local: dgA}
	e.s.Run = dr
	e.s.Registry = f.registry()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank"}))
	e.s.wg.Wait()
	if a := e.app(t, "jellyfin"); a.ImageVersion != "10.10.7" || a.UpdateAvailable {
		t.Fatalf("nach der Installation: %+v", a)
	}
	if st := e.s.UpdatesStatus(ctx); st.CheckedAt != 0 {
		t.Fatalf("keine volle Prüfung erwartet: %+v", st)
	}

	// Ohne Registry: die Nummer aus dem Image-Label genügt.
	f.mu.Lock()
	f.down = true
	f.mu.Unlock()
	dr.mu.Lock()
	dr.labels = map[string]string{"org.opencontainers.image.version": "10.10.8"}
	dr.mu.Unlock()
	e.s.refreshVersion(ctx, "jellyfin")
	if a := e.app(t, "jellyfin"); a.ImageVersion != "10.10.8" {
		t.Fatalf("offline: %+v", a)
	}

	// Apps ohne Eintrag (installiert vor dieser Version) werden beim Start
	// nachgeschlagen.
	e.s.upd.mu.Lock()
	st := e.s.loadStateLocked(ctx)
	delete(st.Apps, "jellyfin")
	e.s.saveStateLocked(ctx, st)
	e.s.upd.mu.Unlock()
	if a := e.app(t, "jellyfin"); a.ImageVersion != "" {
		t.Fatalf("Eintrag nicht gelöscht: %+v", a)
	}
	u := &UpdateChecker{S: e.s, Disabled: "dev"}
	u.Run(ctx, time.Millisecond)
	if a := e.app(t, "jellyfin"); a.ImageVersion != "10.10.8" {
		t.Fatalf("nach dem Start: %+v", a)
	}

	// Gelöschte Apps kommen nicht zurück.
	e.mustDone(t)(e.s.Remove(ctx, admin, "jellyfin"))
	e.s.refreshVersion(ctx, "jellyfin")
	e.s.upd.mu.Lock()
	_, left := e.s.loadStateLocked(ctx).Apps["jellyfin"]
	e.s.upd.mu.Unlock()
	if left {
		t.Fatal("gelöschte App wieder im Update-Status")
	}
}
