package system

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/backupcrypt"
	"oraos/internal/store"
)

func TestRestoreResumesAfterDatabaseReplacement(t *testing.T) {
	s, _, admin, dir := newService(t)
	ctx := t.Context()
	b := &Backups{S: s, DataDir: dir}
	if err := s.Store.SetSetting(ctx, "test.restore", "Export"); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "apps/music/compose.yaml", "Export")
	data, _, err := b.Create(ctx, admin, exportPass)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SetSetting(ctx, "test.restore", "Original"); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "apps/music/compose.yaml", "Original")
	write(t, dir, "apps/music/.env", "Original")
	if _, err := b.Restore(ctx, admin, data, exportPass); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Restore(ctx, admin, data, exportPass); status(err) != 409 {
		t.Fatalf("zweiter Auftrag: %v", err)
	}
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, RestoreDir)
	names, err := restoreFiles(src, dir)
	if err != nil {
		t.Fatal(err)
	}
	old, err := savePrevious(src, dir, names)
	if err != nil {
		t.Fatal(err)
	}
	// Simulierter Prozessabbruch nach Austausch der DB, vor den App-Dateien.
	for _, name := range names {
		if err := installRestoreFile(src, filepath.Join(src, name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		if name == store.FileName {
			break
		}
	}
	if ok, err := ApplyPendingRestore(dir); err != nil || !ok {
		t.Fatalf("Wiederanlauf: %v, %v", ok, err)
	}
	if ok, err := ApplyPendingRestore(dir); err != nil || ok {
		t.Fatalf("erneute Übernahme: %v, %v", ok, err)
	}
	olds, _ := filepath.Glob(filepath.Join(dir, "before-restore-*"))
	if len(olds) != 1 {
		t.Fatalf("Rückfallstände: %v", olds)
	}
	for path, want := range map[string]string{old: "Original", dir: "Export"} {
		st, err := store.Open(ctx, path, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := st.Setting(ctx, "test.restore")
		if err != nil || got != want {
			t.Fatalf("Datenbank %s: %q, %v", path, got, err)
		}
		if path == dir {
			s.Store = st
			if v, _, err := st.Setting(ctx, SettingResync); err != nil || v != `["anna"]` {
				t.Fatalf("Kontenabgleich ohne AfterRestore: %q, %v", v, err)
			}
		} else if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		app, err := os.ReadFile(filepath.Join(path, "apps/music/compose.yaml"))
		if err != nil || string(app) != want {
			t.Fatalf("App %s: %q, %v", path, app, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "apps/music/.env")); !os.IsNotExist(err) {
		t.Fatalf("alte .env vorhanden: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(old, "apps/music/.env")); err != nil || string(raw) != "Original" {
		t.Fatal("alte .env verloren")
	}
}

func TestRestoreRechecksPendingFiles(t *testing.T) {
	s, _, admin, dir := newService(t)
	b := &Backups{S: s, DataDir: dir}
	write(t, dir, "apps/music/.env", "Export")
	data, _, err := b.Create(t.Context(), admin, exportPass)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{store.FileName, "apps/music/.env", ".sha256"} {
		t.Run(name, func(t *testing.T) {
			fresh := t.TempDir()
			b := &Backups{S: s, DataDir: fresh}
			write(t, fresh, store.FileName, "Original")
			if _, err := b.Restore(t.Context(), admin, data, exportPass); err != nil {
				t.Fatal(err)
			}
			src := filepath.Join(fresh, RestoreDir)
			if name == "apps/music/.env" {
				if err := os.Remove(filepath.Join(src, name)); err != nil {
					t.Fatal(err)
				}
			} else {
				write(t, src, name, "defekt")
			}
			if ok, err := ApplyPendingRestore(fresh); ok || err == nil {
				t.Fatal("beschädigten Auftrag übernommen")
			}
			if got, err := os.ReadFile(filepath.Join(fresh, store.FileName)); err != nil || string(got) != "Original" {
				t.Fatal("Original verändert")
			}
		})
	}
}

func TestRestoreRejectsIncompleteState(t *testing.T) {
	for _, name := range []string{"Datenbank fehlt", "Rückfallstand fehlt", "App-Pfad blockiert", "Verweis auf anderes Verzeichnis"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, RestoreDir)
			write(t, dir, store.FileName, "Original")
			write(t, dir, store.FileName+"-wal", "WAL")
			write(t, src, "manifest.json", "{}")
			if name != "Datenbank fehlt" {
				write(t, src, store.FileName, "Export")
			}
			switch name {
			case "Rückfallstand fehlt":
				write(t, src, ".previous", "before-restore-missing")
			case "App-Pfad blockiert":
				write(t, src, "apps/music/compose.yaml", "Export")
				if err := os.MkdirAll(filepath.Join(dir, "apps/music/compose.yaml"), 0700); err != nil {
					t.Fatal(err)
				}
			case "Verweis auf anderes Verzeichnis":
				write(t, src, "apps/music/compose.yaml", "Export")
				if err := os.Symlink(t.TempDir(), filepath.Join(dir, "apps")); err != nil {
					t.Fatal(err)
				}
			}
			if ok, err := ApplyPendingRestore(dir); ok || err == nil {
				t.Fatalf("trotz Fehler übernommen: %v, %v", ok, err)
			}
			for file, want := range map[string]string{store.FileName: "Original", store.FileName + "-wal": "WAL"} {
				if data, err := os.ReadFile(filepath.Join(dir, file)); err != nil || string(data) != want {
					t.Fatalf("%s verändert", file)
				}
			}
		})
	}
}

func TestRestoreBusyWhileStaging(t *testing.T) {
	s, _, admin, dir := newService(t)
	calls := 0
	b := &Backups{S: s, DataDir: dir, Busy: func(context.Context) string {
		calls++
		if calls > 1 {
			return "Sicherung läuft."
		}
		return ""
	}}
	data, _, err := b.Create(t.Context(), admin, exportPass)
	if err != nil {
		t.Fatal(err)
	}
	before := names(t, dir)
	if _, err := b.Restore(t.Context(), admin, data, exportPass); status(err) != 409 {
		t.Fatalf("trotz laufendem Auftrag: %v", err)
	}
	if calls != 2 || len(names(t, dir)) != len(before) {
		t.Fatal("Prüfung oder Aufräumen fehlgeschlagen")
	}
}

func TestExportRejectsMissingContent(t *testing.T) {
	s, _, admin, _ := newService(t)
	for _, path := range []string{"secret.key", "apps/music/.env", "apps/music/compose.yaml"} {
		t.Run(path, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, path, strings.Repeat("x", maxAppFile+1))
			b := &Backups{S: s, DataDir: dir}
			if data, _, err := b.Create(t.Context(), admin, exportPass); status(err) != 409 || len(data) > 0 {
				t.Fatalf("unvollständiger Export: %v", err)
			}
		})
	}
}

