package apps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Bekannte Abweichungen des Katalogs (Stand platforms.json). Ändert sich beim
// Erneuern etwas, fallen die Tests auf – dann hier bewusst nachtragen.
var (
	// Images, die es beim Hersteller nicht mehr gibt.
	unverifiedImages = []string{"technorabilia/portainer-tools:latest"}
	// Im Katalog für ARM angegeben, mindestens ein Image gibt es aber nur für
	// Intel/AMD: Der Store bietet sie auf ARM nicht an.
	arm64Missing = []string{"calcom", "chrome", "pd3f", "spacedrive"}
	// Nur für Intel/AMD freigegeben, obwohl alle Images ARM anbieten. Eine
	// Freigabe braucht erst einen Test auf einem ARM-Gerät.
	arm64Candidates = []string{}
)

const (
	catalogTotal = 335
	catalogAMD64 = 334
	catalogARM64 = 291
)

func TestPlatformDataComplete(t *testing.T) {
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	known := knownPlatforms()
	used, missing := map[string]bool{}, map[string]bool{}
	for _, m := range cat.Apps() {
		images, err := serviceImages(m.Compose)
		if err != nil || len(images) == 0 {
			t.Fatalf("%s: %v %v", m.ID, images, err)
		}
		for _, i := range images {
			used[i.Image] = true
			p, ok := known[i.Image]
			if !ok {
				missing[i.Image] = true
				continue
			}
			if !digestRe.MatchString(p.Digest) || len(p.Checked) != len("2026-01-01") || len(p.Arch) == 0 ||
				!slices.Equal(p.Arch, cleanArch(slices.Clone(p.Arch))) {
				t.Errorf("%s: unvollständiger Eintrag %+v", i.Image, p)
			}
		}
	}
	if got := sortedKeys(missing); !slices.Equal(got, unverifiedImages) {
		t.Errorf("ungeprüfte Images: %v – mit ORAOS_REFRESH_PLATFORMS=1 nachholen", got)
	}
	for img := range known {
		if !used[img] {
			t.Errorf("%s steht in platforms.json, aber in keiner App", img)
		}
	}
	t.Logf("%d Images im Katalog, %d geprüft", len(used), len(known))
}

// Zählung pro Architektur und Beleg: Für jede freigegebene ARM-App bietet
// jedes einzelne Image ARM an.
func TestCatalogCountPerArch(t *testing.T) {
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	known := knownPlatforms()
	count := map[string]int{}
	var dropped, candidates []string
	for _, m := range cat.Apps() {
		images, _ := serviceImages(m.Compose)
		for _, a := range m.compat.arch {
			count[a]++
			for _, img := range images {
				if !slices.Contains(known[img.Image].Arch, a) {
					t.Errorf("%s: %s für %s ohne Beleg freigegeben", m.ID, img.Image, a)
				}
			}
		}
		all := !slices.ContainsFunc(images, func(i serviceImage) bool { return !slices.Contains(known[i.Image].Arch, "arm64") })
		declared := slices.Contains(m.Requirements.Arch, "arm64")
		switch {
		case m.supports("arm64") && (!declared || !all):
			t.Errorf("%s: für ARM freigegeben ohne Beleg", m.ID)
		case declared && !all:
			dropped = append(dropped, m.ID)
		case !declared && all:
			candidates = append(candidates, m.ID)
		}
		for _, a := range catalogArchs {
			if why := m.unsupported(a); m.supports(a) != (why.De == "") || (why.De == "") != (why.En == "") {
				t.Errorf("%s/%s: läuft=%v, Grund=%+v", m.ID, a, m.supports(a), why)
			}
		}
	}
	if len(cat.Apps()) != catalogTotal || count["amd64"] != catalogAMD64 || count["arm64"] != catalogARM64 {
		t.Errorf("Apps=%d amd64=%d arm64=%d", len(cat.Apps()), count["amd64"], count["arm64"])
	}
	slices.Sort(dropped)
	slices.Sort(candidates)
	if !slices.Equal(dropped, arm64Missing) || !slices.Equal(candidates, arm64Candidates) {
		t.Errorf("ARM angegeben, Image fehlt: %v\nARM möglich, nicht freigegeben: %v", dropped, candidates)
	}
}

