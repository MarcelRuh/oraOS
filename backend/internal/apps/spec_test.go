package apps

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"oraos/internal/store"
)

func TestApplyOverride(t *testing.T) {
	compose := []byte("services:\n  app:\n    image: x:1\n    environment:\n      TZ: ${TZ}\n      A: alt\n    ports:\n      - 80:80\n")
	ov := &override{
		Ports:   []ExtraPort{{Container: 53, Host: 1053, Protocol: "udp"}},
		Folders: []ExtraFolder{{Folder: "/DATA/Media", Path: "/media", ReadOnly: true}},
		Env:     map[string]string{"A": "neu", "B": "a$b"},
	}
	out, err := applyOverride(compose, ov, []string{"/srv/Media"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1053:53/udp", "/srv/Media:/media:ro", "A: neu", "B: a$$b", "TZ: ${TZ}", "- 80:80"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("%q fehlt:\n%s", want, out)
		}
	}
	if strings.Contains(string(out), "alt") {
		t.Errorf("alter Wert noch da:\n%s", out)
	}
	// environment als Liste.
	list := []byte("services:\n  app:\n    image: x:1\n    environment:\n      - A=alt\n      - C=c\n")
	out, err = applyOverride(list, &override{Env: map[string]string{"A": "neu"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "- A=neu") || strings.Contains(string(out), "A=alt") || !strings.Contains(string(out), "- C=c") {
		t.Errorf("Liste:\n%s", out)
	}
	// Ohne Änderungen bleibt die Datei, wie sie ist.
	if out, _ := applyOverride(compose, &override{}, nil); string(out) != string(compose) {
		t.Error("leere Änderung verändert die Datei")
	}
}

func TestEditCatalogExtras(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	host := filepath.Join(e.tmp, "host", "DATA")
	media := filepath.Join(host, "Media")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatal(err)
	}
	e.s.Folder = func(_ context.Context, p string) (string, error) {
		h := filepath.Join(e.tmp, "host", p)
		if fi, err := os.Stat(h); err != nil || !fi.IsDir() {
			return "", errors.New("fehlt")
		}
		return h, nil
	}
	e.s.FolderRoots = func(context.Context) []string { return []string{host} }

	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "adguardhome", Pool: "tank", Settings: settingsFor["adguardhome"]}))
	cfg, err := e.s.Config(ctx, admin, "adguardhome")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.ExtraPorts) != 0 || len(cfg.ExtraFolders) != 0 || len(cfg.Variables) == 0 {
		t.Fatalf("Config = %+v", cfg)
	}
	var tz EnvVar
	for _, v := range cfg.Variables {
		if v.Key == "TZ" {
			tz = v
		}
	}
	if !tz.Locked || !tz.Catalog {
		t.Errorf("TZ = %+v", tz)
	}

	extra := &ExtraInput{
		Ports:   []ExtraPort{{Container: 8443, Host: 18443}, {Container: 853, Host: 1853, Protocol: "udp"}},
		Folders: []ExtraFolder{{Folder: "/DATA/Media", Path: "/media", ReadOnly: true}},
		Env:     append(cfg.Variables, EnvVar{Key: "GRUSS", Value: "a$b"}),
	}
	e.mustDone(t)(e.s.EditSettings(ctx, admin, "adguardhome", SettingsInput{Extra: extra}))
	a := e.app(t, "adguardhome")
	if a.State != StateRunning || a.Ports["extra-8443"] != 18443 || a.Ports["extra-853/udp"] != 1853 {
		t.Fatalf("App = %+v", a)
	}
	check := func(when string) {
		t.Helper()
		b, _ := os.ReadFile(filepath.Join(e.s.Dir, "adguardhome", "compose.yaml"))
		for _, want := range []string{"18443:8443/tcp", "1853:853/udp", media + ":/media:ro", "GRUSS: a$$b"} {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s: %q fehlt:\n%s", when, want, b)
			}
		}
	}
	check("nach Änderung")
	cfg, _ = e.s.Config(ctx, admin, "adguardhome")
	if len(cfg.ExtraPorts) != 2 || len(cfg.ExtraFolders) != 1 || cfg.ExtraFolders[0].Folder != "/DATA/Media" {
		t.Errorf("Config = %+v", cfg)
	}
	found := false
	for _, v := range cfg.Variables {
		found = found || (v.Key == "GRUSS" && v.Value == "a$b" && !v.Catalog)
	}
	if !found {
		t.Errorf("Variablen = %+v", cfg.Variables)
	}

	// Ohne „extra“ bleiben die Änderungen; auch ein Update behält sie.
	e.mustDone(t)(e.s.EditSettings(ctx, admin, "adguardhome", SettingsInput{}))
	check("nach Änderung ohne extra")
	e.mustDone(t)(e.s.Action(ctx, admin, "adguardhome", "update"))
	check("nach Update")
	if a := e.app(t, "adguardhome"); a.Ports["extra-8443"] != 18443 {
		t.Errorf("Ports nach Update = %v", a.Ports)
	}

	// Ungültige Eingaben werden sofort abgelehnt.
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "seite", Compose: customCompose, Pool: "tank"}))
	for name, c := range map[string]struct {
		in   ExtraInput
		code int
	}{
		"tz":        {ExtraInput{Env: []EnvVar{{Key: "TZ", Value: "Europe/Berlin"}}}, 400},
		"name":      {ExtraInput{Env: []EnvVar{{Key: "1A", Value: "x"}}}, 400},
		"steuer":    {ExtraInput{Env: []EnvVar{{Key: "A", Value: "a\nb"}}}, 400},
		"wurzel":    {ExtraInput{Folders: []ExtraFolder{{Folder: "/DATA/Media", Path: "/"}}}, 400},
		"belegt":    {ExtraInput{Folders: []ExtraFolder{{Folder: "/DATA/Media", Path: "/opt/adguardhome/work"}}}, 400},
		"system":    {ExtraInput{Folders: []ExtraFolder{{Folder: "/DATA/Media", Path: "/proc/x"}}}, 400},
		"doppelpkt": {ExtraInput{Folders: []ExtraFolder{{Folder: "/DATA/Media", Path: "/a:b"}}}, 400},
		"fehlt":     {ExtraInput{Folders: []ExtraFolder{{Folder: "/DATA/Fehlt", Path: "/x"}}}, 400},
		"appdaten":  {ExtraInput{Folders: []ExtraFolder{{Folder: "/", Path: "/x"}}}, 400},
		"proto":     {ExtraInput{Ports: []ExtraPort{{Container: 1, Host: 1, Protocol: "sctp"}}}, 400},
		"bereich":   {ExtraInput{Ports: []ExtraPort{{Container: 80, Host: 70000}}}, 400},
		"doppelt":   {ExtraInput{Ports: []ExtraPort{{Container: 80, Host: 18001}, {Container: 80, Host: 18002}}}, 400},
		"besetzt":   {ExtraInput{Ports: []ExtraPort{{Container: 80, Host: 8099}}}, 409},
	} {
		in := c.in
		if _, err := e.s.EditSettings(ctx, admin, "adguardhome", SettingsInput{Extra: &in}); status(err) != c.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	check("nach Ablehnungen")

	// Pull-Fehler: Datei mit den Änderungen und compose.yaml bleiben, wie sie waren.
	before := e.snapshot("adguardhome")
	e.run.set("pull", true)
	j := e.finish(t)(e.s.EditSettings(ctx, admin, "adguardhome", SettingsInput{Extra: &ExtraInput{}}))
	e.run.set("pull", false)
	if j.State != store.JobFailed {
		t.Fatalf("Auftrag = %s", j.State)
	}
	if after := e.snapshot("adguardhome"); !reflect.DeepEqual(before, after) {
		t.Error("Dateien nach Pull-Fehler verändert")
	}
	if _, err := os.Stat(filepath.Join(e.s.Dir, "adguardhome", overrideFile)); err != nil {
		t.Errorf("%s nach Pull-Fehler: %v", overrideFile, err)
	}
	check("nach Pull-Fehler")

	// Leere Eingabe entfernt alles wieder.
	e.mustDone(t)(e.s.EditSettings(ctx, admin, "adguardhome", SettingsInput{Extra: &ExtraInput{}}))
	if a := e.app(t, "adguardhome"); len(extraPorts(a.Ports)) != 0 {
		t.Errorf("Ports = %v", a.Ports)
	}
	if _, err := os.Stat(filepath.Join(e.s.Dir, "adguardhome", overrideFile)); !os.IsNotExist(err) {
		t.Errorf("%s noch da: %v", overrideFile, err)
	}
	b, _ := os.ReadFile(filepath.Join(e.s.Dir, "adguardhome", "compose.yaml"))
	if strings.Contains(string(b), "18443") || strings.Contains(string(b), "GRUSS") {
		t.Errorf("compose.yaml:\n%s", b)
	}

	// Umwandeln in eine eigene App nimmt die Änderungen mit und löscht die Datei.
	e.mustDone(t)(e.s.EditSettings(ctx, admin, "adguardhome", SettingsInput{Extra: extra}))
	cfg, _ = e.s.Config(ctx, admin, "adguardhome")
	e.mustDone(t)(e.s.EditCompose(ctx, admin, "adguardhome", ComposeInput{Compose: cfg.Compose, Env: cfg.Env}))
	if a := e.app(t, "adguardhome"); !a.Custom || a.State != StateRunning {
		t.Fatalf("App = %+v", a)
	}
	if _, err := os.Stat(filepath.Join(e.s.Dir, "adguardhome", overrideFile)); !os.IsNotExist(err) {
		t.Errorf("%s nach Umwandeln noch da: %v", overrideFile, err)
	}
}

