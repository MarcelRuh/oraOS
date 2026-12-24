package api

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/apps"
	"oraos/internal/backup"
	"oraos/internal/backupcrypt"
	"oraos/internal/files"
	"oraos/internal/storage"
	"oraos/internal/vmbackup"
	"oraos/internal/vms"
)

func cryptEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	c := &backupcrypt.Service{Store: e.st, Path: filepath.Join(t.TempDir(), backupcrypt.FileName)}
	e.srv.BackupCrypt = c
	e.srv.Apps = &apps.Service{Store: e.st, Run: e.fs, Storage: &storage.Service{Store: e.st, Run: e.fs}, Dir: t.TempDir(), Crypt: c}
	e.srv.AppBackups = &backup.Scheduler{Store: e.st, Apps: e.srv.Apps}
	e.srv.VMs = vms.New(e.fs, e.st, &files.Service{SystemRoot: t.TempDir()}, true)
	e.srv.VMs.Crypt = c
	e.srv.VMBackups = &vmbackup.Scheduler{Store: e.st, VMs: e.srv.VMs}
	e.srv.BackupChecks = &backup.Checker{Store: e.st, Protection: c, Location: e.srv.Apps.Location,
		Sources: []backup.Source{backup.AppSource(e.srv.Apps, e.srv.AppBackups), vmbackup.Source(e.srv.VMs, e.srv.VMBackups)}}
	return e
}

