package apps

import (
	"context"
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

	n, err := PruneBackups(dir, "jellyfin", 2, now, nil)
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
	if n, _ := PruneBackups(dir, "../x", 1, now, nil); n != 0 {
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
