package apps

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oraos/internal/backupcrypt"
	"oraos/internal/svc"
)

// protect schaltet in der Testumgebung die Verschlüsselung ein.
func protect(t *testing.T, e *env) string {
	t.Helper()
	c := &backupcrypt.Service{Store: e.st, Path: filepath.Join(t.TempDir(), backupcrypt.FileName)}
	key, err := c.Create()
	if err != nil {
		t.Fatal(err)
	}
	in := backupcrypt.Defaults()
	in.Encrypt, in.Key = true, key
	if err := c.Save(t.Context(), in, true); err != nil {
		t.Fatal(err)
	}
	e.s.Crypt = c
	return key
}

// otherKey ist ein frisches System, das nur einen eigenen Schlüssel hat.
func otherKey(t *testing.T, e *env) *backupcrypt.Service {
	t.Helper()
	c := &backupcrypt.Service{Store: e.st, Path: filepath.Join(t.TempDir(), backupcrypt.FileName)}
	if _, err := c.Create(); err != nil {
		t.Fatal(err)
	}
	return c
}

func wantStatus(t *testing.T, err error, code string) {
	t.Helper()
	var se *svc.Error
	if !errors.As(err, &se) || se.Code != code {
		t.Fatalf("Fehler = %v, erwartet %q", err, code)
	}
}

func listOne(t *testing.T, e *env, dest, file string) BackupInfo {
	t.Helper()
	list, err := e.s.ListBackups(t.Context(), dest)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		if b.File == file {
			return b
		}
	}
	t.Fatalf("%s fehlt in der Liste: %+v", file, list)
	return BackupInfo{}
}

// wantNoTestFolder: Von einer Testwiederherstellung darf nichts übrig bleiben.
func wantNoTestFolder(t *testing.T, e *env) {
	t.Helper()
	ds, err := e.stor.Dataset(t.Context(), "tank")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(e.s.hostPath(ds.Mountpoint), restoreTest)); !os.IsNotExist(err) {
		t.Fatalf("Testordner nicht aufgeräumt: %v", err)
	}
}

func TestEncryptedBackupRestore(t *testing.T) {
	e, data, dest, old := restoreEnv(t)
	ctx := context.Background()
	protect(t, e)
	putLive(t, data, "sicherung")
	res, err := e.s.BackupApp(ctx, admin, "nextcloud", dest, true)
	if err != nil {
		t.Fatal(err)
	}
	e.s.wg.Wait()
	if !strings.HasSuffix(res.File, ".tar.gz.age") {
		t.Fatalf("Name = %q", res.File)
	}
	raw, err := os.ReadFile(filepath.Join(dest, res.File))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte("age-encryption.org/v1\n")) || bytes.Contains(raw, []byte("nextcloud")) {
		t.Fatal("Sicherung ist nicht verschlüsselt")
	}
	if b := listOne(t, e, dest, res.File); !b.Encrypted || b.Problem != "" || !b.Installed || !b.HasData || b.Name == "" {
		t.Fatalf("Eintrag = %+v", b)
	}
	// Bisherige Sicherungen bleiben lesbar.
	if b := listOne(t, e, dest, old); b.Encrypted || b.Problem != "" {
		t.Fatalf("alter Eintrag = %+v", b)
	}
	for _, file := range []string{old, res.File} {
		putLive(t, data, "live")
		if err := e.s.CheckBackup(ctx, dest, file); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if err := e.s.TestRestore(ctx, dest, file); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		wantNoTestFolder(t, e)
		wantFiles(t, data, "live", liveFiles...)
		e.mustDone(t)(e.s.RestoreApp(ctx, admin, dest, file))
		e.s.wg.Wait()
		wantFiles(t, data, "sicherung", liveFiles...)
		wantNoHelpers(t, data)
	}
}

