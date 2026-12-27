package apps

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oraos/internal/backupcrypt"
	"oraos/internal/sysexec"
)

func TestRestoreSharedRootRollback(t *testing.T) {
	s := &Service{Dir: t.TempDir()}
	dir := t.TempDir()
	prev := previousProject{ID: "radarr", At: time.Now().UTC(), RootMode: os.ModeDir | os.ModeSetgid | 0o750, UID: os.Getuid(), GID: os.Getgid()}
	b, err := json.Marshal(prev)
	if err != nil {
		t.Fatal(err)
	}
	projectDir := filepath.Join(s.Dir, prev.ID)
	if err := os.Mkdir(projectDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, restoreProjectFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.rollbackProject(t.Context(), prev.ID, dir, prev.At); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil || fi.Mode().Perm() != 0o750 {
		t.Fatalf("Rechte nach Rollback: %v, %v", fi, err)
	}
}

func TestRestoreSharedDirectoryMode(t *testing.T) {
	dir := t.TempDir()
	if err := applyMeta(dir, &tar.Header{Typeflag: tar.TypeDir, Mode: 0o2770, ModTime: time.Now()}, false); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil || fi.Mode().Perm() != 0o770 {
		t.Fatalf("Wiederhergestellter App-Ordner: %v, %v", fi, err)
	}
}

// hookRunner ruft vor jedem docker-compose-Befehl hook auf; true lässt ihn
// scheitern.
type hookRunner struct {
	next interface {
		Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error)
	}
	hook func(sub string) bool
}

func (r *hookRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if args := c.Args(); c.Program() == sysexec.Docker && len(args) > 7 && r.hook(args[7]) {
		if err := sysexec.Authorize(ctx, c); err != nil {
			return sysexec.Result{}, err
		}
		return sysexec.Result{ExitCode: 1}, &sysexec.ExitError{Cmd: "docker", Code: 1, Stderr: "simulated failure"}
	}
	return r.next.Run(ctx, c)
}

// restoreEnv installiert Nextcloud mit den Dateien a.txt, b/b.txt und c.txt
// (Inhalt "sicherung"), sichert sie und setzt ihren Inhalt danach auf "live".
func restoreEnv(t *testing.T) (e *env, data, dest, file string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("braucht einen Nutzer ohne Root-Rechte")
	}
	e = newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "nextcloud", Pool: "tank", Settings: settingsFor["nextcloud"]}))
	ds, err := e.stor.Dataset(ctx, "tank/appdata/nextcloud")
	if err != nil {
		t.Fatal(err)
	}
	data = e.s.hostPath(ds.Mountpoint)
	dest = filepath.Join(e.tmp, "sicherungen")
	_ = os.MkdirAll(dest, 0o755)
	putLive(t, data, "sicherung")
	res, err := e.s.BackupApp(ctx, admin, "nextcloud", dest, true)
	if err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	putLive(t, data, "live")
	return e, data, dest, res.File
}

var liveFiles = []string{"a.txt", "b/b.txt", "c.txt"}

func putLive(t *testing.T, dir, content string) {
	t.Helper()
	for _, f := range liveFiles {
		p := filepath.Join(dir, f)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func wantFiles(t *testing.T, dir, content string, files ...string) {
	t.Helper()
	for _, f := range files {
		if got, err := os.ReadFile(filepath.Join(dir, f)); err != nil || string(got) != content {
			t.Errorf("%s = %q, %v – erwartet %q", f, got, err, content)
		}
	}
}

func wantNoHelpers(t *testing.T, dir string) {
	t.Helper()
	for _, n := range []string{restoreNew, restoreOld, restoreJournal} {
		if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
			t.Errorf("%s liegt noch da", n)
		}
	}
}

func chmod(t *testing.T, p string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(p, mode); err != nil {
		t.Error(err)
	}
}

// Lässt sich ein alter Eintrag nicht verschieben, dürfen die noch nicht
// verschobenen alten Einträge beim Zurückholen nicht gelöscht werden.
func TestRestoreSwapFailureKeepsLiveData(t *testing.T) {
	e, data, dest, file := restoreEnv(t)
	locked := filepath.Join(data, "m-gesperrt")
	if err := os.Mkdir(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "z-neu.txt"), []byte("live"), 0o644); err != nil {
		t.Fatal(err)
	}
	if j := e.finish(t)(e.s.RestoreApp(context.Background(), admin, dest, file)); j.Error == "" {
		t.Errorf("Auftrag ist nicht gescheitert: %+v", j)
	}
	wantFiles(t, data, "live", append([]string{"z-neu.txt"}, liveFiles...)...)
	if _, err := os.Stat(locked); err != nil {
		t.Error(err)
	}
	wantNoHelpers(t, data)
}

