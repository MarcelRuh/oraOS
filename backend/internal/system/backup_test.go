package system

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"oraos/internal/backupcrypt"
	"oraos/internal/store"
)

const exportPass = "sicherung-123"

func names(t *testing.T, dir string) []string {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range list {
		if !strings.HasPrefix(e.Name(), store.FileName) {
			out = append(out, e.Name())
		}
	}
	return out
}

func recipients(t *testing.T, dir string) []string {
	t.Helper()
	keys, err := (&backupcrypt.Service{Path: filepath.Join(dir, backupcrypt.FileName)}).Keys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, k := range keys {
		out = append(out, k.Recipient)
	}
	return out
}

// Der Export nimmt den Schlüssel der App- und VM-Sicherungen mit; auf einem
// frischen Gerät sind sie damit wieder lesbar.
func TestExportCarriesBackupKey(t *testing.T) {
	s, _, admin, dir := newService(t)
	ctx := t.Context()
	b := &Backups{S: s, DataDir: dir, Restart: func() { t.Error("Neustart beim Probelauf") }}

	plain, _, err := b.Create(ctx, admin, exportPass)
	if err != nil {
		t.Fatal(err)
	}
	if man, err := b.Verify(ctx, admin, plain, exportPass); err != nil || man.BackupKey {
		t.Fatalf("Export ohne Schlüssel: %+v, %v", man, err)
	}
	mine, err := (&backupcrypt.Service{Path: filepath.Join(dir, backupcrypt.FileName)}).Create()
	if err != nil {
		t.Fatal(err)
	}
	data, _, err := b.Create(ctx, admin, exportPass)
	if err != nil {
		t.Fatal(err)
	}
	before := names(t, dir)

	// Der Probelauf prüft alles und lässt nichts zurück.
	man, err := b.Verify(ctx, admin, data, exportPass)
	if err != nil || !man.BackupKey || man.Version != "0.1.0" {
		t.Fatalf("Probelauf = %+v, %v", man, err)
	}
	if _, err := b.Verify(ctx, admin, data, "falsch-falsch"); status(err) != 400 {
		t.Fatalf("falsches Passwort: %v", err)
	}
	for _, at := range []int{0, 10, headerLen + 5, len(data) - 1} {
		broken := slices.Clone(data)
		broken[at] ^= 1
		if _, err := b.Verify(ctx, admin, broken, exportPass); status(err) != 400 {
			t.Fatalf("Byte %d verändert: %v", at, err)
		}
	}
	if _, err := b.Verify(ctx, admin, data[:len(data)-20], exportPass); status(err) != 400 {
		t.Fatalf("abgeschnitten: %v", err)
	}
	user := admin
	user.Admin = false
	if _, err := b.Verify(ctx, user, data, exportPass); status(err) != 403 {
		t.Fatalf("ohne Rechte: %v", err)
	}
	if after := names(t, dir); !slices.Equal(before, after) {
		t.Fatalf("Ordner vorher %v, nachher %v", before, after)
	}

	// Frisches Gerät mit eigenem Schlüssel: Beide sind danach vorhanden.
	b.Restart = nil
	fresh := t.TempDir()
	own, err := (&backupcrypt.Service{Path: filepath.Join(fresh, backupcrypt.FileName)}).Create()
	if err != nil {
		t.Fatal(err)
	}
	b.DataDir = fresh
	if _, err := b.Restore(ctx, admin, data, exportPass); err != nil {
		t.Fatal(err)
	}
	if ok, err := ApplyPendingRestore(fresh); err != nil || !ok {
		t.Fatalf("übernommen %v, %v", ok, err)
	}
	if got := recipients(t, fresh); len(got) != 2 || !slices.Contains(got, own) || !slices.Contains(got, mine) {
		t.Fatalf("Schlüssel = %v", got)
	}
	if fi, err := os.Stat(filepath.Join(fresh, backupcrypt.FileName)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("Rechte: %v, %v", fi, err)
	}

	// Ein alter Export ohne Schlüssel nimmt dem Gerät keinen weg.
	if _, err := b.Restore(ctx, admin, plain, exportPass); err != nil {
		t.Fatal(err)
	}
	if ok, err := ApplyPendingRestore(fresh); err != nil || !ok {
		t.Fatalf("übernommen %v, %v", ok, err)
	}
	if got := recipients(t, fresh); len(got) != 2 {
		t.Fatalf("Schlüssel = %v", got)
	}

	// Eine unlesbare Schlüsseldatei verhindert die Übernahme nicht und wird
	// nur beiseitegelegt.
	broken := t.TempDir()
	write(t, broken, backupcrypt.FileName, "kaputt")
	b.DataDir = broken
	if _, err := b.Restore(ctx, admin, data, exportPass); err != nil {
		t.Fatal(err)
	}
	if ok, err := ApplyPendingRestore(broken); err != nil || !ok {
		t.Fatalf("übernommen %v, %v", ok, err)
	}
	if got := recipients(t, broken); !slices.Equal(got, []string{mine}) {
		t.Fatalf("Schlüssel = %v", got)
	}
	if olds, _ := filepath.Glob(filepath.Join(broken, "before-restore-*", backupcrypt.FileName)); len(olds) != 1 {
		t.Fatalf("alte Datei: %v", olds)
	}
}

