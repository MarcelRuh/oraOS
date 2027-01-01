package apps

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"oraos/internal/store"
)

func TestSABnzbdRemoveOnInstall(t *testing.T) {
	sharedTargets(t, func(t *testing.T, e *env, p *prepareLog, pool string) {
		ctx := t.Context()
		in := InstallInput{CatalogID: "sabnzbd", Pool: pool}
		if err := json.Unmarshal([]byte(`{"extra":{"disabledFolders":{"folder_downloads":true}}}`), &in); err != nil {
			t.Fatal(err)
		}
		if _, err := e.s.Preflight(ctx, admin, in); err != nil {
			t.Fatal(err)
		}
		e.mustDone(t)(e.s.Install(ctx, admin, in))
		base := e.appData(t, pool, "sabnzbd")
		if _, err := os.Stat(filepath.Join(base, "downloads")); !errors.Is(err, os.ErrNotExist) || len(p.dirs) != 0 {
			t.Fatalf("Entfernten Ordner angelegt oder vorbereitet: %v, %v", err, p.dirs)
		}
		checkEnv(t, e, "sabnzbd", "ORAOS_VOL_CONFIG='"+filepath.Join(base, "config")+"'",
			"ORAOS_VOL_INCOMPLETE='"+filepath.Join(base, "incomplete")+"'")
		for _, name := range []string{"compose.yaml", ".env"} {
			raw, err := os.ReadFile(filepath.Join(e.s.Dir, "sabnzbd", name))
			if err != nil || strings.Contains(string(raw), "ORAOS_VOL_DOWNLOADS") {
				t.Fatalf("Entfernte Einbindung in %s oder Lesefehler: %v", name, err)
			}
		}
	})
}