func TestCatalogCompatRules(t *testing.T) {
	m := &Manifest{Name: "Probe", Compose: []byte("services:\n  app: {image: \"x/app:1\"}\n  db: {image: \"x/db:1\"}\n")}
	both, amd := []string{"amd64", "arm64"}, []string{"amd64"}
	for _, c := range []struct {
		name     string
		declared []string
		known    map[string]imagePlatforms
		want     []string
		reason   string
	}{
		{"alle belegt", both, map[string]imagePlatforms{"x/app:1": {Arch: both}, "x/db:1": {Arch: both}}, both, ""},
		{"ein Dienst fehlt", both, map[string]imagePlatforms{"x/app:1": {Arch: both}, "x/db:1": {Arch: amd}}, amd, "x/db:1"},
		{"ungeprüft", both, map[string]imagePlatforms{"x/app:1": {Arch: both}}, []string{}, "nicht verifiziert"},
		{"nicht freigegeben", amd, map[string]imagePlatforms{"x/app:1": {Arch: both}, "x/db:1": {Arch: both}}, amd, "nur für Intel/AMD (amd64) freigegeben"},
	} {
		m.Requirements.Arch = c.declared
		got, err := catalogCompat(m, c.known)
		if err != nil || !slices.Equal(got.arch, c.want) || !strings.Contains(got.reason["arm64"].De, c.reason) || (c.reason == "") != (got.reason["arm64"].De == "") {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
	// Auch Intel/AMD wird abgelehnt, wenn das Image nachweislich fehlt.
	m.Requirements.Arch = both
	got, _ := catalogCompat(m, map[string]imagePlatforms{"x/app:1": {Arch: []string{"arm64"}}, "x/db:1": {Arch: both}})
	if !slices.Equal(got.arch, []string{"arm64"}) || !strings.Contains(got.reason["amd64"].En, "only for ARM (arm64)") {
		t.Errorf("nur ARM: %+v", got)
	}
}

func setBinfmt(t *testing.T, names ...string) {
	t.Helper()
	old, dir := binfmtDir, t.TempDir()
	binfmtDir = dir
	t.Cleanup(func() { binfmtDir = old })
	if err := os.WriteFile(filepath.Join(dir, "status"), []byte("enabled\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("enabled\ninterpreter /usr/bin/qemu\nflags: POF\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRunsOnAndPlatform(t *testing.T) {
	setBinfmt(t)
	for _, c := range []struct {
		host, arch string
		want       bool
	}{
		{"amd64", "amd64", true}, {"amd64", "386", true}, {"amd64", "arm64", false}, {"amd64", "arm", false},
		{"arm64", "arm64", true}, {"arm64", "arm", true}, {"arm64", "amd64", false}, {"arm64", "../x", false},
	} {
		if runsOn(c.host, c.arch) != c.want {
			t.Errorf("runsOn(%s, %s) != %v", c.host, c.arch, c.want)
		}
	}
	setBinfmt(t, "qemu-x86_64")
	if !runsOn("arm64", "amd64") || runsOn("arm64", "386") {
		t.Error("Emulator nicht erkannt")
	}
	for in, want := range map[string]string{"": "", "linux": "", "linux/arm64/v8": "arm64", "linux/amd64": "amd64", "arm64": "arm64", "linux/x86_64": "amd64", "aarch64": "arm64"} {
		if got := platformArch(in); got != want {
			t.Errorf("platformArch(%q) = %q", in, got)
		}
	}
}

// Der Store zeigt auf einem ARM-Gerät ohne jede Abfrage, was läuft und warum
// etwas nicht läuft; installieren geht dort nur, was belegt ist.
func TestStoreOnARM(t *testing.T) {
	setBinfmt(t)
	e := newEnv(t)
	ctx := context.Background()
	asked := 0
	e.s.Registry = &Registry{Arch: "arm64", Client: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		asked++
		return nil, os.ErrDeadlineExceeded
	})}}
	list, err := e.s.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ok := 0
	byID := map[string]CatalogApp{}
	for _, a := range list {
		byID[a.ID] = a
		if a.Supported {
			ok++
		}
		if a.Supported != slices.Contains(a.Architectures, "arm64") || a.Supported != (a.UnsupportedReason == "") {
			t.Errorf("%s: %+v", a.ID, a)
		}
	}
	if ok != catalogARM64 || asked != 0 {
		t.Fatalf("%d Apps laufen, %d Abfragen", ok, asked)
	}
	if a := byID["audacity"]; !strings.Contains(a.UnsupportedReason, "linuxserver/audacity") || !strings.Contains(a.UnsupportedReasonEn, "not available for ARM") {
		t.Fatalf("audacity: %+v", a)
	}
	_, err = e.s.Install(ctx, admin, InstallInput{CatalogID: "audacity", Pool: "tank"})
	if err == nil || status(err) != 400 || !strings.Contains(err.Error(), "linuxserver/audacity") {
		t.Fatalf("Installieren: %v", err)
	}
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank"}))
}

// archRunner zählt Compose-Befehle und gibt vor, welche Architektur die
// geladenen Images haben.
type archRunner struct {
	*digestRunner
	mu   sync.Mutex
	arch string
	cmds []string
}

func (r *archRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	args := c.Args()
	r.mu.Lock()
	if c.Program() == sysexec.Docker && len(args) > 7 {
		r.cmds = append(r.cmds, args[7])
	}
	arch := r.arch
	r.mu.Unlock()
	res, err := r.digestRunner.Run(ctx, c)
	if arch != "" && err == nil && len(args) == 5 && args[0] == "image" && args[1] == "inspect" {
		res.Stdout = []byte(`{"Os":"linux","Architecture":"` + arch + `",` + string(res.Stdout[1:]))
	}
	return res, err
}

func (r *archRunner) ran(cmd string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.cmds, cmd)
}

func (r *archRunner) reset(arch string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cmds, r.arch = nil, arch
}

func (f *fakeRegistry) setArch(arch ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.arch = arch
}

func armEnv(t *testing.T) (*env, *fakeRegistry, *archRunner) {
	t.Helper()
	setBinfmt(t)
	e := newEnv(t)
	f := newFakeRegistry(t)
	run := &archRunner{digestRunner: &digestRunner{inner: e.run, reg: f, local: dgA}}
	e.s.Run = run
	e.s.Registry = f.registry()
	e.s.Registry.Arch = "arm64"
	return e, f, run
}

const twoServices = "services:\n  web:\n    image: x/web:1\n    ports: [\"8099:80\"]\n  db:\n    image: x/db:1\n"

func TestCustomAppArchBeforePull(t *testing.T) {
	e, f, run := armEnv(t)
	ctx := context.Background()
	f.setArch("amd64")
	j := e.finish(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "falsch", Compose: twoServices, Pool: "tank"}))
	if j.State != store.JobFailed || !strings.Contains(j.Error, "x/db:1") || !strings.Contains(j.Error, "ARM (arm64)") || run.ran("pull") || run.ran("up") {
		t.Fatalf("Auftrag %s: %s, Befehle %v", j.State, j.Error, run.cmds)
	}
	// Eine unpassende Vorgabe in der Compose-Datei steht ohne Abfrage fest.
	f.set(dgE, "2")
	f.setArch()
	heads := f.heads
	j = e.finish(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "vorgabe", Compose: "services:\n  web:\n    image: x/web:1\n    platform: linux/amd64\n", Pool: "tank"}))
	if j.State != store.JobFailed || !strings.Contains(j.Error, "platform: linux/amd64") || f.heads != heads {
		t.Fatalf("Auftrag %s: %s", j.State, j.Error)
	}
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "richtig", Compose: strings.Replace(twoServices, "8099", "8098", 1), Pool: "tank"}))
}