func TestRestoreMergeFailurePreservesLiveKeys(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, RestoreDir)
	write(t, src, "manifest.json", "{}")
	write(t, src, store.FileName, "Export")
	want, err := (&backupcrypt.Service{Path: filepath.Join(dir, backupcrypt.FileName)}).Create()
	if err != nil {
		t.Fatal(err)
	}
	write(t, src, backupcrypt.FileName, "defekt")
	if ok, err := ApplyPendingRestore(dir); ok || err == nil {
		t.Fatalf("defekter Schlüssel: %v", err)
	}
	if got := recipients(t, dir); len(got) != 1 || got[0] != want {
		t.Fatal("lokaler Schlüssel verloren")
	}
}

func TestRestoreRejectsFutureSchema(t *testing.T) {
	s, _, _, dir := newService(t)
	ctx := t.Context()
	copyPath := filepath.Join(dir, "future.db")
	if _, err := s.Store.DB().ExecContext(ctx, "VACUUM INTO ?", copyPath); err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenFile(ctx, copyPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(ctx, "INSERT INTO schema_migrations VALUES(99999,'future',0)"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := prepareRestoreDB(ctx, copyPath); err == nil || !strings.Contains(err.Error(), "Schemaversion") {
		t.Fatalf("zukünftiges Schema: %v", err)
	}
}

func TestRestoreRejectsDatabaseWithoutEnabledAdmin(t *testing.T) {
	s, _, _, dir := newService(t)
	copyPath := filepath.Join(dir, "disabled.db")
	if _, err := s.Store.DB().ExecContext(t.Context(), "VACUUM INTO ?", copyPath); err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenFile(t.Context(), copyPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(t.Context(), "UPDATE users SET disabled=1"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := prepareRestoreDB(t.Context(), copyPath); err == nil {
		t.Fatal("Datenbank ohne aktive Administration angenommen")
	}
}

func TestUnpackChecksGzipTrailer(t *testing.T) {
	s, _, admin, dir := newService(t)
	b := &Backups{S: s, DataDir: dir}
	data, _, err := b.Create(t.Context(), admin, exportPass)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := open(exportPass, data)
	if err != nil {
		t.Fatal(err)
	}
	plain[len(plain)-1] ^= 1
	if _, _, err := unpack(plain); err == nil {
		t.Fatal("beschädigtes gzip-Ende angenommen")
	}
}
