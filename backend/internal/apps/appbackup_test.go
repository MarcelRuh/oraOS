package apps

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanRel(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "../x", "/etc/passwd", "a/../../b", "a//b", "a/./b", "a\x00b"} {
		if cleanRel(bad) {
			t.Errorf("cleanRel(%q) = true", bad)
		}
	}
	for _, ok := range []string{"a", "a/b", "config/app.db", "..hidden"} {
		if !cleanRel(ok) {
			t.Errorf("cleanRel(%q) = false", ok)
		}
	}
}

func TestSplitBackupFile(t *testing.T) {
	name := backupName("jellyfin", time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC), 1)
	if _, _, ok := splitBackupFile("jellyfin/" + name); !ok {
		t.Fatalf("gültiger Name abgelehnt: %s", name)
	}
	for _, bad := range []string{name, "../" + name, "jellyfin/../" + name, "nextcloud/" + name,
		"jellyfin/x.tar.gz", "/jellyfin/" + name, "jellyfin/" + name + "/x"} {
		if _, _, ok := splitBackupFile(bad); ok {
			t.Errorf("splitBackupFile(%q) = ok", bad)
		}
	}
}

func TestOpenBackupFileRejectsSymlinks(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.tar.gz")
	_ = os.WriteFile(outside, []byte("x"), 0o600)
	name := backupName("jellyfin", time.Now(), 1)
	_ = os.MkdirAll(filepath.Join(dir, "jellyfin"), 0o700)
	if err := os.Symlink(outside, filepath.Join(dir, "jellyfin", name)); err != nil {
		t.Fatal(err)
	}
	if f, err := OpenBackupFile(dir, "jellyfin/"+name); err == nil {
		f.Close()
		t.Fatal("Link auf Datei außerhalb wurde geöffnet")
	}
	// Ordner-Link
	dir2 := t.TempDir()
	_ = os.Symlink(filepath.Dir(outside), filepath.Join(dir2, "jellyfin"))
	if f, err := OpenBackupFile(dir2, "jellyfin/"+name); err == nil {
		f.Close()
		t.Fatal("Ordner-Link wurde verfolgt")
	}
}

func TestPruneBackups(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "jellyfin")
	_ = os.MkdirAll(app, 0o700)
	base := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	var names []string
	for i := 0; i < 5; i++ {
		ts := base.AddDate(0, 0, i)
		n := backupName("jellyfin", ts, 1)
		p := filepath.Join(app, n)
		_ = os.WriteFile(p, []byte("x"), 0o600)
		_ = os.Chtimes(p, ts, ts)
		names = append(names, n)
	}
	other := filepath.Join(app, "notizen.txt")
	_ = os.WriteFile(other, []byte("bleibt"), 0o600)
	oldPart := filepath.Join(app, ".jellyfin-20261101-030000.tar.gz.part")
	_ = os.WriteFile(oldPart, nil, 0o600)
	_ = os.Chtimes(oldPart, base.AddDate(0, -1, 0), base.AddDate(0, -1, 0))
	newPart := filepath.Join(app, ".jellyfin-20261210-030000.tar.gz.part")
	_ = os.WriteFile(newPart, nil, 0o600)
	now := base.AddDate(0, 0, 10)
	_ = os.Chtimes(newPart, now, now)

	n, err := PruneBackups(dir, BackupResult{App: "jellyfin", File: "jellyfin/" + names[4], Size: 1}, 2, now, nil)
	if err != nil || n != 4 {
		t.Fatalf("PruneBackups = %d, %v (erwartet 3 alte + 1 .part)", n, err)
	}
	for i, name := range names {
		_, err := os.Stat(filepath.Join(app, name))
		if keep := i >= 3; keep != (err == nil) {
			t.Errorf("%s: vorhanden=%v", name, err == nil)
		}
	}
	for _, p := range []string{other, newPart} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s wurde gelöscht", filepath.Base(p))
		}
	}
	if _, err := os.Stat(oldPart); err == nil {
		t.Error("alte .part-Datei liegt noch")
	}
	if n, _ := PruneBackups(dir, BackupResult{App: "../x", File: "../x", Size: 1}, 1, now, nil); n != 0 {
		t.Error("ungültige App-Kennung")
	}
}