// Ist die Registry nicht prüfbar, zählt vor dem Start, was geladen wurde.
func TestArchAfterPull(t *testing.T) {
	e, f, run := armEnv(t)
	f.down = true
	run.reset("amd64")
	j := e.finish(t)(e.s.InstallCustom(context.Background(), admin, CustomInput{Name: "falsch", Compose: twoServices, Pool: "tank"}))
	if j.State != store.JobFailed || !strings.Contains(j.Error, "nur für Intel/AMD (amd64)") || !run.ran("pull") || run.ran("up") {
		t.Fatalf("Auftrag %s: %s, Befehle %v", j.State, j.Error, run.cmds)
	}
	run.reset("arm64")
	e.mustDone(t)(e.s.InstallCustom(context.Background(), admin, CustomInput{Name: "richtig", Compose: strings.Replace(twoServices, "8099", "8098", 1), Pool: "tank"}))
}

// Neue Fassung nur für Intel/AMD: nicht anbieten, nicht automatisch
// einspielen und auch von Hand nichts anfassen.
func TestUpdateArchBlocked(t *testing.T) {
	e, f, run := armEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank"}))
	if err := e.s.SetAutoUpdate(ctx, admin, "jellyfin", true); err != nil {
		t.Fatal(err)
	}
	f.set(dgE, "10.12.0")
	f.setArch("amd64")
	run.reset("")
	if found, err := e.s.CheckUpdates(ctx); err != nil || len(found) != 0 {
		t.Fatalf("Prüfung = %v %v", found, err)
	}
	a := e.app(t, "jellyfin")
	if a.UpdateAvailable || a.NewVersion != "" || a.UpdateBlocked == nil || !strings.Contains(a.UpdateBlocked.De, "ARM (arm64)") || !strings.Contains(a.UpdateBlocked.En, "not available") {
		t.Fatalf("App = %+v", a)
	}
	if st := e.s.UpdatesStatus(ctx); st.Error != "" || st.Available != 0 {
		t.Fatalf("Status = %+v", st)
	}
	gets := f.gets
	j := e.finish(t)(e.s.Action(ctx, admin, "jellyfin", "update"))
	if j.State != store.JobFailed || !strings.Contains(j.Error, "jellyfin") || !strings.Contains(j.Error, "nur für Intel/AMD") {
		t.Fatalf("Auftrag %s: %s", j.State, j.Error)
	}
	if f.gets != gets {
		t.Error("dieselbe Fassung zweimal bei der Registry geprüft")
	}
	if a := e.app(t, "jellyfin"); a.State != StateRunning || run.ran("pull") || run.ran("up") || run.ran("stop") {
		t.Fatalf("laufende App angefasst: %s %v", a.State, run.cmds)
	}
	// Reicht der Hersteller ARM nach, geht alles wieder.
	f.set(dgF, "10.12.1")
	f.setArch()
	if found, err := e.s.CheckUpdates(ctx); err != nil || len(found) != 1 {
		t.Fatalf("Prüfung = %v %v", found, err)
	}
	if a := e.app(t, "jellyfin"); !a.UpdateAvailable || a.UpdateBlocked != nil {
		t.Fatalf("App = %+v", a)
	}
	e.mustDone(t)(e.s.Action(ctx, admin, "jellyfin", "update"))
}

