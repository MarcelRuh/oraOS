package apps

// Gemeinsame Ordner (shared: true) bei der Installation: Ohne weitere Angaben
// muss oraOS genau diese Ordner anlegen und für die Freigabe einrichten. Die
// echten Rechte (shares.PrepareDir) brauchen root und werden dort geprüft.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// prepareLog ersetzt shares.PrepareDir und merkt sich die Ordner.
type prepareLog struct {
	dirs []string
	err  error
}

func (p *prepareLog) prepare(dir string) error {
	p.dirs = append(p.dirs, dir)
	if p.err != nil {
		return p.err
	}
	// Wie das Original: Der Ordner muss schon da sein.
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return f.Chmod(0o770)
}

// sharedTargets führt fn für beide Architekturen auf Systemplatte und Pool aus.
func sharedTargets(t *testing.T, fn func(t *testing.T, e *env, p *prepareLog, pool string)) {
	for _, arch := range []string{"amd64", "arm64"} {
		for name, pool := range map[string]string{"Systemplatte": SystemDisk, "Pool": "tank"} {
			t.Run(arch+"/"+name, func(t *testing.T) {
				t.Parallel() // eigene Umgebung je Ziel
				e, p := newEnv(t), &prepareLog{}
				host := filepath.Join(e.tmp, "host")
				e.s.Registry = offlineRegistry(arch)
				e.s.SystemDir = filepath.Join(host, AppDataDir)
				e.s.ShareIDs = func() (string, string) { return "987", "986" }
				e.s.EnsureFolder = func(_ context.Context, dir string, create bool) (string, error) {
					dir = filepath.Join(host, dir)
					if create {
						return dir, os.MkdirAll(dir, 0o755)
					}
					return dir, nil
				}
				e.s.Prepare = p.prepare
				fn(t, e, p, pool)
			})
		}
	}
}

// appData ist der Datenordner der App auf dem Rechner.
func (e *env) appData(t *testing.T, pool, id string) string {
	t.Helper()
	if pool == SystemDisk {
		return filepath.Join(e.s.SystemDir, id)
	}
	ds, err := e.stor.Dataset(t.Context(), appDataset(pool, id))
	if err != nil {
		t.Fatal(err)
	}
	return e.s.hostPath(ds.Mountpoint)
}

func checkMode(t *testing.T, dir string, want os.FileMode) {
	t.Helper()
	if fi, err := os.Lstat(dir); err != nil || fi.Mode() != os.ModeDir|want {
		t.Errorf("%s: erwartet Ordner %04o, ist %v (%v)", dir, want, fi, err)
	}
}

func checkEnv(t *testing.T, e *env, id string, lines ...string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.s.Dir, id, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		if !slices.Contains(strings.Split(string(b), "\n"), l) {
			t.Errorf("%s: %s fehlt in .env:\n%s", id, l, b)
		}
	}
}

func putFile(t *testing.T, file string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(file), 0o640); err != nil {
		t.Fatal(err)
	}
}

func checkFile(t *testing.T, file string) {
	t.Helper()
	if b, err := os.ReadFile(file); err != nil || string(b) != file {
		t.Errorf("vorhandene Datei verändert: %q (%v)", b, err)
	}
}

// Jede Katalog-App mit gemeinsamen Ordnern, neu und über vorhandenen Daten.
func TestSharedFoldersDefaults(t *testing.T) {
	sharedTargets(t, func(t *testing.T, e *env, p *prepareLog, pool string) {
		cat, err := e.s.catalog()
		if err != nil {
			t.Fatal(err)
		}
		tested := false
		for _, m := range cat.Apps() {
			if !m.supports(e.s.arch()) || !slices.ContainsFunc(m.Volumes, func(v VolumeSpec) bool { return v.Shared }) {
				continue
			}
			tested = true
			for _, again := range []bool{false, true} {
				p.dirs = nil
				e.mustDone(t)(e.s.Install(t.Context(), admin, InstallInput{CatalogID: m.ID, Pool: pool, Settings: settingsFor[m.ID]}))
				base := e.appData(t, pool, m.ID)
				var want []string
				for _, v := range m.Volumes {
					dir, file := filepath.Join(base, v.Name), filepath.Join(base, v.Name, "bestand")
					mode := os.FileMode(0o755)
					if v.Shared {
						want = append(want, dir)
						mode = 0o770
					}
					checkMode(t, dir, mode)
					checkEnv(t, e, m.ID, "ORAOS_VOL_"+strings.ToUpper(v.Name)+"='"+dir+"'")
					if again {
						checkFile(t, file)
					} else {
						putFile(t, file)
					}
				}
				if !slices.Equal(p.dirs, want) {
					t.Errorf("%s (erneut: %v): eingerichtet %v, erwartet %v", m.ID, again, p.dirs, want)
				}
				// Entfernen lässt die Daten liegen und gibt die Ports frei.
				e.mustDone(t)(e.s.Remove(t.Context(), admin, m.ID))
			}
		}
		if !tested {
			t.Fatal("keine App mit gemeinsamen Ordnern im Katalog")
		}
	})
}