func TestBackupRestoreRoundTrip(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "nextcloud", Pool: "tank", Settings: settingsFor["nextcloud"]}))
	ds, err := e.stor.Dataset(ctx, "tank/appdata/nextcloud")
	if err != nil {
		t.Fatal(err)
	}
	data := e.s.hostPath(ds.Mountpoint)
	_ = os.MkdirAll(filepath.Join(data, "files", "anna"), 0o755)
	if err := os.WriteFile(filepath.Join(data, "files", "anna", "urlaub.txt"), []byte("Strand"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink("urlaub.txt", filepath.Join(data, "files", "anna", "link.txt"))
	dest := filepath.Join(e.tmp, "sicherungen")
	_ = os.MkdirAll(dest, 0o755)

	if _, err := e.s.BackupApp(ctx, user, "nextcloud", dest, true); status(err) != 403 {
		t.Errorf("Nicht-Admin: %v", err)
	}
	if _, err := e.s.BackupApp(ctx, admin, "nextcloud", data, true); status(err) != 400 {
		t.Errorf("Ziel im Datenordner: %v", err)
	}
	res, err := e.s.BackupApp(ctx, admin, "nextcloud", dest, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Size == 0 || res.App != "nextcloud" {
		t.Fatalf("Ergebnis %+v", res)
	}
	e.s.wg.Wait()
	if a := e.app(t, "nextcloud"); a.State != StateRunning {
		t.Errorf("nach Sicherung: %s", a.State)
	}
	list, err := e.s.ListBackups(ctx, dest)
	if err != nil || len(list) != 1 || list[0].File != res.File || !list[0].Installed || !list[0].HasData {
		t.Fatalf("ListBackups = %+v, %v", list, err)
	}

	// Daten verändern und App entfernen – die Sicherung holt alles zurück.
	_ = os.WriteFile(filepath.Join(data, "files", "anna", "urlaub.txt"), []byte("kaputt"), 0o644)
	_ = os.WriteFile(filepath.Join(data, "neu.txt"), []byte("weg damit"), 0o644)
	e.mustDone(t)(e.s.Remove(ctx, admin, "nextcloud"))
	if _, err := e.s.RestoreApp(ctx, user, dest, res.File); status(err) != 403 {
		t.Errorf("Nicht-Admin: %v", err)
	}
	if _, err := e.s.RestoreApp(ctx, admin, dest, "nextcloud/../../etc"); status(err) != 400 {
		t.Errorf("Pfad-Angriff: %v", err)
	}
	e.mustDone(t)(e.s.RestoreApp(ctx, admin, dest, res.File))
	a := e.app(t, "nextcloud")
	if a.State != StateRunning {
		t.Errorf("nach Wiederherstellung: %s (%s)", a.State, a.Message)
	}
	got, _ := os.ReadFile(filepath.Join(data, "files", "anna", "urlaub.txt"))
	if string(got) != "Strand" {
		t.Errorf("Datei = %q", got)
	}
	if l, err := os.Readlink(filepath.Join(data, "files", "anna", "link.txt")); err != nil || l != "urlaub.txt" {
		t.Errorf("Link = %q, %v", l, err)
	}
	if _, err := os.Stat(filepath.Join(data, "neu.txt")); err == nil {
		t.Error("neuere Datei liegt noch da")
	}
	for _, rest := range []string{restoreNew, restoreOld} {
		if _, err := os.Stat(filepath.Join(data, rest)); err == nil {
			t.Errorf("%s liegt noch da", rest)
		}
	}
	if err := DeleteBackup(dest, res.File); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.s.ListBackups(ctx, dest); len(list) != 0 {
		t.Errorf("nach Löschen: %d", len(list))
	}
}

func TestPruneProtectsOtherNames(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "ora")
	if err := os.Mkdir(app, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	const latest = "ora-20261223-220000.tar.gz"
	other := []string{"ora-music-20261222-000000.tar.gz.age", ".ora-music-20261222-000000.tar.gz.part", ".ora-entwurf.tar.gz.part"}
	for _, name := range append(other, latest) {
		path := filepath.Join(app, name)
		if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if name != latest {
			then := now.Add(-48 * time.Hour)
			if err := os.Chtimes(path, then, then); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, _, ok := splitBackupFile("ora/" + other[0]); ok {
		t.Error("falsche App zugeordnet")
	}
	if n, err := PruneBackups(dir, BackupResult{App: "ora", File: "ora/" + latest, Size: 1}, 1, now, nil); err != nil || n != 0 {
		t.Errorf("fremde Dateien entfernt: %d %v", n, err)
	}
	for _, name := range other {
		if _, err := os.Stat(filepath.Join(app, name)); err != nil {
			t.Error(err)
		}
	}
}

func TestProtectionMissingArchiveStopsPruning(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "ora"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		name := fmt.Sprintf("ora/ora-20261223-22000%d.update.tar.gz", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := pruneBackups(nil, dir, BackupResult{App: "ora", File: "ora/ora-20261223-220005.update.tar.gz", Size: 1}, 3, time.Now(), nil); err == nil || n != 0 {
		t.Fatalf("trotz fehlendem Archiv gelöscht: %d %v", n, err)
	}
}

func TestPruneRejectsReplacedArchive(t *testing.T) {
	e := newEnv(t)
	dest := t.TempDir()
	const id = "jellyfin"
	e.mustDone(t)(e.s.Install(t.Context(), admin, InstallInput{CatalogID: id, Pool: "tank", Settings: settingsFor[id]}))
	backup := func() BackupResult {
		res, err := e.s.BackupApp(t.Context(), admin, id, dest, true)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	older, latest := backup(), backup()
	p := filepath.Join(dest, latest.File)
	if err := os.Rename(p, p+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, latest.Size), 0600); err != nil {
		t.Fatal(err)
	}
	if n, err := PruneBackups(dest, latest, 1, time.Now(), nil); !errors.Is(err, ErrBackupChanged) || n != 0 {
		t.Errorf("falsches Archiv: %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(dest, older.File)); err != nil {
		t.Error(err)
	}
}

func TestWriteDataTreeInterruptedFile(t *testing.T) {
	for _, action := range []string{"cancel", "replace"} {
		t.Run(action, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			dir := t.TempDir()
			path := filepath.Join(dir, "database")
			const size = 1 << 20
			if err := os.WriteFile(path, make([]byte, size), 0600); err != nil {
				t.Fatal(err)
			}
			changed := false
			w := &countingWriter{w: io.Discard, tell: func(n uint64) {
				if changed || n < 64<<10 {
					return
				}
				changed = true
				if action == "cancel" {
					cancel()
					return
				}
				if err := os.WriteFile(path+".tmp", []byte("neu"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+".tmp", path); err != nil {
					t.Fatal(err)
				}
			}}
			err := writeDataTree(ctx, tar.NewWriter(w), dir, &warnings{})
			if !changed {
				t.Fatal("Datei nicht erreicht")
			}
			if action == "cancel" {
				if !errors.Is(err, context.Canceled) || w.n >= size {
					t.Fatalf("Abbruch mitten in der Datei: %d Bytes, Fehler %v", w.n, err)
				}
			} else {
				wantStatus(t, err, "app_data_changed")
			}
		})
	}
}

func BenchmarkWriteDataTree(b *testing.B) {
	dir := b.TempDir()
	data := make([]byte, 4096)
	for i := range 128 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprint(i)), data, 0600); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		tw := tar.NewWriter(io.Discard)
		if err := writeDataTree(b.Context(), tw, dir, &warnings{}); err != nil {
			b.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

type growOnWrite struct{ path string }

func (w *growOnWrite) Write(b []byte) (int, error) {
	if w.path != "" && len(b) > 0 {
		f, err := os.OpenFile(w.path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		if _, err = f.WriteString("neu"); err != nil {
			return 0, err
		}
		w.path = ""
	}
	return len(b), nil
}

func TestBackupGrowingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daten")
	if err := os.WriteFile(path, []byte("alt"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := &growOnWrite{path: path}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	err = writeDataFile(t.Context(), tar.NewWriter(w), root, "daten", f, make([]byte, 4096))
	if w.path != "" {
		t.Fatal("Datei nicht verändert")
	}
	wantStatus(t, err, "app_data_changed")
}
func TestPruneLeavesReplacedCandidate(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "ora"), 0700); err != nil {
		t.Fatal(err)
	}
	const old = "ora/ora-20261222-010000.tar.gz"
	const latest = "ora/ora-20261223-010000.tar.gz"
	for _, file := range []string{old, latest} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, old)
	skip := func(file string) bool {
		if file == old {
			if err := os.Rename(path, path+".moved"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("neu"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return false
	}
	n, _ := PruneBackups(dir, BackupResult{App: "ora", File: latest, Size: 1}, 1, time.Now(), skip)
	if b, err := os.ReadFile(path); err != nil || string(b) != "neu" || n != 0 {
		t.Fatalf("Datei ausgetauscht: %q %d %v", b, n, err)
	}
}