func TestSABnzbdRemoveOnEdit(t *testing.T) {
	e, root := permissionEnv(t)
	ctx := t.Context()
	const id = "sabnzbd"
	in := InstallInput{CatalogID: id, Pool: "tank", Settings: map[string]string{"folder_downloads": root + "/a"},
		Extra: &ExtraInput{Targets: map[string]string{"folder_downloads": "/finished"}}}
	e.mustDone(t)(e.s.Install(ctx, admin, in))
	marker := root + "/a/file"
	putFile(t, marker)
	edit := func(raw string) (store.Job, error) {
		var input SettingsInput
		if err := json.Unmarshal([]byte(raw), &input); err != nil {
			t.Fatal(err)
		}
		return e.s.EditSettings(ctx, admin, id, input)
	}
	haveCompose := composeProbe(t.TempDir()) == nil
	check := func(disabled bool) {
		t.Helper()
		cfg, err := e.s.Config(ctx, admin, id)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(e.s.Dir, id)
		raw, err := os.ReadFile(filepath.Join(dir, "compose.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		want := "/finished"
		if disabled {
			want = ""
		}
		if got := volumeTargets(raw)["downloads"]; got != want {
			t.Fatalf("Compose: Ziel %q, erwartet %q", got, want)
		}
		if haveCompose {
			resolved, err := composeConfigAt(dir, id)
			if err != nil || strings.Contains(string(resolved), "/finished") == disabled {
				t.Fatalf("Docker Compose: /finished nicht wie erwartet (entfernt=%v, Fehler=%v)", disabled, err)
			}
		}
		checkFile(t, marker)
		for _, st := range cfg.Settings {
			if st.Key == "folder_downloads" {
				if st.Disabled != disabled || st.Path != "/finished" || disabled && st.Value != "" {
					t.Fatalf("Unerwartete Einstellung: %+v", st)
				}
				return
			}
		}
		t.Fatal("Eintrag zum Wiederherstellen fehlt")
	}
	const remove = `{"extra":{"disabledFolders":{"folder_downloads":true}}}`
	before := e.snapshot(id)
	e.run.set("pull", true)
	if j := e.finish(t)(edit(remove)); j.State != store.JobFailed || !reflect.DeepEqual(before, e.snapshot(id)) {
		t.Fatal("Einbindung nach fehlgeschlagenem Speichern geändert")
	}
	e.run.set("pull", false)
	check(false)
	e.mustDone(t)(edit(remove))
	check(true)
	e.mustDone(t)(edit(`{"settings":{"folder_downloads":"/nicht-erreichbar"}}`))
	e.mustDone(t)(edit(`{"extra":{}}`))
	e.mustDone(t)(e.s.Action(ctx, admin, id, "update"))
	check(true)
	e.mustDone(t)(edit(`{"extra":{"disabledFolders":{"folder_downloads":false}}}`))
	check(false)
}

func TestCatalogFolderRemovalValidation(t *testing.T) {
	e, root := permissionEnv(t)
	ctx := t.Context()
	for _, tc := range []struct{ id, key string }{
		{"sabnzbd", "folder_unknown"}, {"vaultwarden", "folder_ssl"},
	} {
		for _, remove := range []bool{false, true} {
			in := InstallInput{CatalogID: tc.id, Pool: "tank", Extra: &ExtraInput{DisabledFolders: map[string]bool{tc.key: remove}}}
			if _, err := e.s.Preflight(ctx, admin, in); status(err) != 400 {
				t.Errorf("Unzulässiger Ordner %s (%v): %v", tc.key, remove, err)
			}
		}
	}
	in := InstallInput{CatalogID: "sabnzbd", Pool: "tank", Settings: map[string]string{"folder_downloads": root + "/a"},
		Extra: &ExtraInput{DisabledFolders: map[string]bool{"folder_downloads": true},
			Folders: []ExtraFolder{{Folder: root + "/b", Path: "/downloads"}}}}
	pre, err := e.s.Preflight(ctx, admin, in)
	if err != nil || len(pre.PermissionFolders) != 1 || pre.PermissionFolders[0].Path != root+"/b" {
		t.Fatal("Freier Pfad oder Berechtigungsvorschau", pre, err)
	}
	in.AutoPermissions = true
	in.SetPermissions = []string{pre.PermissionFolders[0].ID}
	e.mustDone(t)(e.s.Install(ctx, admin, in))
	checkGrant(t, root+"/a", false)
	checkGrant(t, root+"/b", true)
	in.Extra.DisabledFolders["folder_downloads"] = false
	if _, err := e.s.EditSettings(ctx, admin, "sabnzbd", SettingsInput{Extra: in.Extra}); status(err) != 400 {
		t.Fatal("Doppelbelegung beim Wiederherstellen zugelassen", err)
	}
}

func TestCatalogFolderRemovalMultipleServices(t *testing.T) {
	compose := []byte(`services:
  app:
    volumes:
      - ${ORAOS_VOL_DATA}:/data
      - /fixed
  helper:
    volumes:
      - type: bind
        source: ${ORAOS_VOL_DATA}
        target: /input
        read_only: true
      - ${ORAOS_VOL_DB}:/db
`)
	got, err := applyOverride(compose, &override{DisabledFolders: map[string]bool{"folder_data": true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "ORAOS_VOL_DATA") || !strings.Contains(string(got), "/fixed") || volumeTargets(got)["db"] != "/db" {
		t.Fatalf("Falsche Einbindungen: %s", got)
	}
}

func TestCatalogFolderRemovalAllApps(t *testing.T) {
	for _, m := range testCatalog(t).Apps() {
		ov := &override{DisabledFolders: map[string]bool{}}
		for _, v := range m.Volumes {
			if !v.Certificate {
				ov.DisabledFolders[FolderKey(v.Name)] = true
			}
		}
		got, err := applyOverride(m.Compose, ov, nil)
		if err != nil {
			t.Errorf("%s: %v", m.ID, err)
			continue
		}
		for _, v := range m.Volumes {
			if strings.Contains(string(got), "${ORAOS_VOL_"+strings.ToUpper(v.Name)+"}") != v.Certificate {
				t.Errorf("%s: falsche Einbindung für %s", m.ID, v.Name)
			}
		}
	}
}