// Absturz, während die alten Daten beiseitegelegt werden.
func TestRecoverHalfMovedOldData(t *testing.T) {
	e, data, _, file := restoreEnv(t)
	old := filepath.Join(data, restoreOld)
	if err := writeJournal(data, restoreState{Phase: "swap", Backup: file}); err != nil {
		t.Fatal(err)
	}
	_ = os.Mkdir(old, 0o700)
	if err := os.Rename(filepath.Join(data, "a.txt"), filepath.Join(old, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	wantFiles(t, data, "live", liveFiles...)
	wantNoHelpers(t, data)
}

// Scheitert das Zurückholen mittendrin, muss ein zweiter Versuch die schon
// zurückgeholten Originale behalten.
func TestRollbackCanBeRepeated(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("braucht einen Nutzer ohne Root-Rechte")
	}
	data := t.TempDir()
	putLive(t, data, "live")
	if err := writeJournal(data, restoreState{Phase: "swap"}); err != nil {
		t.Fatal(err)
	}
	putLive(t, filepath.Join(data, restoreNew), "sicherung")
	if err := os.WriteFile(filepath.Join(data, restoreNew, "nur-neu.txt"), []byte("sicherung"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := swapIn(data); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, data, "sicherung", append([]string{"nur-neu.txt"}, liveFiles...)...)

	locked := filepath.Join(data, restoreOld, "b")
	chmod(t, locked, 0o555)
	if err := rollbackData(data); err == nil {
		t.Fatal("Zurückholen hätte scheitern müssen")
	}
	chmod(t, locked, 0o755)
	if err := rollbackData(data); err != nil {
		t.Fatal(err)
	}
	wantFiles(t, data, "live", liveFiles...)
	if _, err := os.Stat(filepath.Join(data, "nur-neu.txt")); err == nil {
		t.Error("Datei aus der Sicherung liegt noch da")
	}
	wantNoHelpers(t, data)
}

// Eine Sicherung ohne Datenteil darf vorhandene Daten nicht ersetzen.
func TestRestoreWithoutDataKeepsLiveData(t *testing.T) {
	e, data, dest, _ := restoreEnv(t)
	ctx := context.Background()
	app, err := e.st.AppByID(ctx, "nextcloud")
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.s.writeBackup(ctx, app, "", false, dest, nil, backupcrypt.Plan{}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	e.mustDone(t)(e.s.RestoreApp(ctx, admin, dest, res.File))
	wantFiles(t, data, "live", liveFiles...)
	wantNoHelpers(t, data)
}

// Fehlt der Datenordner (Speicher nicht eingebunden), ist das keine
// erfolgreiche Sicherung – sonst verdrängt sie die alten, vollständigen.
func TestBackupFailsWithoutDataDir(t *testing.T) {
	e, data, dest, _ := restoreEnv(t)
	ctx := context.Background()
	if err := os.Rename(data, data+"-weg"); err != nil {
		t.Fatal(err)
	}
	res, err := e.s.BackupApp(ctx, admin, "nextcloud", dest, true)
	if status(err) != 409 {
		t.Errorf("Sicherung ohne Datenordner: %+v, %v", res, err)
	}
	e.s.wg.Wait()
	if l, err := e.s.ListBackups(ctx, dest); err != nil || len(l) != 1 {
		t.Errorf("Sicherungen: %+v, %v", l, err)
	}
	if a := e.app(t, "nextcloud"); a.State != StateRunning {
		t.Errorf("Zustand %s", a.State)
	}
}

// Ein gekipptes Byte fällt nur über die Prüfsumme am Ende des Archivs auf.
func TestRestoreRejectsCorruptArchive(t *testing.T) {
	e, data, dest, _ := restoreEnv(t)
	ctx := context.Background()
	big := make([]byte, 1<<20)
	rand.New(rand.NewSource(1)).Read(big)
	if err := os.WriteFile(filepath.Join(data, "big.bin"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := e.s.BackupApp(ctx, admin, "nextcloud", dest, true)
	if err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	p := filepath.Join(dest, res.File)
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/2] ^= 0x10
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if j := e.finish(t)(e.s.RestoreApp(ctx, admin, dest, res.File)); !strings.Contains(j.Error, "beschädigt") {
		t.Errorf("beschädigtes Archiv angenommen: %+v", j)
	}
	if got, _ := os.ReadFile(filepath.Join(data, "big.bin")); string(got) != string(big) {
		t.Error("Daten verändert")
	}
	wantNoHelpers(t, data)
}

// Vor dem Zurückholen müssen die neu gestarteten Container gestoppt sein.
func TestRestoreStopsAppBeforeRollback(t *testing.T) {
	e, data, dest, file := restoreEnv(t)
	ups, stopped := 0, false
	e.s.Run = &hookRunner{next: e.s.Run, hook: func(sub string) bool {
		_, err := os.Stat(filepath.Join(data, restoreOld))
		switch sub {
		case "up":
			ups++
			if ups > 1 && err == nil {
				t.Error("App startet vor dem Zurückholen")
			}
			return ups == 1
		case "down":
			stopped = stopped || (ups == 1 && err == nil)
		}
		return false
	}}
	e.finish(t)(e.s.RestoreApp(context.Background(), admin, dest, file))
	if !stopped {
		t.Error("Container liefen beim Zurückholen weiter")
	}
	wantFiles(t, data, "live", liveFiles...)
	wantNoHelpers(t, data)
	if a := e.app(t, "nextcloud"); a.State != StateRunning {
		t.Errorf("Zustand %s (%s)", a.State, a.Message)
	}
}

// Klappt das Zurückholen nicht, darf die App nicht mit unvollständigen Daten
// starten; der nächste Start von oraOS holt den Rest zurück.
func TestRestoreRollbackFailureDoesNotStartApp(t *testing.T) {
	for _, installed := range []bool{true, false} {
		e, data, dest, file := restoreEnv(t)
		ctx := context.Background()
		if !installed {
			e.mustDone(t)(e.s.Remove(ctx, admin, "nextcloud"))
		}
		locked := filepath.Join(data, restoreOld, "b")
		ups := 0
		e.s.Run = &hookRunner{next: e.s.Run, hook: func(sub string) bool {
			if sub != "up" {
				return false
			}
			ups++
			if ups == 1 {
				chmod(t, locked, 0o555)
			}
			return ups == 1
		}}
		if j := e.finish(t)(e.s.RestoreApp(ctx, admin, dest, file)); j.Error == "" {
			t.Errorf("installiert=%v: Auftrag ist nicht gescheitert", installed)
		}
		if ups != 1 {
			t.Errorf("installiert=%v: App trotz unvollständiger Daten gestartet", installed)
		}
		if a, err := e.st.AppByID(ctx, "nextcloud"); err != nil || a.State != StateError {
			t.Errorf("installiert=%v: Zustand %q, %v", installed, a.State, err)
		}
		if _, err := e.s.BackupApp(ctx, admin, "nextcloud", dest, true); status(err) != 409 {
			t.Errorf("installiert=%v: unvollständige Daten gesichert: %v", installed, err)
		}
		chmod(t, locked, 0o755)
		if err := e.s.Recover(ctx); err != nil {
			t.Fatal(err)
		}
		e.s.wg.Wait()
		wantFiles(t, data, "live", liveFiles...)
		wantNoHelpers(t, data)
		if _, err := e.s.BackupApp(ctx, admin, "nextcloud", dest, true); err != nil {
			t.Errorf("installiert=%v: Sicherung nach dem Zurückholen: %v", installed, err)
		}
	}
}

// Lässt sich der Abschluss nicht vermerken (z. B. Speicher voll), dürfen die
// alten Daten nicht gelöscht werden: Der nächste Start holt sie zurück.
func TestRestoreJournalFailureKeepsOldData(t *testing.T) {
	e, data, dest, file := restoreEnv(t)
	ctx := context.Background()
	ups := 0
	e.s.Run = &hookRunner{next: e.s.Run, hook: func(sub string) bool {
		if sub == "up" {
			if ups++; ups == 1 {
				chmod(t, data, 0o555)
			}
		}
		return false
	}}
	e.finish(t)(e.s.RestoreApp(ctx, admin, dest, file))
	chmod(t, data, 0o755)
	if err := e.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	wantFiles(t, data, "live", liveFiles...)
	wantNoHelpers(t, data)
}

func TestBackupMissingSystemData(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.s.SystemDir = filepath.Join(e.tmp, "appdata")
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "nextcloud", Pool: SystemDisk, Settings: settingsFor["nextcloud"]}))
	dir := filepath.Join(e.s.SystemDir, "nextcloud")
	if err := os.Rename(dir, dir+"-weg"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.BackupApp(ctx, admin, "nextcloud", t.TempDir(), false); status(err) != 409 {
		t.Fatalf("fehlende Daten auf der Systemplatte: %v", err)
	}
}

func TestBackupRejectsUnreadableFile(t *testing.T) {
	e, data, dest, file := restoreEnv(t)
	ctx := context.Background()
	chmod(t, filepath.Join(data, "a.txt"), 0)
	if _, err := e.s.BackupApp(ctx, admin, "nextcloud", dest, true); err == nil {
		t.Error("Sicherung trotz Lesefehler abgeschlossen")
	}
	e.s.wg.Wait()
	if list, err := e.s.ListBackups(ctx, dest); err != nil || len(list) != 1 || list[0].File != file {
		t.Errorf("unvollständige Sicherung veröffentlicht: %d, %v", len(list), err)
	}
	if a := e.app(t, "nextcloud"); a.State != StateRunning {
		t.Errorf("App nach Lesefehler: %s", a.State)
	}
}

func TestRollbackWaitsForStop(t *testing.T) {
	e, data, dest, file := restoreEnv(t)
	ctx := context.Background()
	run := e.s.Run
	started := false
	e.s.Run = &hookRunner{next: run, hook: func(sub string) bool {
		if sub == "up" {
			started = true
			return true
		}
		return started && (sub == "down" || sub == "ps")
	}}
	if j := e.finish(t)(e.s.RestoreApp(ctx, admin, dest, file)); j.Error == "" || !started {
		t.Fatal("Fehler beim Start nicht erreicht")
	}
	old := filepath.Join(data, restoreOld)
	wantFiles(t, old, "live", liveFiles...)
	if err := e.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	wantFiles(t, old, "live", liveFiles...)
	wantFiles(t, data, "sicherung", liveFiles...)
	e.s.Run = run
	if err := e.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	wantFiles(t, data, "live", liveFiles...)
	wantNoHelpers(t, data)
}

func TestPendingRestoreBlocksStart(t *testing.T) {
	e, data, dest, file := restoreEnv(t)
	ctx := context.Background()
	if err := writeJournal(data, restoreState{Phase: phaseSwap, Backup: file}); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"start", "restart", "update"} {
		if _, err := e.s.Action(ctx, admin, "nextcloud", action); status(err) != 409 {
			e.s.wg.Wait()
			t.Fatalf("%s trotz offener Wiederherstellung: %v", action, err)
		}
	}
	if _, err := e.s.EditSettings(ctx, admin, "nextcloud", SettingsInput{}); status(err) != 409 {
		t.Fatalf("Einstellungen trotz offener Wiederherstellung: %v", err)
	}
	if _, err := e.s.RestoreApp(ctx, admin, dest, file); status(err) != 409 {
		t.Fatalf("zweite Wiederherstellung: %v", err)
	}
	e.mustDone(t)(e.s.Action(ctx, admin, "nextcloud", "stop"))
	if err := e.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	e.mustDone(t)(e.s.Action(ctx, admin, "nextcloud", "start"))
}

func TestRestoreRejectsMissingDataSection(t *testing.T) {
	e, data, dest, file := restoreEnv(t)
	ctx := context.Background()
	// Die Beschreibung verspricht Daten, doch im gültigen Archiv fehlt data/.
	man := BackupManifest{Format: backupFormat, App: "nextcloud", CatalogID: "nextcloud", HasData: true}
	body, err := json.Marshal(man)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	tw := tar.NewWriter(w)
	if err := writeTarFile(tw, backupManifest, body, e.s.now()); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, file), out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if j := e.finish(t)(e.s.RestoreApp(ctx, admin, dest, file)); !strings.Contains(j.Error, "Beschreibung") {
		t.Fatalf("fehlender Datenordner: %s", j.Error)
	}
	wantFiles(t, data, "live", liveFiles...)
	wantNoHelpers(t, data)
}

