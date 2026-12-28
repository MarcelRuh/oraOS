package apps

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/store"
	"oraos/internal/sysexec"
)

// newMoveEnv: Nextcloud mit etwas Inhalt auf der Systemplatte.
func newMoveEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.s.SystemDir = filepath.Join(e.tmp, "system", "AppData")
	e.mustDone(t)(e.s.Install(t.Context(), admin, InstallInput{
		CatalogID: "nextcloud", Pool: SystemDisk, Settings: settingsFor["nextcloud"]}))
	// Der Einhängepunkt des neuen Datasets: Den legt sonst ZFS an.
	if err := os.MkdirAll(filepath.Join(e.tmp, "host", "mnt", "tank", "appdata", "nextcloud"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := e.appData(t, SystemDisk, "nextcloud")
	for rel, body := range map[string]string{"html/index.php": "<?php", "html/data/anna/brief.txt": "Hallo"} {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("index.php", filepath.Join(dir, "html", "start")); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) stored(t *testing.T, id string) store.App {
	t.Helper()
	app, err := e.st.AppByID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func (e *env) project(t *testing.T, id string) string {
	t.Helper()
	var all strings.Builder
	for _, n := range []string{"compose.yaml", ".env"} {
		raw, err := os.ReadFile(filepath.Join(e.s.Dir, id, n))
		if err != nil {
			t.Fatal(err)
		}
		all.Write(raw)
	}
	return all.String()
}

// checkPlace: Eintrag, Dateien und Daten der App liegen im Speicherbereich
// pool, und vom Umzug ist nichts übrig.
func (e *env) checkPlace(t *testing.T, id, pool, state string) {
	t.Helper()
	app := e.stored(t, id)
	if app.Pool != pool || app.Dataset != movedApp(store.App{ID: id}, pool).Dataset || app.State != state {
		t.Errorf("App = %s/%q, %s (%s)", app.Pool, app.Dataset, app.State, app.Message)
	}
	dir := e.appData(t, pool, id)
	other := "tank"
	if pool == other {
		other = SystemDisk
	}
	files := e.project(t, id)
	if !strings.Contains(files, dir) {
		t.Errorf("Dateien nennen %s nicht:\n%s", dir, files)
	}
	if other == SystemDisk && strings.Contains(files, e.appData(t, other, id)) {
		t.Errorf("Dateien nennen noch den alten Ort:\n%s", files)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "html", "data", "anna", "brief.txt")); err != nil || string(b) != "Hallo" {
		t.Errorf("Daten: %q %v", b, err)
	}
	if to, err := os.Readlink(filepath.Join(dir, "html", "start")); err != nil || to != "index.php" {
		t.Errorf("Link: %q %v", to, err)
	}
	for _, n := range []string{moveMarker, filepath.Base(e.s.recoveryFile(id))} {
		if _, err := os.Lstat(filepath.Join(e.s.Dir, id, n)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s ist noch da: %v", n, err)
		}
	}
}

func TestMoveApp(t *testing.T) {
	e := newMoveEnv(t)
	ctx := t.Context()
	old := e.appData(t, SystemDisk, "nextcloud")
	before := e.stored(t, "nextcloud")

	plan, err := e.s.MoveTargets(ctx, admin, "nextcloud")
	if err != nil || plan.Pool != SystemDisk || plan.Blocked != "" || len(plan.Targets) != 1 || plan.DataBytes == nil {
		t.Fatalf("Ziele = %+v %v", plan, err)
	}
	if got := plan.Targets[0]; got.Pool != "tank" || got.Problem != "" || got.FreeBytes == nil {
		t.Fatalf("Ziel = %+v", got)
	}

	job := e.finish(t)(e.s.MoveApp(ctx, admin, "nextcloud", "tank"))
	e.checkPlace(t, "nextcloud", "tank", StateRunning)
	if !strings.Contains(string(job.Result), `"oldPath":"/DATA/AppData/nextcloud"`) {
		t.Errorf("Ergebnis = %s", job.Result)
	}
	if got := e.stored(t, "nextcloud"); !maps.Equal(got.Settings, before.Settings) || !maps.Equal(got.Ports, before.Ports) {
		t.Errorf("Einstellungen geändert: %+v", got.Settings)
	}
	fi, err := os.Stat(filepath.Join(e.appData(t, "tank", "nextcloud"), "html", "index.php"))
	if err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("Rechte = %v %v", fi, err)
	}
	// Die alten Daten bleiben liegen – und verhindern den Rückweg, bis jemand
	// sie bewusst löscht.
	if _, err := os.Stat(filepath.Join(old, "html", "index.php")); err != nil {
		t.Errorf("alte Daten fehlen: %v", err)
	}
	if _, err := e.s.MoveApp(ctx, admin, "nextcloud", SystemDisk); !errors.Is(err, errMoveOccupied) {
		t.Errorf("Rückweg über alte Daten: %v", err)
	}
	if plan, _ := e.s.MoveTargets(ctx, admin, "nextcloud"); len(plan.Targets) != 1 || plan.Targets[0].Problem != "occupied" {
		t.Errorf("Ziele = %+v", plan)
	}
	if err := os.RemoveAll(old); err != nil {
		t.Fatal(err)
	}
	e.mustDone(t)(e.s.Action(ctx, admin, "nextcloud", "stop"))
	e.mustDone(t)(e.s.MoveApp(ctx, admin, "nextcloud", SystemDisk))
	e.checkPlace(t, "nextcloud", SystemDisk, StateStopped)
}

func TestMoveAppRefused(t *testing.T) {
	e := newMoveEnv(t)
	ctx := t.Context()
	for _, c := range []struct {
		name, id, pool string
		status         int
	}{
		{"gleicher Ort", "nextcloud", SystemDisk, 400},
		{"unbekannter Pool", "nextcloud", "weg", 404},
		{"unbekannte App", "gibtsnicht", "tank", 404},
	} {
		if _, err := e.s.MoveApp(ctx, admin, c.id, c.pool); err == nil || status(err) != c.status && status(err) != 400 {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if _, err := e.s.MoveApp(ctx, user, "nextcloud", "tank"); status(err) != 403 {
		t.Errorf("Benutzer darf verschieben: %v", err)
	}
	if _, err := e.s.MoveTargets(ctx, user, "nextcloud"); status(err) != 403 {
		t.Errorf("Benutzer sieht Ziele: %v", err)
	}

	// Ein selbst gewählter Ordner im App-Ordner ginge verloren.
	app := e.stored(t, "nextcloud")
	app.Settings[FolderKey("html")] = "/DATA/AppData/nextcloud/eigenes"
	if err := e.st.UpdateAppSettings(ctx, app.ID, app.Ports, app.Settings); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.MoveApp(ctx, admin, "nextcloud", "tank"); status(err) != 409 {
		t.Errorf("eigener Ordner: %v", err)
	}
	if plan, err := e.s.MoveTargets(ctx, admin, "nextcloud"); err != nil || plan.Blocked != "own_folder" {
		t.Errorf("Ziele = %+v %v", plan, err)
	}
	// Der Standardordner zieht mit, nur die Einstellung entfällt.
	app.Settings[FolderKey("html")] = DefaultFolder("nextcloud", "html")
	if err := e.st.UpdateAppSettings(ctx, app.ID, app.Ports, app.Settings); err != nil {
		t.Fatal(err)
	}
	e.mustDone(t)(e.s.MoveApp(ctx, admin, "nextcloud", "tank"))
	e.checkPlace(t, "nextcloud", "tank", StateRunning)
	if v, ok := e.stored(t, "nextcloud").Settings[FolderKey("html")]; ok {
		t.Errorf("Einstellung zeigt noch auf %q", v)
	}
}

// upOnce lässt nur den ersten Start scheitern.
type upOnce struct {
	sysexec.Runner
	failed bool
}

func (r *upOnce) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if args := c.Args(); !r.failed && c.Program() == sysexec.Docker && len(args) > 7 && args[7] == "up" {
		r.failed = true
		return sysexec.Result{ExitCode: 1}, &sysexec.ExitError{Cmd: "docker", Code: 1, Stderr: "simulated failure"}
	}
	return r.Runner.Run(ctx, c)
}

func (e *env) checkNoCopy(t *testing.T) {
	t.Helper()
	if empty, err := emptyDir(e.appData(t, "tank", "nextcloud")); err != nil || !empty {
		t.Errorf("halbe Kopie liegt noch da: %v", err)
	}
}

func TestMoveAppFailure(t *testing.T) {
	t.Run("Anhalten", func(t *testing.T) {
		e := newMoveEnv(t)
		e.run.set("down", true)
		if job := e.finish(t)(e.s.MoveApp(t.Context(), admin, "nextcloud", "tank")); job.State != store.JobFailed {
			t.Errorf("Auftrag = %+v", job)
		}
		e.checkPlace(t, "nextcloud", SystemDisk, StateRunning)
		e.checkNoCopy(t)
	})
	t.Run("Starten", func(t *testing.T) {
		e := newMoveEnv(t)
		e.s.Run = &upOnce{Runner: e.run}
		if job := e.finish(t)(e.s.MoveApp(t.Context(), admin, "nextcloud", "tank")); job.State != store.JobFailed {
			t.Errorf("Auftrag = %+v", job)
		}
		e.checkPlace(t, "nextcloud", SystemDisk, StateRunning)
		e.checkNoCopy(t)
		// Danach klappt es ohne Handarbeit.
		e.mustDone(t)(e.s.MoveApp(t.Context(), admin, "nextcloud", "tank"))
		e.checkPlace(t, "nextcloud", "tank", StateRunning)
	})
}

func TestMoveRecover(t *testing.T) {
	for _, phase := range []string{moveCopy, moveStart} {
		t.Run(phase, func(t *testing.T) {
			e := newMoveEnv(t)
			ctx := t.Context()
			app := e.stored(t, "nextcloud")
			target := movedApp(app, "tank")
			src := e.appData(t, SystemDisk, app.ID)
			dst, err := e.s.dataDir(ctx, admin, target)
			if err != nil {
				t.Fatal(err)
			}
			// Absturz mitten im Umzug: kopiert, Dateien und Eintrag umgestellt.
			if err := copyTree(ctx, src, dst, func(uint64) {}); err != nil {
				t.Fatal(err)
			}
			m := moveMark{Phase: phase, Owned: true, State: StateRunning,
				From: moveSpot{SystemDisk, "", src}, To: moveSpot{"tank", target.Dataset, dst}}
			if err := errors.Join(e.s.writeMove(app.ID, m), e.s.moveProject(ctx, app.ID, src, dst),
				e.s.setLocation(ctx, app.ID, m.To, nil, false), e.st.SetAppState(ctx, app.ID, StateUpdating, "")); err != nil {
				t.Fatal(err)
			}
			if err := e.s.acquireChange(ctx, app, "update"); status(err) != 409 {
				t.Errorf("Änderung trotz offenem Umzug: %v", err)
			}
			e.s.Recover(ctx)
			e.s.wg.Wait()
			if phase == moveCopy {
				e.checkPlace(t, app.ID, SystemDisk, StateRunning)
				e.checkNoCopy(t)
			} else {
				e.checkPlace(t, app.ID, "tank", StateRunning)
			}
		})
	}
}

// Was der Umzug nicht selbst geschrieben hat, löscht er nicht.
func TestMoveClearCopyKeepsForeign(t *testing.T) {
	e := newMoveEnv(t)
	ctx := t.Context()
	target := movedApp(store.App{ID: "nextcloud"}, "tank")
	dst, err := e.s.dataDir(ctx, admin, target)
	if err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dst, "wichtig")
	if err := os.WriteFile(keep, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	from := moveSpot{SystemDisk, "", e.appData(t, SystemDisk, "nextcloud")}
	to := moveSpot{"tank", target.Dataset, dst}
	_ = e.s.clearCopy(ctx, "nextcloud", moveMark{From: from, To: to})
	to.Dir = filepath.Join(e.tmp, "anders")
	if err := e.s.clearCopy(ctx, "nextcloud", moveMark{Owned: true, From: from, To: to}); err == nil {
		t.Error("anderer Ordner geleert")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("fremde Daten gelöscht")
	}
}

func TestMovePaths(t *testing.T) {
	const from, to = "/DATA/AppData/db", "/mnt/tank/appdata/db"
	for in, want := range map[string]string{
		"A=/DATA/AppData/db\n":                   "A=/mnt/tank/appdata/db\n",
		"A='/DATA/AppData/db/data'":              "A='/mnt/tank/appdata/db/data'",
		"  source: \"/DATA/AppData/db/x\"\n":     "  source: \"/mnt/tank/appdata/db/x\"\n",
		"A=/DATA/AppData/db2/x\n":                "A=/DATA/AppData/db2/x\n",
		"A=/DATA/AppData/db-alt\n":               "A=/DATA/AppData/db-alt\n",
		"A=/mnt/DATA/AppData/db\n":               "A=/mnt/DATA/AppData/db\n",
		"  target: /DATA/AppData/db\n":           "  target: /DATA/AppData/db\n",
		"- /DATA/AppData/db:/DATA/AppData/db\n":  "- /mnt/tank/appdata/db:/DATA/AppData/db\n",
		"x\nA=/DATA/AppData/db,/DATA/AppData/db": "x\nA=/mnt/tank/appdata/db,/mnt/tank/appdata/db",
	} {
		if got := string(movePaths([]byte(in), from, to)); got != want {
			t.Errorf("%q → %q, erwartet %q", in, got, want)
		}
	}
}
