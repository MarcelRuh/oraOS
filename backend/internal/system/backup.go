package system

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"oraos/internal/backupcrypt"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Sicherungsformat (alle Zahlen Big Endian):
//
//	"ORAOSBK1" | salt[16] | argon2 time u32 | memory KiB u32 | threads u8 | nonce[12] | AES-256-GCM(tar.gz)
//
// Der Kopf ist als zusätzliche Daten (AAD) in die Verschlüsselung
// eingebunden. Inhalt des tar.gz: manifest.json, oraos.db (konsistente
// Kopie per VACUUM INTO), secret.key, backup.key (Schlüssel der App- und
// VM-Sicherungen, falls vorhanden) und je App die Projektdateien aus appFiles (Compose-Datei, .env, die Originale aus dem Editor und die
// Änderungen aus dem Formular).
const (
	backupMagic   = "ORAOSBK1"
	headerLen     = 8 + 16 + 4 + 4 + 1 + 12
	backupFormat  = 1
	MaxBackupSize = 64 << 20
	maxEntrySize  = 48 << 20
	maxAppFile    = 1 << 20

	// RestoreDir liegt in DataDir; orad übernimmt ihn beim nächsten Start.
	RestoreDir = "restore"
	// SettingResync = accounts.SettingResync (ohne Paketabhängigkeit).
	SettingResync = "accounts.resync"
)

// Argon2id-Parameter für Sicherungen (wie bei Passwörtern).
var backupKDF = struct {
	time, mem uint32
	threads   uint8
}{3, 64 * 1024, 2}