// Scheitern die Rechte, darf nichts hängen bleiben: Die nächste Installation
// klappt ohne Nacharbeit und lässt vorhandene Daten in Ruhe.
func TestSharedFoldersRadarrRetry(t *testing.T) {
	sharedTargets(t, func(t *testing.T, e *env, p *prepareLog, pool string) {
		in := InstallInput{CatalogID: "radarr", Pool: pool}
		fail := func() {
			t.Helper()
			p.err = &os.PathError{Op: "chmod", Path: "private-value", Err: syscall.EPERM}
			d := checkJobIssue(t, e.finish(t)(e.s.Install(t.Context(), admin, in)), "radarr", "permission")
			if !strings.Contains(d.Detail, "movies") {
				t.Errorf("Ordner fehlt in der Meldung: %s", d.Detail)
			}
			if _, err := e.s.Get(t.Context(), "radarr", ""); status(err) != 404 {
				t.Errorf("App nach Fehlversuch noch eingetragen: %v", err)
			}
		}
		fail()
		base := e.appData(t, pool, "radarr")
		config, movies := filepath.Join(base, "config"), filepath.Join(base, "movies")
		files := []string{filepath.Join(config, "config.xml"), filepath.Join(movies, "film.mkv")}
		for _, f := range files {
			putFile(t, f)
		}
		chmod(t, config, 0o700)
		fail()

		p.dirs, p.err = nil, nil
		e.mustDone(t)(e.s.Install(t.Context(), admin, in))
		downloads := filepath.Join(base, "downloads")
		if want := []string{movies, downloads}; !slices.Equal(p.dirs, want) {
			t.Errorf("eingerichtet %v, erwartet %v", p.dirs, want)
		}
		checkMode(t, movies, 0o770)
		checkMode(t, downloads, 0o770)
		checkMode(t, config, 0o700)
		for _, f := range files {
			checkFile(t, f)
		}
		checkEnv(t, e, "radarr", "PUID='987'", "PGID='986'")
	})
}

// Selbst gewählte Ordner aus „Dateien“ behalten ihre Rechte. Eingerichtet
// werden nur Ordner im eigenen App-Ordner.
func TestSharedFoldersChosen(t *testing.T) {
	sharedTargets(t, func(t *testing.T, e *env, p *prepareLog, pool string) {
		films := filepath.Join(e.tmp, "host", "DATA", "Filme")
		if err := os.MkdirAll(films, 0o755); err != nil {
			t.Fatal(err)
		}
		film := filepath.Join(films, "film.mkv")
		putFile(t, film)
		chmod(t, films, 0o750)

		settings, own := map[string]string{FolderKey("movies"): "/DATA/Filme"}, "downloads"
		if pool == SystemDisk {
			own = "media"
			settings[FolderKey("downloads")] = DefaultFolder("radarr", own)
		}
		e.mustDone(t)(e.s.Install(t.Context(), admin, InstallInput{CatalogID: "radarr", Pool: pool, Settings: settings}))
		dir := filepath.Join(e.appData(t, pool, "radarr"), own)
		if !slices.Equal(p.dirs, []string{dir}) {
			t.Errorf("eingerichtet %v, erwartet nur %s", p.dirs, dir)
		}
		checkMode(t, dir, 0o770)
		checkMode(t, films, 0o750)
		checkFile(t, film)
		checkEnv(t, e, "radarr", "ORAOS_VOL_MOVIES='"+films+"'", "ORAOS_VOL_DOWNLOADS='"+dir+"'")
	})
}

func TestSonarrSelectedSharedFolders(t *testing.T) {
	sharedTargets(t, func(t *testing.T, e *env, p *prepareLog, pool string) {
		var selected []string
		e.s.EnsureAppFolder = func(ctx context.Context, path string, uid, gid int) (string, error) {
			if uid != 987 || gid != 986 {
				t.Fatalf("Freigabe-IDs: %d:%d", uid, gid)
			}
			selected = append(selected, path)
			return e.s.EnsureFolder(ctx, path, true)
		}
		in := InstallInput{CatalogID: "sonarr", Pool: pool, Settings: map[string]string{
			FolderKey("tv"): "/tank/series", FolderKey("config"): "/tank/config",
		}}
		e.mustDone(t)(e.s.Install(t.Context(), admin, in))
		if !slices.Equal(selected, []string{"/tank/series"}) {
			t.Fatalf("Ordner für den Freigabe-Benutzer: %v", selected)
		}
	})
}
