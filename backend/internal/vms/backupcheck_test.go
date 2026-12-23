package vms

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/backupcrypt"
	"oraos/internal/store"
)

func newKey(t *testing.T, st *store.Store) (*backupcrypt.Service, string) {
	t.Helper()
	c := &backupcrypt.Service{Store: st, Path: filepath.Join(t.TempDir(), backupcrypt.FileName)}
	key, err := c.Create()
	if err != nil {
		t.Fatal(err)
	}
	return c, key
}

// protected liefert einen Dienst mit eingeschalteter Verschlüsselung und einen
// leeren Sicherungsordner.
func protected(t *testing.T) (s *Service, c Config, st *store.Store, target string) {
	t.Helper()
	s, runner, c := setup(t)
	probe := s.probe
	s.probe = func() Overview { h := probe(); h.Free = 4 * gib; return h }
	runner.On(stopped(t), status("inactive", ""))
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	crypt, key := newKey(t, st)
	in := backupcrypt.Defaults()
	in.Encrypt, in.Key = true, key
	if err := crypt.Save(t.Context(), in, true); err != nil {
		t.Fatal(err)
	}
	s.Crypt = crypt
	target, err = s.BackupFolder(t.Context(), "/DATA/Sicherung", true)
	if err != nil {
		t.Fatal(err)
	}
	return s, c, st, target
}

func listed(t *testing.T, s *Service, target, file string) BackupInfo {
	t.Helper()
	list, err := s.ListBackups(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		if b.File == file {
			return b
		}
	}
	t.Fatalf("%s fehlt: %+v", file, list)
	return BackupInfo{}
}

func TestEncryptedBackup(t *testing.T) {
	t.Parallel()
	s, c, st, target := protected(t)
	ctx := t.Context()
	src, want := guest(t, s, c)
	crypt := s.Crypt
	s.Crypt = nil
	old, err := s.Backup(ctx, boss, testID, target)
	if err != nil {
		t.Fatal(err)
	}
	s.Crypt = crypt
	b, err := s.Backup(ctx, boss, testID, target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(old.File, ".vm.tar.gz") || !strings.HasSuffix(b.File, ".vm.tar.gz.age") {
		t.Fatalf("Namen: %s, %s", old.File, b.File)
	}
	raw, err := os.ReadFile(filepath.Join(target, b.File))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte("age-encryption.org/v1\n")) || bytes.Contains(raw, []byte("\x1f\x8b\x08\x00")) {
		t.Fatal("Sicherung ist nicht verschlüsselt")
	}
	if got := listed(t, s, target, b.File); !got.Encrypted || got.Problem != "" || got.Name != c.Name || got.Size != b.Size {
		t.Errorf("Eintrag: %+v", got)
	}
	if got := listed(t, s, target, old.File); got.Encrypted || got.Problem != "" || got.Name != c.Name {
		t.Errorf("Bisherige Sicherung: %+v", got)
	}

	// Prüfung und Testwiederherstellung verändern nichts.
	for _, file := range []string{old.File, b.File} {
		if err := s.CheckBackup(ctx, target, file); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if err := s.TestRestore(ctx, target, file); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	if dirs, _ := os.ReadDir(s.dir); len(dirs) != 1 || dirs[0].Name() != testID {
		t.Fatalf("Reste: %v", dirs)
	}
	checkGuest(t, src, c, want)
	s.create.Lock()
	wantCode(t, s.TestRestore(ctx, target, b.File), "vm_busy")
	s.create.Unlock()
	probe := s.probe
	s.probe = func() Overview { h := probe(); h.Free = gib; return h }
	wantCode(t, s.TestRestore(ctx, target, b.File), "restore_test_no_space")
	s.probe = probe

	// Eine frische Maschine braucht zuerst den aufbewahrten Schlüssel.
	saved, err := crypt.Export()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}
	fresh, _ := newKey(t, st)
	s.Crypt = fresh
	if got := listed(t, s, target, b.File); got.Problem != "backup_key_missing" || !got.Encrypted || got.VM != testID || got.Created.IsZero() {
		t.Errorf("Ohne Schlüssel: %+v", got)
	}
	wantCode(t, s.CheckBackup(ctx, target, b.File), "backup_key_missing")
	wantCode(t, s.TestRestore(ctx, target, b.File), "backup_key_missing")
	_, err = s.RestoreBackup(ctx, boss, target, b.File, c.Name)
	wantCode(t, err, "backup_key_missing")
	if _, err := fresh.Import(saved); err != nil {
		t.Fatal(err)
	}
	v, err := s.RestoreBackup(ctx, boss, target, b.File, c.Name)
	if err != nil {
		t.Fatal(err)
	}
	checkGuest(t, filepath.Join(s.dir, v.ID), c, want)
}