// Manifest beschreibt eine Sicherung.
type Manifest struct {
	Format    int       `json:"format"`
	Version   string    `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
	Hostname  string    `json:"hostname"`
	Apps      []string  `json:"apps,omitempty"`
	// BackupKey: Die Schlüssel der App- und VM-Sicherungen sind enthalten.
	BackupKey     bool              `json:"backupKey,omitempty"`
	Pools         map[string]string `json:"pools,omitempty"`
	SyncEntries   int               `json:"syncEntries,omitempty"`
	SyncTruncated bool              `json:"syncTruncated,omitempty"`
}

// Backups erzeugt und prüft Sicherungen der oraOS-Einstellungen.
type Backups struct {
	S       *Service
	DataDir string
	Busy    func(context.Context) string
	// Restart startet orad nach einer Wiederherstellung neu (nil = nicht).
	Restart func()
}

var appIDRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)

// appFiles sind die Projektdateien einer App in DataDir/apps/<id>/, die in
// die Sicherung kommen (Namen wie im Paket apps). Ältere Sicherungen
// enthalten nur compose.yaml und .env.
var appFiles = []string{"compose.yaml", ".env", ".oraos-original.yaml", ".oraos-original.env", ".oraos-changes.json"}

func (b *Backups) appsDir() string { return filepath.Join(b.DataDir, "apps") }

// ErrBadBackup heißt: falsches Passwort oder beschädigte Datei.
var ErrBadBackup = errors.New("sicherung ungültig")

func badBackup() *svc.Error {
	return &svc.Error{Code: "bad_backup", Status: 400, Err: ErrBadBackup,
		Message: "Das Passwort passt nicht oder die Datei ist keine gültige oraOS-Sicherung."}
}

// Create erzeugt eine verschlüsselte Sicherung.
func (b *Backups) Create(ctx context.Context, a plans.Actor, passphrase string) ([]byte, string, error) {
	if !a.Admin {
		return nil, "", svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if len([]rune(passphrase)) < 8 {
		return nil, "", svc.Bad("weak_passphrase", "Das Passwort für die Sicherung muss mindestens 8 Zeichen haben.")
	}
	tmp, err := os.MkdirTemp(b.DataDir, ".backup-")
	if err != nil {
		return nil, "", svc.Internal("", err)
	}
	defer os.RemoveAll(tmp)
	dbCopy := filepath.Join(tmp, store.FileName)
	if _, err := b.S.Store.DB().ExecContext(ctx, "VACUUM INTO ?", dbCopy); err != nil {
		return nil, "", svc.Internal("Die Datenbank konnte nicht gesichert werden.", err)
	}
	now := time.Now().UTC()
	man := Manifest{Format: backupFormat, Version: b.S.Version, CreatedAt: now, Hostname: b.S.Hostname(ctx), Pools: PoolIDs(ctx, b.S.Run)}

	man.SyncEntries, man.SyncTruncated, err = b.S.Store.AddSyncIndex(ctx, dbCopy, maxEntrySize)
	if err != nil {
		return nil, "", svc.Internal("Der Index der Dateiversionen konnte nicht gesichert werden.", err)
	}
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	tw := tar.NewWriter(gz)
	add := func(name string, data []byte) error {
		hdr := &tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), ModTime: now, Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	files := map[string][]byte{}
	db, err := os.ReadFile(dbCopy)
	if err != nil {
		return nil, "", svc.Internal("", err)
	}
	files[store.FileName] = db
	for _, key := range []string{"secret.key", backupcrypt.FileName} {
		data, err := backupEntry(filepath.Join(b.DataDir, key), backupcrypt.MaxKeyFile)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || (key == "secret.key" && len(data) != 32) || (key == backupcrypt.FileName && !backupcrypt.Valid(data)) {
			return nil, "", svc.Conflict("backup_key_unavailable",
				"Eine Schlüsseldatei ist nicht lesbar oder ungültig. Deshalb wurde keine Sicherung erstellt.")
		}
		files[key] = data
	}
	_, man.BackupKey = files[backupcrypt.FileName]
	if fi, err := os.Lstat(b.appsDir()); err == nil && !fi.IsDir() {
		return nil, "", svc.Conflict("backup_app_incomplete", "Der Ordner der App-Einstellungen ist kein reguläres Verzeichnis.")
	}
	entries, err := os.ReadDir(b.appsDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, "", svc.Internal("Die App-Einstellungen konnten nicht gelesen werden.", err)
	}
	for _, e := range entries {
		if !appIDRe.MatchString(e.Name()) {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			return nil, "", svc.Conflict("backup_app_incomplete", "Ein App-Verzeichnis ist ein symbolischer Link.")
		}
		if !e.IsDir() {
			continue
		}
		found := false
		for _, fn := range appFiles {
			data, err := backupEntry(filepath.Join(b.appsDir(), e.Name(), fn), maxAppFile)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, "", svc.Conflict("backup_app_incomplete", "Die App-Datei "+e.Name()+"/"+fn+" ist nicht lesbar oder zu groß. Die Sicherung wurde abgebrochen.")
			}
			files["apps/"+e.Name()+"/"+fn] = data
			found = true
		}
		if found {
			man.Apps = append(man.Apps, e.Name())
		}
	}
	mj, _ := json.MarshalIndent(man, "", "  ")
	if err := add("manifest.json", mj); err != nil {
		return nil, "", svc.Internal("", err)
	}
	for _, name := range sortedKeys(files) {
		if err := add(name, files[name]); err != nil {
			return nil, "", svc.Internal("", err)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, "", svc.Internal("", err)
	}
	if err := gz.Close(); err != nil {
		return nil, "", svc.Internal("", err)
	}
	if raw.Len() > MaxBackupSize-headerLen-16 {
		return nil, "", svc.Internal("Die Sicherung ist zu groß.", fmt.Errorf("%d bytes", raw.Len()))
	}
	out, err := seal(passphrase, raw.Bytes())
	if err != nil {
		return nil, "", svc.Internal("", err)
	}
	if err := verifyExport(ctx, passphrase, out, files, dbCopy); err != nil {
		return nil, "", svc.Internal("Die Sicherung konnte nach dem Erstellen nicht geprüft werden. Bitte noch einmal versuchen.", err)
	}
	_ = svc.Audit(ctx, b.S.Store, b.S.log(), a, "system.backup", "done", map[string]any{"bytes": len(out), "apps": len(man.Apps)})
	name := "oraos-backup-" + now.Format("2006-01-02") + ".oraosbak"
	return out, name, nil
}

// verifyExport öffnet die fertige Sicherung noch einmal wie bei einer
// Wiederherstellung und vergleicht den Inhalt.
func verifyExport(ctx context.Context, passphrase string, out []byte, want map[string][]byte, dbCopy string) error {
	plain, err := open(passphrase, out)
	if err != nil {
		return err
	}
	_, got, err := unpack(plain)
	if err != nil {
		return err
	}
	delete(got, "manifest.json")
	if !maps.EqualFunc(got, want, bytes.Equal) {
		return errors.New("inhalt weicht ab")
	}
	return prepareRestoreDB(ctx, dbCopy)
}

// Fehlen darf eine optionale Datei. Eine vorhandene darf beim Export
// nicht stillschweigend entfallen, weil sie beim Einspielen entfernt würde.
func backupEntry(path string, limit int64) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > limit {
		return nil, ErrBadBackup
	}
	data, err := os.ReadFile(path)
	if err != nil || int64(len(data)) != fi.Size() {
		return nil, ErrBadBackup
	}
	return data, nil
}

func sortedKeys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func deriveKey(pass string, salt []byte, t, m uint32, p uint8) []byte {
	return argon2.IDKey([]byte(pass), salt, t, m, p, 32)
}

func seal(pass string, plain []byte) ([]byte, error) {
	hdr := make([]byte, headerLen)
	copy(hdr, backupMagic)
	salt, nonce := hdr[8:24], hdr[headerLen-12:]
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint32(hdr[24:28], backupKDF.time)
	binary.BigEndian.PutUint32(hdr[28:32], backupKDF.mem)
	hdr[32] = backupKDF.threads
	gcm, err := newGCM(deriveKey(pass, salt, backupKDF.time, backupKDF.mem, backupKDF.threads))
	if err != nil {
		return nil, err
	}
	return gcm.Seal(hdr, nonce, plain, hdr), nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

// open entschlüsselt eine Sicherung. Unsinnige KDF-Parameter werden
// abgelehnt, damit eine präparierte Datei den Server nicht lahmlegt.
func open(pass string, data []byte) ([]byte, error) {
	if len(data) < headerLen+16 || string(data[:8]) != backupMagic {
		return nil, ErrBadBackup
	}
	hdr := data[:headerLen]
	t := binary.BigEndian.Uint32(hdr[24:28])
	m := binary.BigEndian.Uint32(hdr[28:32])
	p := hdr[32]
	if t < 1 || t > 10 || m < 8*1024 || m > 256*1024 || p < 1 || p > 8 {
		return nil, ErrBadBackup
	}
	gcm, err := newGCM(deriveKey(pass, hdr[8:24], t, m, p))
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, hdr[headerLen-12:], data[headerLen:], hdr)
	if err != nil {
		return nil, ErrBadBackup
	}
	return plain, nil
}

// unpack liest das tar.gz mit strengen Grenzen und erlaubten Namen.
func unpack(plain []byte) (Manifest, map[string][]byte, error) {
	var man Manifest
	gz, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return man, nil, ErrBadBackup
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	files := map[string][]byte{}
	total := int64(0)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || hdr.Typeflag != tar.TypeReg || !allowedEntry(hdr.Name) || hdr.Size > maxEntrySize {
			return man, nil, ErrBadBackup
		}
		if _, dup := files[hdr.Name]; dup {
			return man, nil, ErrBadBackup
		}
		total += hdr.Size
		if total > 4*MaxBackupSize {
			return man, nil, ErrBadBackup
		}
		data, err := io.ReadAll(io.LimitReader(tr, hdr.Size+1))
		if err != nil || int64(len(data)) != hdr.Size {
			return man, nil, ErrBadBackup
		}
		files[hdr.Name] = data
	}
	// tar kann bereits vor dem gzip-Prüfwert enden. Auch diesen prüfen.
	if n, err := io.Copy(io.Discard, io.LimitReader(gz, 1)); n != 0 || err != nil {
		return man, nil, ErrBadBackup
	}
	mj, ok := files["manifest.json"]
	if !ok || json.Unmarshal(mj, &man) != nil || man.Format != backupFormat {
		return man, nil, ErrBadBackup
	}
	if len(man.Pools) > 128 {
		return man, nil, ErrBadBackup
	}
	for name, id := range man.Pools {
		if len(name) > 255 || !validPoolID(id) {
			return man, nil, ErrBadBackup
		}
	}
	if _, ok := files[store.FileName]; !ok {
		return man, nil, ErrBadBackup
	}
	if k, ok := files["secret.key"]; ok && len(k) != 32 {
		return man, nil, ErrBadBackup
	}
	k, ok := files[backupcrypt.FileName]
	if ok && !backupcrypt.Valid(k) {
		return man, nil, ErrBadBackup
	}
	man.BackupKey = ok
	return man, files, nil
}

func allowedEntry(name string) bool {
	switch name {
	case "manifest.json", store.FileName, "secret.key", backupcrypt.FileName:
		return true
	}
	if path.Clean(name) != name {
		return false
	}
	parts := strings.Split(name, "/")
	return len(parts) == 3 && parts[0] == "apps" && appIDRe.MatchString(parts[1]) && slices.Contains(appFiles, parts[2])
}

// Verify ist der Probelauf: Er prüft Passwort, Archiv und Datenbank wie bei
// einer Wiederherstellung, ändert aber nichts.
func (b *Backups) Verify(ctx context.Context, a plans.Actor, data []byte, passphrase string) (Manifest, error) {
	man, stage, err := b.stage(ctx, a, data, passphrase)
	if err != nil {
		return Manifest{}, err
	}
	if err := os.RemoveAll(stage); err != nil {
		return Manifest{}, svc.Internal("", err)
	}
	_ = svc.Audit(ctx, b.S.Store, b.S.log(), a, "system.restore", "verified",
		map[string]any{"version": man.Version, "createdAt": man.CreatedAt, "apps": len(man.Apps)})
	return man, nil
}

// Restore prüft eine Sicherung und legt sie für den nächsten Start bereit.
func (b *Backups) Restore(ctx context.Context, a plans.Actor, data []byte, passphrase string) (Manifest, error) {
	if !a.Admin {
		return Manifest{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	final := filepath.Join(b.DataDir, RestoreDir)
	ready := func() error {
		if _, err := os.Lstat(final); err == nil {
			return svc.Conflict("restore_pending", "Eine Wiederherstellung wartet bereits auf den Neustart.")
		} else if !errors.Is(err, fs.ErrNotExist) {
			return svc.Internal("", err)
		}
		if b.Busy != nil {
			if why := b.Busy(ctx); why != "" {
				return svc.Conflict("restore_busy", why+" Warte vor der Wiederherstellung, bis der Vorgang abgeschlossen ist.")
			}
		}
		return ctx.Err()
	}
	if err := ready(); err != nil {
		return Manifest{}, err
	}
	man, stage, err := b.stage(ctx, a, data, passphrase)
	if err != nil {
		return Manifest{}, err
	}
	defer os.RemoveAll(stage)
	if err := mergeRestoreKeys(stage, b.DataDir); err != nil {
		return Manifest{}, svc.Conflict("restore_keys", "Die Sicherungsschlüssel konnten nicht zusammengeführt werden. Die Wiederherstellung wurde abgebrochen.")
	}
	sum, err := restoreDigest(stage)
	if err != nil {
		return Manifest{}, svc.Internal("", err)
	}
	if err := os.WriteFile(filepath.Join(stage, ".sha256"), sum, 0o600); err != nil {
		return Manifest{}, svc.Internal("", err)
	}
	if err := syncRestoreTree(stage); err != nil {
		return Manifest{}, svc.Internal("", err)
	}
	if err := ready(); err != nil {
		return Manifest{}, err
	}
	// Ein bereits bereitgelegter, nicht leerer Ordner darf niemals ersetzt werden.
	if err := os.Rename(stage, final); err != nil {
		if conflict := ready(); conflict != nil {
			return Manifest{}, conflict
		}
		return Manifest{}, svc.Internal("", err)
	}
	if err := syncRestorePath(b.DataDir); err != nil {
		return Manifest{}, svc.Internal("Die Sicherung liegt bereit, konnte aber nicht dauerhaft gespeichert werden.", err)
	}
	_ = svc.Audit(ctx, b.S.Store, b.S.log(), a, "system.restore", "staged",
		map[string]any{"version": man.Version, "createdAt": man.CreatedAt, "apps": len(man.Apps)})
	if b.Restart != nil {
		go func() {
			time.Sleep(2 * time.Second)
			b.Restart()
		}()
	}
	return man, nil
}

// stage entpackt und prüft eine Sicherung in einem eigenen Ordner (nur für
// root lesbar) und gibt ihn zurück; der Aufrufer räumt ihn weg.
func (b *Backups) stage(ctx context.Context, a plans.Actor, data []byte, passphrase string) (_ Manifest, _ string, err error) {
	if !a.Admin {
		return Manifest{}, "", svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if len(data) > MaxBackupSize {
		return Manifest{}, "", svc.Bad("too_large", "Die Datei ist zu groß für eine oraOS-Sicherung.")
	}
	plain, err := open(passphrase, data)
	if err != nil {
		return Manifest{}, "", badBackup()
	}
	man, files, err := unpack(plain)
	if err != nil {
		return Manifest{}, "", badBackup()
	}
	stage, err := os.MkdirTemp(b.DataDir, ".restore-")
	if err != nil {
		return Manifest{}, "", svc.Internal("", err)
	}
	defer func() {
		if err != nil {
			os.RemoveAll(stage)
		}
	}()
	for name, content := range files {
		p := filepath.Join(stage, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return Manifest{}, "", svc.Internal("", err)
		}
		if err := os.WriteFile(p, content, 0o600); err != nil {
			return Manifest{}, "", svc.Internal("", err)
		}
	}
	// Die Sicherung prüfen und alte Anmeldungen bereits in der Kopie verwerfen.
	if err := prepareRestoreDB(ctx, filepath.Join(stage, store.FileName)); err != nil {
		b.S.log().Warn("Sicherung: Datenbank unbrauchbar", "err", err)
		return Manifest{}, "", badBackup()
	}
	return man, stage, nil
}

func prepareRestoreDB(ctx context.Context, p string) error {
	db, err := sql.Open("sqlite", "file:"+p+"?mode=rw&_pragma=busy_timeout(2000)&_pragma=foreign_keys(1)&_pragma=journal_mode(DELETE)")
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&res); err != nil {
		return err
	}
	if res != "ok" {
		return fmt.Errorf("integrity_check: %s", res)
	}
	if err := store.CheckBackupSchema(ctx, db); err != nil {
		return err
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE role='admin' AND disabled=0").Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return errors.New("kein aktives Administratorkonto")
	}
	// Ein wiederhergestelltes System kann auf anderer Hardware laufen.
	// Keine alten Abschaltzeiten oder Gerätebefehle ohne erneute Bestätigung.
	if _, err = db.ExecContext(ctx, "DELETE FROM settings WHERE key IN (?,?)", energyKey, "power.lastDate"); err != nil {
		return err
	}
	// Retain the requested schedules, but require a new binding to this host.
	if _, err = db.ExecContext(ctx, `UPDATE settings SET value=json_set(value, '$.Plan.held', json('true'), '$.Others',
 (SELECT json_group_array(json_set(j.value,'$.Plan.held',json('true'))) FROM json_each(settings.value,'$.Others') j WHERE j.type='object'))
 WHERE key='files.sync'`); err != nil {
		return err
	}
	// Eine alte Sicherung darf widerrufene Passkeys und abgemeldete
	// Sitzungen nicht reaktivieren. Vor 0.39 gab es die Tabelle noch nicht.
	if _, err = db.ExecContext(ctx, "DELETE FROM sessions"); err != nil {
		return err
	}
	if err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_schema WHERE type='table' AND name='passkeys'").Scan(&n); err != nil {
		return err
	}
	if n != 0 {
		if _, err = db.ExecContext(ctx, "DELETE FROM passkeys"); err != nil {
			return err
		}
	}
	// Schon in der vorbereiteten Kopie vormerken. Nach einem Stromausfall
	// zwischen Dateiaustausch und AfterRestore holt die Anmeldung den Abgleich nach.
	_, err = db.ExecContext(ctx, `INSERT OR REPLACE INTO settings(key,value,updated_at)
		SELECT ?,json_group_array(name),unixepoch() FROM (SELECT name FROM users ORDER BY name COLLATE NOCASE)`, SettingResync)
	return err
}

// AfterRestore legt nach der Übernahme die Systemkonten wieder an (ohne
// Passwort – das Samba-Passwort wird beim nächsten Anmelden gesetzt) und
// merkt die Konten für den Abgleich vor.
func AfterRestore(ctx context.Context, st *store.Store, run sysexec.Runner, log interface {
	Warn(msg string, args ...any)
}) error {
	users, err := st.ListUsers(ctx)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(users))
	for _, u := range users {
		names = append(names, u.Name)
		c, err := sysexec.UseraddCmd(u.Name)
		if err != nil {
			continue
		}
		// Gibt es das Konto schon, meldet useradd einen Fehler – egal.
		if _, err := svc.Do(ctx, run, "user.create", c); err != nil {
			log.Warn("Systemkonto nach Wiederherstellung", "user", u.Name, "err", err)
		}
	}
	b, _ := json.Marshal(names)
	return st.SetSetting(ctx, SettingResync, string(b))
}