func TestEncryptedBackupOnFreshMachine(t *testing.T) {
	e, data, dest, _ := restoreEnv(t)
	ctx := context.Background()
	protect(t, e)
	res, err := e.s.BackupApp(ctx, admin, "nextcloud", dest, false)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := e.s.Crypt.Export()
	if err != nil {
		t.Fatal(err)
	}
	fresh := otherKey(t, e)
	e.s.Crypt = fresh
	if b := listOne(t, e, dest, res.File); !b.Encrypted || b.Problem != "backup_key_missing" || b.App != "nextcloud" || b.CreatedAt.IsZero() || b.Size == 0 {
		t.Fatalf("Eintrag = %+v", b)
	}
	_, err = e.s.RestoreApp(ctx, admin, dest, res.File)
	wantStatus(t, err, "backup_key_missing")
	wantStatus(t, e.s.CheckBackup(ctx, dest, res.File), "backup_key_missing")
	wantStatus(t, e.s.TestRestore(ctx, dest, res.File), "backup_key_missing")
	wantFiles(t, data, "live", liveFiles...)

	if _, err := fresh.Import(saved); err != nil {
		t.Fatal(err)
	}
	e.mustDone(t)(e.s.RestoreApp(ctx, admin, dest, res.File))
	e.s.wg.Wait()
}

func TestDamagedBackups(t *testing.T) {
	e, data, dest, plain := restoreEnv(t)
	ctx := context.Background()
	protect(t, e)
	res, err := e.s.BackupApp(ctx, admin, "nextcloud", dest, false)
	if err != nil {
		t.Fatal(err)
	}
	flip := func(at func(n int) int) func([]byte) []byte {
		return func(b []byte) []byte { b[at(len(b))] ^= 1; return b }
	}
	for _, c := range []struct {
		name, src string
		change    func([]byte) []byte
	}{
		{"verschlüsselt: Mitte verändert", res.File, flip(func(n int) int { return n - n/3 })},
		{"verschlüsselt: letztes Byte verändert", res.File, flip(func(n int) int { return n - 1 })},
		{"verschlüsselt: gekürzt", res.File, func(b []byte) []byte { return b[:len(b)-20] }},
		{"verschlüsselt: verlängert", res.File, func(b []byte) []byte { return append(b, "mehr"...) }},
		{"verschlüsselt: Kopf verändert", res.File, func(b []byte) []byte {
			b[bytes.Index(b, []byte("\n--- "))+10] ^= 1
			return b
		}},
		{"unverschlüsselt: Mitte verändert", plain, flip(func(n int) int { return n / 2 })},
		{"unverschlüsselt: Prüfsumme verändert", plain, flip(func(n int) int { return n - 6 })},
		{"unverschlüsselt: gekürzt", plain, func(b []byte) []byte { return b[:len(b)-20] }},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(dest, c.src))
			if err != nil {
				t.Fatal(err)
			}
			file := "nextcloud/nextcloud-20200101-010101.tar.gz"
			if c.src == res.File {
				file += backupcrypt.Ext
			}
			bad := c.change(raw)
			if err := os.WriteFile(filepath.Join(dest, file), bad, 0o600); err != nil {
				t.Fatal(err)
			}
			wantStatus(t, e.s.CheckBackup(ctx, dest, file), "backup_invalid")
			wantStatus(t, e.s.TestRestore(ctx, dest, file), "backup_invalid")
			wantNoTestFolder(t, e)
			if job, err := e.s.RestoreApp(ctx, admin, dest, file); err == nil {
				e.s.wg.Wait()
				if j, _ := e.st.JobByID(ctx, job.ID); j.FinishedAt != 0 && j.Error == "" {
					t.Fatal("beschädigte Sicherung wurde eingespielt")
				}
			}
			e.s.wg.Wait()
			wantFiles(t, data, "live", liveFiles...)
			// Eine Prüfung löscht oder verändert nie etwas.
			if after, err := os.ReadFile(filepath.Join(dest, file)); err != nil || !bytes.Equal(after, bad) {
				t.Fatalf("Sicherung nach der Prüfung verändert: %v", err)
			}
		})
	}
}