func TestCheckFindsDamage(t *testing.T) {
	t.Parallel()
	s, c, _, target := protected(t)
	ctx := t.Context()
	guest(t, s, c)
	b, err := s.Backup(ctx, boss, testID, target)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(target, b.File)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mac := bytes.Index(good, []byte("\n--- ")) + 10
	flip := func(i int) []byte {
		raw := bytes.Clone(good)
		raw[i] ^= 1
		return raw
	}
	for name, raw := range map[string][]byte{
		"Kopf":          flip(mac),
		"Inhalt":        flip(len(good) / 2),
		"Ende":          flip(len(good) - 1),
		"abgeschnitten": good[:len(good)-1],
		"angehängt":     append(bytes.Clone(good), "rest"...),
		"leer":          nil,
	} {
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		t.Log(name)
		wantCode(t, s.CheckBackup(ctx, target, b.File), "backup_invalid")
		wantCode(t, s.TestRestore(ctx, target, b.File), "backup_invalid")
		if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, raw) {
			t.Fatalf("%s: Sicherung nach der Prüfung verändert: %v", name, err)
		}
	}
	// Die Liste liest nur den Anfang: Ein kaputter Kopf fällt schon dort auf,
	// spätere Schäden findet erst die Prüfung.
	if err := os.WriteFile(path, flip(mac), 0600); err != nil {
		t.Fatal(err)
	}
	if got := listed(t, s, target, b.File); got.Problem != "backup_invalid" || got.VM != testID {
		t.Errorf("Eintrag: %+v", got)
	}
	if dirs, _ := os.ReadDir(s.dir); len(dirs) != 1 {
		t.Errorf("Reste: %v", dirs)
	}
}

func TestBackupNeedsKey(t *testing.T) {
	t.Parallel()
	s, c, _, target := protected(t)
	guest(t, s, c)
	if err := os.Remove(s.Crypt.Path); err != nil {
		t.Fatal(err)
	}
	_, err := s.Backup(t.Context(), boss, testID, target)
	wantCode(t, err, "backup_key_missing")
	if got := names(t, target); len(got) != 0 || s.Saving() {
		t.Fatalf("Ohne Schlüssel geschrieben: %v", got)
	}
}

func TestPruneKeepsDamaged(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	target := t.TempDir()
	if err := os.Mkdir(filepath.Join(target, testID), 0700); err != nil {
		t.Fatal(err)
	}
	file := func(day, ext string) string {
		return testID + "/" + testID + "-202601" + day + "-040000.vm.tar.gz" + ext
	}
	all := []string{file("05", ".age"), file("04", ""), file("03", ".age"), file("02", ""), file("01", ".age")}
	for _, f := range all {
		if err := os.WriteFile(filepath.Join(target, f), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Der 4. ist beschädigt: Er zählt nicht als Sicherung und bleibt liegen.
	if err := s.PruneBackups(target, all[0], 2, func(f string) bool { return f == all[1] || f == all[0] }); err != nil {
		t.Fatal(err)
	}
	for i, f := range all {
		if _, err := os.Stat(filepath.Join(target, f)); (err == nil) != (i < 3) {
			t.Errorf("%s: %v", f, err)
		}
	}
}