func TestRegistryPlatforms(t *testing.T) {
	f := newFakeRegistry(t)
	ref, _ := parseImageRef("ghcr.io/x/app:1")
	got, err := f.registry().Platforms(context.Background(), ref, dgB)
	if err != nil || !slices.Equal(got, []string{"amd64", "arm64"}) {
		t.Fatalf("Index: %v %v", got, err)
	}
	// Eine Adresse, die nur zu einer anderen Registry weiterleitet: Das Token
	// gilt dort, wo die Anmeldung verlangt wurde.
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(f.srv.URL, "127.0.0.1", "localhost", 1)+r.URL.Path, http.StatusFound)
	}))
	defer front.Close()
	reg := &Registry{Client: front.Client(), Base: func(string) string { return front.URL }, HubAPI: front.URL, Arch: "arm64"}
	if d, err := reg.Digest(context.Background(), ref); err != nil || d != dgB {
		t.Fatalf("Weiterleitung: %q %v", d, err)
	}
}

func TestUnsupportedMessage(t *testing.T) {
	want := "Das Image x gibt es nicht."
	if got := message(errArch(Localized{De: want}), "allgemein"); got != want {
		t.Fatalf("Meldung = %q", got)
	}
	if got := message(&pullError{svc.Conflict("other", want)}, "allgemein"); got == want {
		t.Fatal("andere Fehler behalten ihre Meldung")
	}
}