func TestBackupNeedsKeyBeforeStopping(t *testing.T) {
	e, _, dest, _ := restoreEnv(t)
	protect(t, e)
	if err := os.Remove(e.s.Crypt.Path); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadDir(filepath.Join(dest, "nextcloud"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.s.BackupApp(t.Context(), admin, "nextcloud", dest, true)
	wantStatus(t, err, "backup_key_missing")
	after, _ := os.ReadDir(filepath.Join(dest, "nextcloud"))
	if len(after) != len(before) {
		t.Fatal("ohne Schlüssel wurde etwas geschrieben")
	}
	if a := e.app(t, "nextcloud"); a.State != StateRunning {
		t.Fatalf("App = %s", a.State)
	}
}

func TestVerifyPartRejectsDamage(t *testing.T) {
	e, _, dest, plain := restoreEnv(t)
	raw, err := os.ReadFile(filepath.Join(dest, plain))
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/2] ^= 1
	p := filepath.Join(t.TempDir(), "part")
	_ = os.WriteFile(p, raw, 0o600)
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	wantStatus(t, e.s.verifyPart(t.Context(), f, "nextcloud"), "backup_verify_failed")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := e.s.verifyPart(ctx, f, "nextcloud"); err != context.Canceled {
		t.Fatalf("Abbruch = %v", err)
	}
}

func TestListShowsUnreadableBackups(t *testing.T) {
	e, _, dest, _ := restoreEnv(t)
	file := "nextcloud/nextcloud-20200102-030405.update.tar.gz"
	if err := os.WriteFile(filepath.Join(dest, file), []byte("kaputt"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := listOne(t, e, dest, file)
	if b.Problem != "backup_invalid" || b.App != "nextcloud" || !b.Installed || !b.UpdateProtection || b.Size != 6 || b.CreatedAt.Year() != 2020 {
		t.Fatalf("Eintrag = %+v", b)
	}
	if err := DeleteBackup(dest, file); err != nil {
		t.Fatal(err)
	}
}

func TestPruneSkipsDamaged(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "jellyfin")
	_ = os.MkdirAll(app, 0o700)
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	var names []string
	for i := range 5 {
		ts := now.AddDate(0, 0, i-6)
		n := backupName("jellyfin", ts, 1)
		if i%2 == 1 {
			n += backupcrypt.Ext
		}
		_ = os.WriteFile(filepath.Join(app, n), []byte("x"), 0o600)
		_ = os.Chtimes(filepath.Join(app, n), ts, ts)
		names = append(names, n)
	}
	part := filepath.Join(app, ".jellyfin-20261101-030000.tar.gz.age.part")
	_ = os.WriteFile(part, nil, 0o600)
	_ = os.Chtimes(part, now.AddDate(0, 0, -9), now.AddDate(0, 0, -9))
	// Die neueste Sicherung ist beschädigt: Sie zählt nicht mit und bleibt.
	n, err := PruneBackups(dir, BackupResult{App: "jellyfin", File: "jellyfin/" + names[3], Size: 1}, 2, now, func(f string) bool { return f == "jellyfin/"+names[4] })
	if err != nil || n != 3 { // zwei Sicherungen und die alte .part-Datei
		t.Fatalf("entfernt = %d, %v", n, err)
	}
	for i, name := range names {
		if _, err := os.Stat(filepath.Join(app, name)); (err == nil) != (i >= 2) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatal("alte .part-Datei bleibt liegen")
	}
}

func TestRestorePreservesExistingFolder(t *testing.T) {
	for _, link := range []bool{false, true} {
		t.Run(map[bool]string{false: "Ordner", true: "Link"}[link], func(t *testing.T) {
			e, _, dest, file := restoreEnv(t)
			ds, err := e.stor.Dataset(t.Context(), "tank")
			if err != nil {
				t.Fatal(err)
			}
			stage := filepath.Join(e.s.hostPath(ds.Mountpoint), restoreTest)
			path := stage
			if link {
				path = t.TempDir()
				if err := os.Symlink(path, stage); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Join(path, "data"), 0700); err != nil {
				t.Fatal(err)
			}
			keep := filepath.Join(path, "data", "behalten")
			if err := os.WriteFile(keep, []byte("alt"), 0600); err != nil {
				t.Fatal(err)
			}
			e.s.removeRestoreTests(t.Context())
			e.s.wg.Wait()
			if err := e.s.TestRestore(t.Context(), dest, file); err == nil {
				t.Fatal("fremder Testordner wurde verwendet")
			}
			if b, err := os.ReadFile(filepath.Join(stage, "data", "behalten")); err != nil || string(b) != "alt" {
				t.Fatalf("fremde Daten verändert: %v", err)
			}
		})
	}
}

func TestRecoverRemovesRestoreTest(t *testing.T) {
	e, _, _, _ := restoreEnv(t)
	ds, err := e.stor.Dataset(t.Context(), "tank")
	if err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(e.s.hostPath(ds.Mountpoint), restoreTest)
	if err := newTestFolder(stage); err != nil {
		t.Fatal(err)
	}
	left := filepath.Join(stage, "data", "rest")
	if err := os.MkdirAll(left, 0o700); err != nil {
		t.Fatal(err)
	}
	e.s.removeRestoreTests(t.Context())
	e.s.wg.Wait()
	wantNoTestFolder(t, e)
}
