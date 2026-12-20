package apps

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"oraos/internal/store"
)

func TestJSONToYAML(t *testing.T) {
	raw := []byte(`{"name":"oraos-x","services":{"web":{"image":"nginx:1.27","environment":{"A":"true","B":"0123","C":"a: b","D":""},"ports":[{"target":80,"published":"8099","protocol":"tcp"}]}}}`)
	got, err := jsonToYAML(raw)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "{") || strings.Contains(got, "oraos-x") {
		t.Errorf("kein lesbares YAML oder name nicht entfernt:\n%s", got)
	}
	var a, b map[string]any
	if err := yaml.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	delete(a, "name")
	if err := yaml.Unmarshal([]byte(got), &b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Errorf("Inhalt verändert:\n%v\n%v\n%s", a, b, got)
	}
}

func TestFormatEnv(t *testing.T) {
	in := map[string]string{"A": "eins", "B": "mit leer", "C": `zi"tat\`, "D": "", "E": "x #y", "F": "a=b"}
	text := formatEnv(in)
	got, err := ParseEnv(text)
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	if !reflect.DeepEqual(got, in) {
		t.Errorf("%v\n%s", got, text)
	}
	if !strings.HasPrefix(text, "A=eins\n") {
		t.Errorf("nicht sortiert:\n%s", text)
	}
}

func TestPolicyShared(t *testing.T) {
	tmp := t.TempDir()
	data := filepath.Join(tmp, "DATA")
	appdata := filepath.Join(data, "AppData")
	media := filepath.Join(data, "Media")
	for _, d := range []string{appdata, media} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pol := Policy{Roots: []string{filepath.Join(appdata, "x")}, Shared: []string{data}, Deny: []string{appdata}}
	for p, want := range map[string]bool{
		filepath.Join(appdata, "x", "config"): true,  // eigener Datenordner
		media:                                 true,  // geteilter Ordner
		filepath.Join(media, "Filme"):         true,  // darunter
		data:                                  false, // enthält AppData
		appdata:                               false,
		filepath.Join(appdata, "y"):           false, // fremde App
		"/etc":                                false,
		tmp:                                   false,
	} {
		if got := pol.Allowed(p); got != want {
			t.Errorf("Allowed(%s) = %v", p, got)
		}
	}
	// Ein symbolischer Link in den Datenordner fremder Apps zählt nicht als geteilt.
	link := filepath.Join(media, "trick")
	if err := os.Symlink(filepath.Join(appdata, "y"), link); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(appdata, "y"), 0o755); err != nil {
		t.Fatal(err)
	}
	if pol.Allowed(link) {
		t.Error("Link in AppData erlaubt")
	}
}

func TestFolderPathFromFiles(t *testing.T) {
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
	if got, err := e.s.folderPath(ctx, "/DATA/Media", false); err != nil || got != media {
		t.Errorf("folderPath = %q, %v", got, err)
	}
	for _, bad := range []string{"/DATA/Fehlt", "/DATA/a:b", "/DATA/it's"} {
		if _, err := e.s.folderPath(ctx, bad, false); err == nil {
			t.Errorf("%s: kein Fehler", bad)
		}
	}
	// Ordner mit App-Daten sind tabu.
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "seite", Compose: customCompose, Pool: "tank"}))
	if _, err := e.s.folderPath(ctx, "/", false); err == nil {
		t.Error("/DATA enthält AppData, ist aber erlaubt")
	}

	// Jellyfin mit gewähltem Medienordner.
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank",
		Settings: map[string]string{FolderKey("media"): "/DATA/Media"}}))
	env, _ := os.ReadFile(filepath.Join(e.s.Dir, "jellyfin", ".env"))
	if !strings.Contains(string(env), "ORAOS_VOL_MEDIA='"+media+"'") {
		t.Errorf(".env ohne Medienordner:\n%s", env)
	}
	// Eine eigene App darf den geteilten Ordner einbinden.
	shared := "services:\n  web:\n    image: nginx:1.27\n    ports: [\"8111:80\"]\n    volumes: [\"" + media + ":/media:ro\"]\n"
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "galerie", Compose: shared, Pool: "tank"}))
	b, _ := os.ReadFile(filepath.Join(e.s.Dir, "galerie", "compose.yaml"))
	if !strings.Contains(string(b), `"source": "`+media+`"`) {
		t.Errorf("geteilter Ordner wurde umgebogen:\n%s", b)
	}
}

func TestEditCustomCompose(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "seite", Compose: customCompose, Env: "GRUSS=\"hallo welt\"\n", Pool: "tank"}))

	if _, err := e.s.Config(ctx, user, "seite"); status(err) != 403 {
		t.Errorf("Benutzer darf lesen: %v", err)
	}
	cfg, err := e.s.Config(ctx, admin, "seite")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Custom || cfg.Compose != customCompose || cfg.Env != "GRUSS=\"hallo welt\"\n" || len(cfg.Settings) != 0 {
		t.Fatalf("Config = %+v", cfg)
	}

	changed := strings.Replace(customCompose, "8099:80", "8100:80", 1)
	e.mustDone(t)(e.s.EditCompose(ctx, admin, "seite", ComposeInput{Compose: changed, Env: "GRUSS=neu\n"}))
	a := e.app(t, "seite")
	if a.State != StateRunning || a.Ports["p8100"] != 8100 || a.Ports["p8099"] != 0 || !a.Custom {
		t.Fatalf("App = %+v", a)
	}
	cfg, _ = e.s.Config(ctx, admin, "seite")
	if cfg.Compose != changed || cfg.Env != "GRUSS=neu\n" {
		t.Errorf("Config nach Änderung = %+v", cfg)
	}
	env, _ := os.ReadFile(filepath.Join(e.s.Dir, "seite", ".env"))
	if !strings.Contains(string(env), "GRUSS='neu'") {
		t.Errorf(".env = %s", env)
	}

	// Ungültige Eingaben werden sofort abgelehnt.
	for name, in := range map[string]ComposeInput{
		"yaml":  {Compose: "services: [", Env: ""},
		"leer":  {Compose: "services: {}\n"},
		"env":   {Compose: changed, Env: "kaputt"},
		"build": {Compose: "services:\n  a:\n    build: .\n    image: x:1\n"},
	} {
		if _, err := e.s.EditCompose(ctx, admin, "seite", in); status(err) != 400 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.s.EditCompose(ctx, user, "seite", ComposeInput{Compose: changed}); status(err) != 403 {
		t.Errorf("Benutzer darf ändern: %v", err)
	}
	if _, err := e.s.EditCompose(ctx, admin, "gibtsnicht", ComposeInput{Compose: changed}); status(err) != 404 {
		t.Errorf("unbekannte App: %v", err)
	}
	if _, err := e.s.EditSettings(ctx, admin, "seite", SettingsInput{}); status(err) != 400 {
		t.Errorf("Einstellungen einer eigenen App: %v", err)
	}

	// Eine abgelehnte Datei ändert nichts.
	before := e.snapshot("seite")
	j := e.finish(t)(e.s.EditCompose(ctx, admin, "seite", ComposeInput{Compose: "services:\n  a:\n    image: x:1\n    privileged: true\n"}))
	if j.State != store.JobFailed || j.Error == "" {
		t.Fatalf("Auftrag = %s %q", j.State, j.Error)
	}
	if a := e.app(t, "seite"); a.State != StateRunning || a.Ports["p8100"] != 8100 {
		t.Errorf("App nach Ablehnung = %+v", a)
	}
	if after := e.snapshot("seite"); !reflect.DeepEqual(before, after) {
		t.Error("Dateien nach Ablehnung verändert")
	}

	// Scheitert das Laden der Images, bleibt die laufende App, wie sie war.
	e.run.set("pull", true)
	j = e.finish(t)(e.s.EditCompose(ctx, admin, "seite", ComposeInput{Compose: customCompose}))
	e.run.set("pull", false)
	if j.State != store.JobFailed {
		t.Fatalf("Auftrag = %s", j.State)
	}
	if a := e.app(t, "seite"); a.State != StateRunning || a.Ports["p8100"] != 8100 {
		t.Errorf("App nach Pull-Fehler = %+v", a)
	}
	if after := e.snapshot("seite"); !reflect.DeepEqual(before, after) {
		t.Error("Dateien nach Pull-Fehler verändert")
	}

	// Scheitert der Start, bleibt die neue Datei zum Nachbessern.
	e.run.set("up", true)
	j = e.finish(t)(e.s.EditCompose(ctx, admin, "seite", ComposeInput{Compose: customCompose}))
	e.run.set("up", false)
	if j.State != store.JobFailed {
		t.Fatalf("Auftrag = %s", j.State)
	}
	if a, _ := e.st.AppByID(ctx, "seite"); a.State != StateError || a.Message == "" {
		t.Errorf("App nach Startfehler = %+v", a)
	}
	if cfg, _ := e.s.Config(ctx, admin, "seite"); cfg.Compose != customCompose {
		t.Errorf("Compose nach Startfehler = %q", cfg.Compose)
	}
	e.mustDone(t)(e.s.EditCompose(ctx, admin, "seite", ComposeInput{Compose: customCompose}))
	if a := e.app(t, "seite"); a.State != StateRunning {
		t.Errorf("App = %+v", a)
	}
}

// Ältere Installationen ohne gemerkte Eingabe zeigen die aufgelöste Datei.
func TestConfigLegacyCustom(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "seite", Compose: customCompose, Env: "GRUSS=hallo\nPUID=1234\n", Pool: "tank"}))
	dir := filepath.Join(e.s.Dir, "seite")
	_ = os.Remove(filepath.Join(dir, originalCompose))
	_ = os.Remove(filepath.Join(dir, originalEnv))
	cfg, err := e.s.Config(ctx, admin, "seite")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cfg.Compose, "nginx:1.27") || strings.Contains(cfg.Compose, "oraos-seite") || strings.HasPrefix(cfg.Compose, "{") {
		t.Errorf("Compose = %s", cfg.Compose)
	}
	if cfg.Env != "GRUSS=hallo\nPUID=1234\n" {
		t.Errorf("Env = %q", cfg.Env)
	}
	// Die angezeigte Fassung lässt sich so wieder speichern.
	e.mustDone(t)(e.s.EditCompose(ctx, admin, "seite", ComposeInput{Compose: cfg.Compose, Env: cfg.Env}))
	if a := e.app(t, "seite"); a.State != StateRunning || a.Ports["p8099"] != 8099 {
		t.Errorf("App = %+v", a)
	}
}

func TestEditCatalogSettings(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "nextcloud", Pool: "tank", Settings: settingsFor["nextcloud"]}))
	cfg, err := e.s.Config(ctx, admin, "nextcloud")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Custom || cfg.Compose == "" || !strings.Contains(cfg.Env, "ORAOS_SECRET_DB=") || len(cfg.Ports) == 0 {
		t.Fatalf("Config = %+v", cfg)
	}
	var web ConfigPort
	for _, p := range cfg.Ports {
		if p.Web {
			web = p
		}
	}
	if web.Name == "" || web.Value == 0 {
		t.Fatalf("Web-Port fehlt: %+v", cfg.Ports)
	}
	for _, st := range cfg.Settings {
		if st.Type == "password" && (st.Value != "" || !st.Set) {
			t.Errorf("Passwort %s = %+v", st.Key, st)
		}
	}
	oldEnv, _ := os.ReadFile(filepath.Join(e.s.Dir, "nextcloud", ".env"))

	// Nur den Port ändern – das Passwort bleibt.
	e.mustDone(t)(e.s.EditSettings(ctx, admin, "nextcloud", SettingsInput{Ports: map[string]int{web.Name: 18080}}))
	a := e.app(t, "nextcloud")
	if a.State != StateRunning || !strings.Contains(a.WebURL, ":18080") {
		t.Fatalf("App = %+v", a)
	}
	newEnv, _ := os.ReadFile(filepath.Join(e.s.Dir, "nextcloud", ".env"))
	if !strings.Contains(string(newEnv), "18080") || !strings.Contains(string(newEnv), "geheim12345") {
		t.Errorf(".env = %s", newEnv)
	}
	if strings.Count(string(oldEnv), "ORAOS_SECRET_DB='") != 1 || secretLine(oldEnv) != secretLine(newEnv) {
		t.Error("Geheimnis hat sich geändert")
	}

	for name, in := range map[string]SettingsInput{
		"unbekannt": {Settings: map[string]string{"gibtsnicht": "x"}},
		"port":      {Ports: map[string]int{web.Name: 70000}},
		"kurz":      {Settings: map[string]string{"admin_password": "kurz"}},
	} {
		if _, err := e.s.EditSettings(ctx, admin, "nextcloud", in); status(err) != 400 {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Belegter Port.
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "seite", Compose: customCompose, Pool: "tank"}))
	if _, err := e.s.EditSettings(ctx, admin, "nextcloud", SettingsInput{Ports: map[string]int{web.Name: 8099}}); status(err) != 409 {
		t.Errorf("belegter Port: %v", err)
	}

	// Pull-Fehler: alles zurück.
	before := e.snapshot("nextcloud")
	e.run.set("pull", true)
	j := e.finish(t)(e.s.EditSettings(ctx, admin, "nextcloud", SettingsInput{Ports: map[string]int{web.Name: 18081}}))
	e.run.set("pull", false)
	if j.State != store.JobFailed {
		t.Fatalf("Auftrag = %s", j.State)
	}
	if a := e.app(t, "nextcloud"); a.State != StateRunning || !strings.Contains(a.WebURL, ":18080") {
		t.Errorf("App nach Pull-Fehler = %+v", a)
	}
	if after := e.snapshot("nextcloud"); !reflect.DeepEqual(before, after) {
		t.Error("Dateien nach Pull-Fehler verändert")
	}
}

func secretLine(env []byte) string {
	for _, l := range strings.Split(string(env), "\n") {
		if strings.HasPrefix(l, "ORAOS_SECRET_DB=") {
			return l
		}
	}
	return ""
}

// Eine App aus dem Katalog wird über die Compose-Datei zur eigenen App.
func TestConvertCatalogApp(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "syncthing", Pool: "tank"}))
	before := e.app(t, "syncthing")
	cfg, err := e.s.Config(ctx, admin, "syncthing")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cfg.Env, "überschrieben") || !strings.Contains(cfg.Env, "ORAOS_PORT_") {
		t.Errorf(".env zum Bearbeiten:\n%s", cfg.Env)
	}
	e.mustDone(t)(e.s.EditCompose(ctx, admin, "syncthing", ComposeInput{Compose: cfg.Compose, Env: cfg.Env}))
	a := e.app(t, "syncthing")
	if !a.Custom || a.Version != "custom" || a.State != StateRunning || !a.HasIcon || a.WebURL == "" {
		t.Fatalf("App = %+v", a)
	}
	if len(a.Ports) != len(before.Ports) {
		t.Errorf("Ports vorher %v, nachher %v", before.Ports, a.Ports)
	}
	if _, _, err := e.s.AppIcon(ctx, "syncthing"); err != nil {
		t.Errorf("Bild: %v", err)
	}
	cfg2, _ := e.s.Config(ctx, admin, "syncthing")
	if !cfg2.Custom || cfg2.Compose != cfg.Compose || len(cfg2.Ports) != 0 {
		t.Errorf("Config = %+v", cfg2)
	}
	// Updates kommen jetzt nicht mehr aus dem Katalog.
	e.mustDone(t)(e.s.Action(ctx, admin, "syncthing", "update"))
	if a := e.app(t, "syncthing"); a.Version != "custom" || a.State != StateRunning {
		t.Errorf("App nach Update = %+v", a)
	}

	// Ein abgelehnter Umbau lässt die Katalog-App, wie sie ist.
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "vaultwarden", Pool: "tank"}))
	vw := e.app(t, "vaultwarden")
	j := e.finish(t)(e.s.EditCompose(ctx, admin, "vaultwarden", ComposeInput{Compose: "services:\n  a:\n    image: x:1\n    privileged: true\n"}))
	if j.State != store.JobFailed {
		t.Fatalf("Auftrag = %s", j.State)
	}
	if a := e.app(t, "vaultwarden"); a.Custom || a.Version != vw.Version || a.State != StateRunning || a.HasIcon {
		t.Errorf("App nach Ablehnung = %+v", a)
	}
}

func (e *env) snapshot(id string) fileSnap { return e.s.snapshot(id) }

// Ordner wie in „Dateien“: Standard im eigenen App-Ordner, frei wählbare
// Ordner werden angelegt, fremde App-Daten bleiben tabu.
func TestAppFolders(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	// Ohne Systemplatte landet die App im ersten Pool.
	e.mustDone(t)(e.s.InstallCustom(ctx, admin, CustomInput{Name: "seite", Compose: customCompose}))
	if a := e.app(t, "seite"); a.Pool != "tank" {
		t.Errorf("Pool ohne Auswahl = %q", a.Pool)
	}

	hostRoot := filepath.Join(e.tmp, "host")
	e.s.SystemDir = filepath.Join(hostRoot, "DATA", "AppData")
	e.s.EnsureFolder = func(_ context.Context, p string, create bool) (string, error) {
		h := filepath.Join(hostRoot, p)
		if create {
			return h, os.MkdirAll(h, 0o755)
		}
		return h, nil
	}
	cat, err := e.s.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range cat {
		if c.ID != "syncthing" {
			continue
		}
		found = true
		got := map[string]CatalogSetting{}
		for _, st := range c.Settings {
			got[st.Key] = st
		}
		if st := got[FolderKey("config")]; st.Path != "/var/syncthing" || st.Default != "/DATA/AppData/syncthing/config" {
			t.Errorf("config = %+v", st)
		}
		if st := got[FolderKey("sync")]; st.Path != "/var/syncthing/Sync" || st.Default != "/DATA/AppData/syncthing/sync" {
			t.Errorf("sync = %+v", st)
		}
	}

	if !found {
		t.Error("syncthing fehlt im Katalog")
	}

	for name, sel := range map[string]string{
		"verschachtelt": "/DATA/AppData/syncthing/a/b",
		"fremde App":    "/DATA/AppData/seite/x",
		"App-Ordner":    "/DATA/AppData/syncthing",
		"Zeichen":       "/DATA/AppData/syncthing/a:b",
	} {
		_, err := e.s.Install(ctx, admin, InstallInput{CatalogID: "syncthing", Settings: map[string]string{FolderKey("config"): sel}})
		if status(err) != 400 {
			t.Errorf("%s: %v", name, err)
		}
	}

	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "syncthing", Settings: map[string]string{
		FolderKey("config"): "/DATA/AppData/syncthing/config",
		FolderKey("sync"):   "/DATA/Neu/Sync/",
	}}))
	a, err := e.st.AppByID(ctx, "syncthing")
	if err != nil || a.Pool != SystemDisk {
		t.Fatalf("Pool = %q (%v)", a.Pool, err)
	}
	if _, ok := a.Settings[FolderKey("config")]; ok {
		t.Error("Standardordner gespeichert")
	}
	if a.Settings[FolderKey("sync")] != "/DATA/Neu/Sync" {
		t.Errorf("Settings = %v", a.Settings)
	}
	sync := filepath.Join(hostRoot, "DATA", "Neu", "Sync")
	if fi, err := os.Stat(sync); err != nil || !fi.IsDir() {
		t.Errorf("Ordner nicht angelegt: %v", err)
	}
	env, _ := os.ReadFile(filepath.Join(e.s.Dir, "syncthing", ".env"))
	cfg := filepath.Join(e.s.SystemDir, "syncthing", "config")
	if !strings.Contains(string(env), "ORAOS_VOL_SYNC='"+sync+"'") || !strings.Contains(string(env), "ORAOS_VOL_CONFIG='"+cfg+"'") {
		t.Errorf(".env:\n%s", env)
	}

	// Ordner im eigenen App-Ordner mit anderem Namen und zusätzlicher Ordner.
	ref, err := e.s.Config(ctx, admin, "syncthing")
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range ref.Settings {
		if st.Key == FolderKey("sync") && (st.Path != "/var/syncthing/Sync" || st.Default != "/DATA/AppData/syncthing/sync" || st.Value != "/DATA/Neu/Sync") {
			t.Errorf("Config sync = %+v", st)
		}
	}
	e.mustDone(t)(e.s.EditSettings(ctx, admin, "syncthing", SettingsInput{
		Settings: map[string]string{FolderKey("sync"): "/DATA/AppData/syncthing/daten"},
		Extra:    &ExtraInput{Folders: []ExtraFolder{{Folder: "/DATA/AppData/syncthing/extra", Path: "/extra"}}},
	}))
	for _, d := range []string{"daten", "extra"} {
		if fi, err := os.Stat(filepath.Join(e.s.SystemDir, "syncthing", d)); err != nil || !fi.IsDir() {
			t.Errorf("%s nicht angelegt: %v", d, err)
		}
	}
	if a, _ := e.st.AppByID(ctx, "syncthing"); a.Settings[FolderKey("sync")] != "/DATA/AppData/syncthing/daten" {
		got := a.Settings[FolderKey("sync")]
		t.Errorf("sync nach Änderung = %q", got)
	}
}