func TestPlatformEmulationConsent(t *testing.T) {
	e, _, run := armEnv(t)
	ctx := context.Background()
	in := InstallInput{CatalogID: "audacity", Pool: "tank", Emulate: true}
	const qemu = "qemu-x86_64"
	check := func(state string) {
		t.Helper()
		apps, err := e.s.Catalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, a := range apps {
			if a.ID == "audacity" {
				found = true
				if a.Supported || a.Emulation != state || !slices.Equal(a.Architectures, []string{"amd64"}) {
					t.Fatalf("Audacity: %+v", a)
				}
			} else if (a.Supported || !slices.Contains(a.Architectures, "amd64")) && a.Emulation != "" {
				t.Fatalf("unerwartete Emulation: %s", a.ID)
			}
		}
		if !found {
			t.Fatal("Audacity fehlt")
		}
	}
	deny := func() {
		t.Helper()
		if _, err := e.s.Install(ctx, admin, in); err == nil || status(err) != 400 || run.ran("pull") {
			t.Fatalf("erwartete Ablehnung: %v", err)
		}
	}
	check("setup")
	deny()
	setBinfmt(t, qemu)
	write := func(name, b string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(binfmtDir, name), []byte(b), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(qemu, "enabled\nflags: PO\n")
	deny()
	write(qemu, "enabled\nflags: POF\n")
	write("status", "disabled\n")
	deny()
	write("status", "enabled\n")
	check("available")
	in.Emulate = false
	deny()
	in.Emulate = true
	run.reset("amd64")
	e.mustDone(t)(e.s.Install(ctx, admin, in))
	ov, err := e.s.loadOverride(in.CatalogID)
	if err != nil || !ov.Emulate {
		t.Fatalf("Zustimmung fehlt: %v %v", ov, err)
	}
	raw, err := os.ReadFile(filepath.Join(e.s.Dir, in.CatalogID, "compose.yaml"))
	if err != nil || !strings.Contains(string(raw), "linux/amd64") {
		t.Fatalf("Plattform fehlt: %v", err)
	}
	run.reset("")
	write("status", "disabled\n")
	j := e.finish(t)(e.s.Action(ctx, admin, in.CatalogID, "update"))
	if j.State != store.JobFailed || run.ran("pull") || run.ran("stop") {
		t.Fatalf("Update ohne QEMU: %v", j.State)
	}
}

func TestPlatformEmulationServices(t *testing.T) {
	setBinfmt(t, "qemu-x86_64")
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	mixed, translated := 0, 0
	for _, m := range cat.Apps() {
		if !m.canEmulate("arm64") {
			continue
		}
		if _, err := m.composeFor("arm64", false); err == nil {
			t.Fatalf("%s ohne Zustimmung", m.ID)
		}
		raw, err := m.composeFor("arm64", true)
		if err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		if err := Precheck(raw); err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		before, _ := serviceImages(m.Compose)
		after, err := serviceImages(raw)
		if err != nil || len(before) != len(after) {
			t.Fatalf("%s: Dienste verändert", m.ID)
		}
		native, emulated := false, false
		for j, i := range before {
			if slices.Contains(knownPlatforms()[i.Image].Arch, "arm64") {
				native = true
			} else {
				i.Platform = "linux/amd64"
				emulated = true
			}
			if i != after[j] {
				t.Fatalf("%s: %+v statt %+v", m.ID, after[j], i)
			}
		}
		if emulated {
			translated++
			if native {
				mixed++
			}
		} else {
			t.Errorf("%s: kein AMD64-Dienst nötig", m.ID)
		}
	}
	if mixed == 0 || translated != catalogAMD64-catalogARM64-len(arm64Candidates) {
		t.Fatalf("gemischt: %d, übersetzt: %d", mixed, translated)
	}
	t.Logf("%d Apps mit AMD64-Diensten, davon %d gemischt", translated, mixed)
}