func TestBackupProtectionAPI(t *testing.T) {
	const (
		base   = "/api/v1/backup-protection"
		checks = "/api/v1/backup-checks"
	)
	e := cryptEnv(t)
	routes := []struct{ method, path string }{
		{"GET", base}, {"PUT", base}, {"POST", base + "/key"}, {"POST", base + "/key/show"}, {"POST", base + "/key/import"},
		{"GET", checks}, {"POST", checks}, {"DELETE", checks},
	}
	for _, r := range routes {
		e.call(r.method, r.path, nil, 401, nil)
	}
	e.setup()
	for _, r := range routes {
		if r.method != "GET" {
			e.call(r.method, r.path, map[string]any{}, 403, nil, noCSRF)
		}
	}

	var v backupProtection
	e.call("GET", base, nil, 200, &v)
	if v.Encrypt || v.CheckDays != 7 || v.CheckTime != "04:30" || v.Keys == nil || len(v.Keys) != 0 {
		t.Fatalf("Vorgaben: %+v", v)
	}
	pw := map[string]string{"password": testPassword}
	e.fail("POST", base+"/key/show", pw, 404, "backup_key_missing")
	for _, p := range []string{"/key", "/key/show", "/key/import"} {
		in := map[string]string{"password": "falsches-passwort"}
		if p == "/key/import" {
			in["file"] = "x"
		}
		e.call("POST", base+p, in, 403, nil)
	}

	var key struct{ Key, File, Name string }
	res := e.req("POST", base+"/key", pw)
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != 201 || !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("Schlüssel erstellen: %d %q", res.StatusCode, res.Header.Get("Cache-Control"))
	}
	e.call("POST", base+"/key/show", pw, 200, &key)
	e.call("GET", base, nil, 200, &v)
	if len(v.Keys) != 1 || v.Encrypt || !strings.Contains(key.File, "AGE-SECRET-KEY-1") || !strings.Contains(string(raw), v.Keys[0].Recipient) {
		t.Fatalf("Schlüssel: %+v", v)
	}

	// Ohne bestätigte Aufbewahrung wird nicht verschlüsselt.
	in := map[string]any{"encrypt": true, "key": v.Keys[0].Recipient, "checkDays": 14, "checkTime": "05:00", "checkRestore": true}
	e.fail("PUT", base, in, 409, "backup_key_not_saved")
	in["keySaved"] = true
	e.call("PUT", base, in, 200, &v)
	if !v.Encrypt || !v.CheckRestore || v.CheckDays != 14 || !v.Keys[0].Active {
		t.Fatalf("Gespeichert: %+v", v)
	}
	// Der zweite Browser hat die alten Einstellungen noch vor der Aktivierung gelesen.
	old := backupcrypt.Defaults()
	stale := map[string]any{"encrypt": false, "key": "", "checkDays": 3, "checkTime": old.CheckTime, "checkRestore": false, "expected": old}
	e.fail("PUT", base, stale, 409, "backup_settings_changed")
	var current backupProtection
	e.call("GET", base, nil, 200, &current)
	if current.Settings != v.Settings {
		t.Fatal("Veralteter Prüfplan hat die Verschlüsselung überschrieben")
	}
	in["expected"] = current.Settings
	in["checkDays"] = 3
	e.call("PUT", base, in, 200, &current)
	if !current.Encrypt || current.CheckDays != 3 {
		t.Fatal("Prüfplan mit aktuellem Stand nicht übernommen")
	}
	delete(in, "expected")
	in["checkTime"] = "25:00"
	e.fail("PUT", base, in, 400, "invalid_time")

	// Einlesen auf einem neuen Server.
	var added struct{ Added []string }
	e.fail("POST", base+"/key/import", map[string]string{"password": testPassword, "file": "kein Schlüssel"}, 400, "invalid_backup_key")
	if err := os.Remove(e.srv.BackupCrypt.Path); err != nil {
		t.Fatal(err)
	}
	e.call("POST", base+"/key/import", map[string]string{"password": testPassword, "file": key.File}, 200, &added)
	if len(added.Added) != 1 || added.Added[0] != v.Key {
		t.Fatalf("Eingelesen: %+v", added)
	}

	// Eine unlesbare Schlüsseldatei wird gemeldet, nicht ersetzt.
	if err := os.WriteFile(e.srv.BackupCrypt.Path, []byte("kaputt"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.call("GET", base, nil, 200, &v)
	if v.KeyError == "" || !v.Encrypt {
		t.Fatalf("Unlesbare Schlüsseldatei: %+v", v)
	}
	e.fail("POST", base+"/key", pw, 503, "backup_key_unavailable")

	// Der geheime Teil steht weder im Protokoll noch in den Einstellungen.
	log, err := e.st.AuditList(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	actions := ""
	for _, l := range log {
		actions += l.Action + "/" + l.Event + " "
		if strings.Contains(string(l.Detail), "SECRET-KEY") {
			t.Fatal("geheimer Schlüssel im Protokoll")
		}
	}
	for _, want := range []string{"backup.key/created", "backup.key/shown", "backup.key/imported", "backup.protection/saved"} {
		if !strings.Contains(actions, want) {
			t.Errorf("Protokoll ohne %s: %s", want, actions)
		}
	}
	if set, _, _ := e.st.Setting(t.Context(), "backup.protection"); strings.Contains(set, "SECRET") {
		t.Fatal("geheimer Schlüssel in den Einstellungen")
	}

	// Prüfungen.
	var view backup.CheckView
	e.call("GET", checks, nil, 200, &view)
	if view.Running || view.Checks == nil {
		t.Fatalf("Prüfungen: %+v", view)
	}
	e.fail("DELETE", checks, nil, 409, "check_not_running")
	e.fail("POST", checks, map[string]string{"mode": "loeschen"}, 400, "invalid_input")
	e.fail("POST", checks, map[string]string{"mode": "check", "kind": "app", "file": "../x"}, 400, "invalid_target")
}

func TestSystemRestoreDryRun(t *testing.T) {
	e := cryptEnv(t)
	e.setup()
	if _, err := e.srv.BackupCrypt.Create(); err != nil {
		t.Fatal(err)
	}
	res := e.req("POST", "/api/v1/system/backup", map[string]string{"passphrase": "lange-geheime-phrase"})
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("Export: %d %s", res.StatusCode, data)
	}
	restore := func(pass, dry string) (int, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("passphrase", pass)
		fw, _ := mw.CreateFormFile("file", "sicherung.oraosbak")
		_, _ = fw.Write(data)
		_ = mw.WriteField("dryRun", dry) // nach der Datei: gilt trotzdem
		_ = mw.Close()
		r := e.req("POST", "/api/v1/system/restore", buf.String(), hdr("Content-Type", mw.FormDataContentType()))
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	if code, body := restore("lange-geheime-phrase", "true"); code != http.StatusOK || !strings.Contains(body, `"hostname"`) {
		t.Fatalf("Probelauf: %d %s", code, body)
	}
	if code, _ := restore("falsche-phrase-123", "true"); code != 400 {
		t.Fatalf("falsches Passwort: %d", code)
	}
	for _, dry := range []string{"", "ja", "true "} {
		if code, _ := restore("lange-geheime-phrase", dry); code != 400 {
			t.Fatalf("dryRun=%q: %d", dry, code)
		}
	}
	if m, _ := filepath.Glob(filepath.Join(e.srv.Backups.DataDir, "*restore*")); len(m) != 0 {
		t.Fatalf("Probelauf hinterlässt %v", m)
	}
}