func TestPendingRestorePreventsReinstall(t *testing.T) {
	e, data, dest, file := restoreEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.Remove(ctx, admin, "nextcloud"))
	if err := writeJournal(data, restoreState{Phase: phaseNew, Backup: file}); err != nil {
		t.Fatal(err)
	}
	if j := e.finish(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "nextcloud", Pool: "tank", Settings: settingsFor["nextcloud"]})); j.Error == "" {
		t.Fatal("Neuinstallation trotz offener Wiederherstellung")
	}
	if j := e.finish(t)(e.s.RestoreApp(ctx, admin, dest, file)); j.Error == "" {
		t.Fatal("Vorhandenes Journal durch Wiederherstellung überschrieben")
	}
	wantFiles(t, data, "live", liveFiles...)
}

func TestUnreadableJournal(t *testing.T) {
	e, data, _, file := restoreEnv(t)
	ctx := context.Background()
	if err := writeJournal(data, restoreState{Phase: phaseSwap, Backup: file}); err != nil {
		t.Fatal(err)
	}
	chmod(t, filepath.Join(data, restoreJournal), 0)
	putLive(t, filepath.Join(data, restoreNew), "neu")
	if _, err := e.s.Action(ctx, admin, "nextcloud", "restart"); err == nil {
		t.Error("App trotz unlesbarem Journal gestartet")
	}
	e.s.wg.Wait()
	if err := e.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	wantFiles(t, filepath.Join(data, restoreNew), "neu", liveFiles...)
	chmod(t, filepath.Join(data, restoreJournal), 0600)
	if err := os.WriteFile(filepath.Join(data, restoreJournal), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	wantFiles(t, filepath.Join(data, restoreNew), "neu", liveFiles...)
}

func TestRestoreCleanupRetry(t *testing.T) {
	e, data, _, file := restoreEnv(t)
	ctx := context.Background()
	old := filepath.Join(data, restoreOld)
	putLive(t, old, "alt")
	chmod(t, old, 0500)
	if err := writeJournal(data, restoreState{Phase: phaseDone, Backup: file}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	if _, err := os.Stat(filepath.Join(data, restoreJournal)); err != nil {
		t.Error("Aufräumen fehlgeschlagen, Journal verloren")
	}
	chmod(t, old, 0700)
	if err := e.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	wantNoHelpers(t, data)
	wantFiles(t, data, "live", liveFiles...)
}

func TestBackupStopError(t *testing.T) {
	e, data, _, _ := restoreEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.Action(ctx, admin, "nextcloud", "stop"))
	marker := filepath.Join(e.s.Dir, "nextcloud", backupStopMarker)
	if err := os.WriteFile(marker, []byte("angehalten"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(data, data+"-weg"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(data, []byte("Kein Ordner"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	if app := e.app(t, "nextcloud"); app.State != StateError || !strings.Contains(app.Message, "Starten") {
		t.Fatalf("fehlende Rückmeldung: %s %s", app.State, app.Message)
	}
}

type removeOnWrite struct {
	bytes.Buffer
	path string
}

func (w *removeOnWrite) Write(p []byte) (int, error) {
	if w.path != "" && bytes.Contains(p, []byte("Inhalt vor dem Löschen")) {
		if err := os.Remove(w.path); err != nil {
			return 0, err
		}
		w.path = ""
	}
	return w.Buffer.Write(p)
}

func TestBackupVanishedFile(t *testing.T) {
	data := t.TempDir()
	putLive(t, data, "Inhalt vor dem Löschen")
	w := &removeOnWrite{path: filepath.Join(data, "c.txt")}
	tw := tar.NewWriter(w)
	var warn warnings
	if err := writeDataTree(context.Background(), tw, data, &warn); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if w.path != "" || len(warn.result()) != 1 || !strings.Contains(warn.result()[0], "c.txt") {
		t.Fatalf("Hinweise: %v", warn.result())
	}
}

// Kann Docker beim Zurückholen nicht angehalten werden, muss nach dem
// Neustart auch der zu den Daten gehörende Projektstand verfügbar sein.
func TestRecoverProjectAndData(t *testing.T) {
	e, data, dest, file := restoreEnv(t)
	ctx := context.Background()
	const id = "nextcloud"
	chmod(t, data, 0700)
	env := filepath.Join(e.s.Dir, id, ".env")
	if err := os.WriteFile(env, []byte("WERT=vorher\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.st.UpdateAppSettings(ctx, id, map[string]int{"http": 6090}, map[string]string{"ordner": "vorher"}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetAppCustom(ctx, id, true, "vorher"); err != nil {
		t.Fatal(err)
	}
	started := false
	run := e.s.Run
	e.s.Run = &hookRunner{next: run, hook: func(sub string) bool {
		if sub == "up" {
			started = true
			return true
		}
		return started && (sub == "down" || sub == "ps")
	}}
	if j := e.finish(t)(e.s.RestoreApp(ctx, admin, dest, file)); j.Error == "" || !started {
		t.Fatalf("Abbruch beim Start nicht erreicht: %v", j.Error)
	}
	if _, err := e.s.Remove(ctx, admin, id); status(err) != 409 {
		t.Fatalf("App mit offenem Journal entfernt: %v", err)
	}
	// Simulierter Absturz nach dem Übernehmen der neuen Projektdateien.
	if err := os.WriteFile(env, []byte("WERT=nachher\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.st.UpdateAppSettings(ctx, id, map[string]int{"http": 6091}, map[string]string{"ordner": "nachher"}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetAppCustom(ctx, id, false, "nachher"); err != nil {
		t.Fatal(err)
	}
	e.s.Run = run
	if err := e.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	wantFiles(t, data, "live", liveFiles...)
	wantFiles(t, filepath.Dir(env), "WERT=vorher\n", ".env")
	if fi, err := os.Stat(data); err != nil || fi.Mode().Perm() != 0700 {
		t.Error("vorherige Ordnerrechte fehlen")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(env), restoreProjectFile)); !os.IsNotExist(err) {
		t.Error("Projektkopie nicht entfernt")
	}
	wantNoHelpers(t, data)
	if a, err := e.st.AppByID(ctx, id); err != nil || a.Ports["http"] != 6090 || a.Settings["ordner"] != "vorher" || a.Version != "vorher" || !a.Custom || a.State != StateStopped || !strings.Contains(a.Message, "Starten") {
		t.Errorf("Projektstand nicht zurückgeholt: %s %s", a.Version, a.Message)
	}
}

func TestRecoverAsync(t *testing.T) {
	e, data, _, file := restoreEnv(t)
	if err := writeJournal(data, restoreState{Phase: phaseSwap, Backup: file}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	resume := make(chan struct{})
	defer close(resume)
	e.s.Run = &hookRunner{next: e.s.Run, hook: func(sub string) bool {
		if sub == "down" {
			<-resume
		}
		return false
	}}
	done := make(chan error, 1)
	go func() { done <- e.s.Recover(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Dienststart wartet auf Docker")
	}
	if _, err := e.s.Action(ctx, admin, "nextcloud", "start"); status(err) != 409 {
		t.Errorf("Keine Sperre während des Zurückholens: %v", err)
	}
}

func TestMissingJournalKeepsBothCopies(t *testing.T) {
	e, data, _, _ := restoreEnv(t)
	ctx := context.Background()
	putLive(t, filepath.Join(data, restoreOld), "alt")
	putLive(t, filepath.Join(data, restoreNew), "neu")
	if err := e.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	if _, err := e.s.Action(ctx, admin, "nextcloud", "start"); status(err) != 409 {
		t.Fatalf("Start trotz fehlendem Journal: %v", err)
	}
	wantFiles(t, filepath.Join(data, restoreNew), "neu", liveFiles...)
	wantFiles(t, filepath.Join(data, restoreOld), "alt", liveFiles...)
}

func TestUnreadableProjectPreventsRestore(t *testing.T) {
	e, data, dest, file := restoreEnv(t)
	ctx := context.Background()
	p := filepath.Join(e.s.Dir, "nextcloud", ".env")
	if err := os.WriteFile(p, []byte("WERT=vorher\n"), 0600); err != nil {
		t.Fatal(err)
	}
	chmod(t, p, 0)
	if _, err := e.s.BackupApp(ctx, admin, "nextcloud", dest, false); err == nil {
		t.Error("unlesbare Projektdatei in Sicherung übersprungen")
	}
	if j := e.finish(t)(e.s.RestoreApp(ctx, admin, dest, file)); j.Error == "" {
		t.Error("Wiederherstellung ohne vorherigen Projektstand")
	}
	chmod(t, p, 0600)
	wantFiles(t, filepath.Dir(p), "WERT=vorher\n", ".env")
	wantFiles(t, data, "live", liveFiles...)
	wantNoHelpers(t, data)
}