func TestExportNeedsReadableKey(t *testing.T) {
	s, _, admin, dir := newService(t)
	write(t, dir, backupcrypt.FileName, "kaputt")
	b := &Backups{S: s, DataDir: dir}
	if _, _, err := b.Create(t.Context(), admin, exportPass); status(err) != 409 {
		t.Fatalf("Export trotz unlesbarem Schlüssel: %v", err)
	}
	if got := names(t, dir); !slices.Equal(got, []string{backupcrypt.FileName}) {
		t.Fatalf("Reste: %v", got)
	}
}

func TestRestorePausesSync(t *testing.T) {
	s, _, _, _ := newService(t)
	ctx := t.Context()
	if e := s.Store.SetSetting(ctx, "files.sync", `{"Plan":{"daily":true},"Others":[{"Plan":{"onConnect":true}},{"Plan":{"daily":false}}]}`); e != nil {
		t.Fatal(e)
	}
	copy := filepath.Join(t.TempDir(), store.FileName)
	if _, e := s.Store.DB().ExecContext(ctx, "VACUUM INTO ?", copy); e != nil {
		t.Fatal(e)
	}
	if e := prepareRestoreDB(ctx, copy); e != nil {
		t.Fatal(e)
	}
	st, e := store.Open(ctx, filepath.Dir(copy), nil)
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	v, _, e := st.Setting(ctx, "files.sync")
	if e != nil || strings.Count(v, `"held":true`) != 3 || !strings.Contains(v, `"onConnect":true`) {
		t.Fatal(v, e)
	}
}

func TestRecoverSyncIndex(t *testing.T) {
	s, _, admin, dir := newService(t)
	ctx := t.Context()
	db, e := s.Store.SyncHistory(ctx)
	if e != nil {
		t.Fatal(e)
	}
	id := "20260101010101.000000000-ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if _, e = db.ExecContext(ctx, "INSERT INTO trash(id,record,expires) VALUES(?,?,?)", id, `{"id":"`+id+`","action":"version","expires":"2025-01-01T00:00:00Z"}`, "2025"); e != nil {
		t.Fatal(e)
	}
	b := &Backups{S: s, DataDir: dir}
	data, _, e := b.Create(ctx, admin, exportPass)
	if e != nil {
		t.Fatal(e)
	}
	man, e := b.Verify(ctx, admin, data, exportPass)
	if e != nil || man.SyncEntries != 1 || man.SyncTruncated {
		t.Fatal(man, e)
	}
	if _, ok, e := s.Store.Setting(ctx, "files.sync.recovery"); e != nil || ok {
		t.Fatal("modified original database")
	}
	root := t.TempDir()
	copy := filepath.Join(root, store.FileName)
	if _, e = s.Store.DB().ExecContext(ctx, "VACUUM INTO ?", copy); e != nil {
		t.Fatal(e)
	}
	if n, truncated, err := s.Store.AddSyncIndex(ctx, copy, maxEntrySize); err != nil || n != 1 || truncated {
		t.Fatal(n, truncated, err)
	}
	st, e := store.Open(ctx, root, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	restored, e := st.SyncHistory(ctx)
	if e != nil {
		t.Fatal(e)
	}
	var expires, record string
	if e = restored.QueryRowContext(ctx, "SELECT expires,record FROM trash WHERE id=?", id).Scan(&expires, &record); e != nil || !strings.HasPrefix(expires, "9999-") || !strings.Contains(record, expires) {
		t.Fatal(expires, record, e)
	}
	if _, ok, e := st.Setting(ctx, "files.sync.recovery"); e != nil || ok {
		t.Fatal("did not consume marker")
	}
}

func TestRecoveryPoolIDs(t *testing.T) {
	got := poolIDs([]byte(`{"output_version":{},"pools":{"tank":{"pool_guid":18446744073709551615},"missing":{"guid":"0"},"bad":{"guid":"foo"}}}`))
	if len(got) != 1 || got["tank"] != "18446744073709551615" {
		t.Fatal(got)
	}
}