func TestInstallWithExtras(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	host := filepath.Join(e.tmp, "host", "DATA")
	media := filepath.Join(host, "Media")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatal(err)
	}
	e.s.Folder = func(_ context.Context, p string) (string, error) {
		h := filepath.Join(e.tmp, "host", p)
		if fi, err := os.Stat(h); err != nil || !fi.IsDir() {
			return "", errors.New("fehlt")
		}
		return h, nil
	}
	e.s.FolderRoots = func(context.Context) []string { return []string{host} }

	// Der Katalog liefert die Variablen für das Formular.
	cat, err := e.s.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var vars []EnvVar
	for _, c := range cat {
		if c.Variables == nil {
			t.Errorf("%s: Variables ist nil", c.ID)
		}
		if c.ID == "adguardhome" {
			vars = c.Variables
		}
	}
	tz := slices.IndexFunc(vars, func(v EnvVar) bool { return v.Key == "TZ" })
	if tz < 0 || !vars[tz].Locked || !vars[tz].Catalog {
		t.Fatalf("Variablen = %+v", vars)
	}

	// Ungültige Formularwerte: abgelehnt, nichts angelegt.
	for name, c := range map[string]struct {
		in   ExtraInput
		code int
	}{
		"tz":      {ExtraInput{Env: []EnvVar{{Key: "TZ", Value: "Europe/Berlin"}}}, 400},
		"belegt":  {ExtraInput{Folders: []ExtraFolder{{Folder: "/DATA/Media", Path: "/opt/adguardhome/work"}}}, 400},
		"fehlt":   {ExtraInput{Folders: []ExtraFolder{{Folder: "/DATA/Fehlt", Path: "/x"}}}, 400},
		"doppelt": {ExtraInput{Ports: []ExtraPort{{Container: 80, Host: 18001}, {Container: 80, Host: 18002}}}, 400},
	} {
		in := c.in
		_, err := e.s.Install(ctx, admin, InstallInput{CatalogID: "adguardhome", Pool: "tank", Settings: settingsFor["adguardhome"], Extra: &in})
		if status(err) != c.code {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := e.s.Store.AppByID(ctx, "adguardhome"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s: App angelegt (%v)", name, err)
		}
	}

	// Reste einer früheren Installation wirken nicht mit.
	if err := os.MkdirAll(filepath.Join(e.s.Dir, "adguardhome"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.s.Dir, "adguardhome", overrideFile), []byte(`{"env":{"ALT":"1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	extra := &ExtraInput{
		Ports:   []ExtraPort{{Container: 8443, Host: 18443}},
		Folders: []ExtraFolder{{Folder: "/DATA/Media", Path: "/media", ReadOnly: true}},
		Env:     append(slices.Clone(vars), EnvVar{Key: "GRUSS", Value: "hallo"}),
	}
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "adguardhome", Pool: "tank", Settings: settingsFor["adguardhome"], Extra: extra}))
	a := e.app(t, "adguardhome")
	if a.State != StateRunning || a.Ports["extra-8443"] != 18443 {
		t.Fatalf("App = %+v", a)
	}
	b, _ := os.ReadFile(filepath.Join(e.s.Dir, "adguardhome", "compose.yaml"))
	for _, want := range []string{"18443:8443/tcp", media + ":/media:ro", "GRUSS: hallo"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%q fehlt:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "ALT") {
		t.Errorf("Rest der alten Installation in compose.yaml:\n%s", b)
	}
	cfg, _ := e.s.Config(ctx, admin, "adguardhome")
	if len(cfg.ExtraPorts) != 1 || len(cfg.ExtraFolders) != 1 {
		t.Errorf("Config = %+v", cfg)
	}

	// Der Zusatz-Port ist danach belegt.
	in := ExtraInput{Ports: []ExtraPort{{Container: 80, Host: 18443}}}
	_, err = e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank", Settings: settingsFor["jellyfin"], Extra: &in})
	if status(err) != 409 {
		t.Errorf("Port belegt: %v", err)
	}
}

func TestSonarrContainerTargets(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	in := InstallInput{CatalogID: "sonarr", Pool: "tank"}
	for _, bad := range []map[string]string{
		{"folder_tv": "/downloads"}, {"folder_tv": "tv"}, {"folder_config": "/"},
		{"folder_config": "/proc/abc"}, {"folder_tv": "/dir/../media"}, {"folder_tv": "/abc:ro"},
		{"folder_other": "/new"}, {"folder_tv": "/$var"},
	} {
		in.Extra = &ExtraInput{Targets: bad}
		if _, err := e.s.Preflight(ctx, admin, in); status(err) != 400 {
			t.Errorf("Preflight %v: %v", bad, err)
		}
	}
	in.Extra = &ExtraInput{Targets: map[string]string{"folder_tv": "/series"}}
	e.mustDone(t)(e.s.Install(ctx, admin, in))
	check := func(tv, downloads string) {
		t.Helper()
		cfg, err := e.s.Config(ctx, admin, "sonarr")
		if err != nil {
			t.Fatal(err)
		}
		paths := map[string]string{}
		for _, v := range cfg.Settings {
			paths[v.Key] = v.Path
		}
		dir := filepath.Join(e.s.Dir, "sonarr")
		b, err := os.ReadFile(filepath.Join(dir, "compose.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]string{"tv": tv, "config": "/config", "downloads": downloads} {
			if paths[FolderKey(name)] != want || volumeTargets(b)[name] != want {
				t.Fatalf("%s: Formular %v, Compose %v", name, paths, volumeTargets(b))
			}
		}
		if composeProbe(t.TempDir()) == nil {
			if _, err := composeConfigAt(dir, "sonarr"); err != nil {
				t.Fatal(err)
			}
		}
	}
	check("/series", "/downloads")
	edit := func(extra *ExtraInput) (store.Job, error) {
		return e.s.EditSettings(ctx, admin, "sonarr", SettingsInput{Extra: extra})
	}
	e.mustDone(t)(edit(&ExtraInput{Targets: map[string]string{"folder_downloads": "/incoming"}}))
	e.mustDone(t)(edit(&ExtraInput{}))
	e.mustDone(t)(e.s.Action(ctx, admin, "sonarr", "update"))
	check("/series", "/incoming")
	before := e.snapshot("sonarr")
	for _, extra := range []*ExtraInput{
		{Targets: map[string]string{"folder_tv": "/incoming"}},
		{Folders: []ExtraFolder{{Folder: "/DATA/Media", Path: "/series"}}},
	} {
		if _, err := edit(extra); status(err) != 400 {
			t.Fatalf("Kollision: %v", err)
		}
	}
	if !reflect.DeepEqual(before, e.snapshot("sonarr")) {
		t.Fatal("Projekt bei ungültiger Eingabe verändert")
	}
	e.mustDone(t)(edit(&ExtraInput{Targets: map[string]string{"folder_tv": "/downloads", "folder_downloads": "/tv"}}))
	check("/downloads", "/tv")
	e.mustDone(t)(edit(&ExtraInput{Targets: map[string]string{"folder_tv": "/tv", "folder_downloads": "/downloads"}}))
	check("/tv", "/downloads")
	if ov, err := e.s.loadOverride("sonarr"); err != nil || len(ov.Targets) != 0 {
		t.Fatal("Standard muss dem Katalog folgen")
	}
}

func TestApplyContainerTargets(t *testing.T) {
	compose := []byte(`services:
  helper:
    volumes:
      - ${ORAOS_VOL_MEDIA}:/other:ro
      - type: bind
        source: ${ORAOS_VOL_DB}
        target: /db
        read_only: true
  app:
    volumes:
      - ${ORAOS_VOL_MEDIA}:/media:ro
      - /fixed
`)
	ov := &override{Targets: map[string]string{"folder_media": "/files", "folder_db": "/database"}}
	out, err := applyOverride(compose, ov, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"${ORAOS_VOL_MEDIA}:/other:ro", "${ORAOS_VOL_MEDIA}:/files:ro", "target: /database", "read_only: true"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("%s fehlt: %s", want, out)
		}
	}
	ov.Targets["folder_media"] = "/fixed"
	if _, err := applyOverride(compose, ov, nil); err == nil {
		t.Fatal("Kollision mit festem Mount")
	}
}

func TestCatalogContainerTargets(t *testing.T) {
	for _, m := range testCatalog(t).Apps() {
		ov := &override{Targets: map[string]string{}}
		for _, v := range m.Volumes {
			if !v.Certificate {
				ov.Targets[FolderKey(v.Name)] = "/changed/" + v.Name
			}
		}
		if len(ov.Targets) == 0 {
			continue
		}
		got, err := applyOverride(m.Compose, ov, nil)
		if err != nil {
			t.Errorf("%s: %v", m.ID, err)
			continue
		}
		paths := volumeTargets(got)
		for _, v := range m.Volumes {
			if !v.Certificate && paths[v.Name] != ov.Targets[FolderKey(v.Name)] {
				t.Errorf("%s: %s hat Ziel %q", m.ID, v.Name, paths[v.Name])
			}
		}
	}
}
