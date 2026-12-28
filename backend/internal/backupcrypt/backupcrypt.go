// Package backupcrypt verschlüsselt Sicherungen mit age (X25519,
// ChaCha20-Poly1305) und verwaltet die Schlüsseldatei dazu.
//
// Der geheime Schlüssel liegt nur in der Schlüsseldatei (0600), nie in der
// Datenbank, in Protokollen oder neben den Sicherungen. Die Datei hat das
// übliche age-Format: Sicherungen lassen sich auch ohne oraOS mit
// „age -d -i schluessel.txt“ öffnen.
package backupcrypt

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"filippo.io/age"

	"oraos/internal/store"
	"oraos/internal/svc"
)

const (
	// Ext hängt an jeder verschlüsselten Sicherung.
	Ext = ".age"
	// FileName ist die Schlüsseldatei im Datenordner von oraOS.
	FileName = "backup.key"
	// MaxKeyFile begrenzt eine Schlüsseldatei.
	MaxKeyFile = 64 << 10

	maxKeys     = 50
	keySettings = "backup.protection"
	header      = "age-encryption.org/v1\n"
	bufSize     = 1 << 20
)

var (
	// ErrKeyMissing: Die Sicherung ist verschlüsselt, der Schlüssel fehlt.
	ErrKeyMissing = errors.New("passender Schlüssel fehlt")
	// ErrDamaged: Die Verschlüsselung ist beschädigt, verändert oder abgeschnitten.
	ErrDamaged = errors.New("verschlüsselte Daten beschädigt oder verändert")
)

// Settings sind die Vorgaben zum Schutz der Sicherungen. Key ist der
// öffentliche Teil des Schlüssels, dessen Aufbewahrung bestätigt wurde.
type Settings struct {
	CheckBoot    bool   `json:"checkBoot,omitempty"`
	Encrypt      bool   `json:"encrypt"`
	Key          string `json:"key"`
	CheckDays    int    `json:"checkDays"`
	CheckTime    string `json:"checkTime"`
	CheckRestore bool   `json:"checkRestore"`
}

// Key beschreibt einen vorhandenen Schlüssel (nur der öffentliche Teil).
type Key struct {
	Recipient string `json:"recipient"`
	Active    bool   `json:"active"`
}

// Service verschlüsselt und öffnet Sicherungen. Ein nil-Service schreibt
// unverschlüsselt und liest nur unverschlüsselte Sicherungen.
type Service struct {
	Store *store.Store
	Path  string

	mu sync.Mutex
}

// Defaults gelten, solange nichts gespeichert wurde.
func Defaults() Settings { return Settings{CheckDays: 7, CheckTime: "04:30"} }

// Settings liest die Vorgaben. Unlesbare Vorgaben sind ein Fehler, damit nie
// versehentlich unverschlüsselt gesichert wird.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	st := Defaults()
	if s == nil || s.Store == nil {
		return st, nil
	}
	raw, ok, err := s.Store.Setting(ctx, keySettings)
	if err != nil || !ok {
		return st, err
	}
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return st, fmt.Errorf("Vorgaben zum Schutz der Sicherungen unlesbar: %w", err)
	}
	return st, nil
}

// Save prüft und speichert die Vorgaben. saved bestätigt, dass der Schlüssel
// außerhalb des Servers aufbewahrt wird; ohne das wird nie auf einen neuen
// Schlüssel gewechselt.
func (s *Service) Save(ctx context.Context, in Settings, saved bool) error {
	return s.SaveIfCurrent(ctx, in, saved, nil)
}

// SaveIfCurrent vergleicht den zuletzt gelesenen Stand unter derselben Sperre
// wie das Schreiben. So kann ein Prüfplan keine parallele Änderung überschreiben.
func (s *Service) SaveIfCurrent(ctx context.Context, in Settings, saved bool, expected *Settings) error {
	if s == nil || s.Store == nil {
		return svc.Unavailable("backup_key_unavailable", "Der Schutz der Sicherungen ist nicht verfügbar.", nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.CheckBoot && !in.CheckRestore {
		return svc.Bad("invalid_input", "Für den Starttest die Testwiederherstellung einschalten.")
	}
	if in.CheckDays < 0 || in.CheckDays > 90 {
		return svc.Bad("invalid_interval", "Bitte einen Abstand zwischen 1 und 90 Tagen wählen.")
	}
	if _, err := time.Parse("15:04", in.CheckTime); err != nil || len(in.CheckTime) != 5 {
		return svc.Bad("invalid_time", "Bitte eine gültige Uhrzeit angeben.")
	}
	old, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	if expected != nil && *expected != old {
		return svc.Conflict("backup_settings_changed", "Der Sicherungsschutz wurde zwischenzeitlich geändert. Bitte den aktuellen Stand prüfen und erneut speichern.")
	}
	if in.Key != "" || in.Encrypt {
		ids, err := s.read()
		if err != nil {
			return err
		}
		if in.Key == "" || find(ids, in.Key) == nil {
			return svc.Conflict("backup_key_missing", "Diesen Schlüssel gibt es auf dem Server nicht. Bitte einen Schlüssel erstellen oder einlesen.")
		}
	}
	if in.Encrypt && !saved && (in.Key != old.Key || !old.Encrypt) {
		return svc.Conflict("backup_key_not_saved", "Bitte zuerst bestätigen, dass der Schlüssel außerhalb des Servers aufbewahrt wird. Ohne ihn sind verschlüsselte Sicherungen verloren.")
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, keySettings, string(raw))
}

// Keys listet die vorhandenen Schlüssel.
func (s *Service) Keys(ctx context.Context) ([]Key, error) {
	out := []Key{}
	if s == nil {
		return out, nil
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	ids, err := s.read()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		r := id.Recipient().String()
		out = append(out, Key{Recipient: r, Active: r == st.Key})
	}
	return out, nil
}

// Create legt einen weiteren Schlüssel an und liefert den öffentlichen Teil.
// Ältere Schlüssel bleiben erhalten, damit ihre Sicherungen lesbar bleiben.
func (s *Service) Create() (string, error) {
	if s == nil {
		return "", svc.Unavailable("backup_key_unavailable", "Der Schutz der Sicherungen ist nicht verfügbar.", nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids, err := s.read()
	if err != nil {
		return "", err
	}
	if len(ids) >= maxKeys {
		return "", svc.Conflict("too_many_keys", "Es gibt schon zu viele Schlüssel.")
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return "", err
	}
	if err := s.write(append(ids, id)); err != nil {
		return "", err
	}
	return id.Recipient().String(), nil
}

// Import liest eine Schlüsseldatei ein und ergänzt fehlende Schlüssel.
func (s *Service) Import(text string) (added []string, err error) {
	if s == nil {
		return nil, svc.Unavailable("backup_key_unavailable", "Der Schutz der Sicherungen ist nicht verfügbar.", nil)
	}
	in, err := parse([]byte(text))
	if err != nil || len(in) == 0 {
		// Der Grund kann Teile des Schlüssels enthalten und bleibt deshalb weg.
		return nil, svc.Bad("invalid_backup_key", "Das ist kein gültiger Schlüssel für Sicherungen. Er beginnt mit „AGE-SECRET-KEY-1“.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids, err := s.read()
	if err != nil {
		return nil, err
	}
	for _, id := range in {
		if find(ids, id.Recipient().String()) == nil {
			ids = append(ids, id)
			added = append(added, id.Recipient().String())
		}
	}
	if len(ids) > maxKeys {
		return nil, svc.Conflict("too_many_keys", "Es gibt schon zu viele Schlüssel.")
	}
	if len(added) == 0 {
		return []string{}, nil
	}
	return added, s.write(ids)
}

// Export liefert die ganze Schlüsseldatei zum Aufbewahren. Der Inhalt ist
// geheim und darf nur an einen Administrator gehen, der sich gerade
// ausgewiesen hat.
func (s *Service) Export() (string, error) {
	if s == nil {
		return "", svc.NotFound("backup_key_missing", "Es gibt noch keinen Schlüssel.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids, err := s.read()
	if err != nil {
		return "", err
	}
	if len(ids) == 0 {
		return "", svc.NotFound("backup_key_missing", "Es gibt noch keinen Schlüssel.")
	}
	return string(format(ids)), nil
}

// Writer schreibt eine Sicherung. Encrypted entscheidet über die Endung Ext;
// Close schließt die Verschlüsselung ab, nicht das Ziel.
type Writer struct {
	io.Writer
	Encrypted bool
	close     func() error
}

// Close beendet die Verschlüsselung.
func (w *Writer) Close() error {
	if w.close == nil {
		return nil
	}
	return w.close()
}

// Plan legt fest, ob und womit die nächste Sicherung verschlüsselt wird.
type Plan struct{ to age.Recipient }

// Encrypted meldet, ob verschlüsselt wird.
func (p Plan) Encrypted() bool { return p.to != nil }

// Ext ist die zusätzliche Endung der Sicherung.
func (p Plan) Ext() string {
	if p.to == nil {
		return ""
	}
	return Ext
}

// Writer verschlüsselt alles, was hineingeschrieben wird, direkt nach w.
func (p Plan) Writer(w io.Writer) (*Writer, error) {
	if p.to == nil {
		return &Writer{Writer: w}, nil
	}
	enc, err := age.Encrypt(w, p.to)
	if err != nil {
		return nil, err
	}
	return &Writer{Writer: enc, Encrypted: true, close: enc.Close}, nil
}

// Plan liest die Vorgaben. Ist die Verschlüsselung eingeschaltet und fehlt der
// Schlüssel, ist das ein Fehler – nie wird ersatzweise unverschlüsselt gesichert.
func (s *Service) Plan(ctx context.Context) (Plan, error) {
	if s == nil {
		return Plan{}, nil
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return Plan{}, svc.Unavailable("backup_key_unavailable", "Die Vorgaben zur Verschlüsselung sind nicht lesbar. Es wurde nichts gesichert.", err)
	}
	if !st.Encrypt {
		return Plan{}, nil
	}
	s.mu.Lock()
	ids, err := s.read()
	s.mu.Unlock()
	if err != nil {
		return Plan{}, err
	}
	id := find(ids, st.Key)
	if id == nil {
		return Plan{}, svc.Conflict("backup_key_missing", "Der Schlüssel für verschlüsselte Sicherungen fehlt auf diesem Server. Es wurde nichts gesichert. Bitte den Schlüssel unter „Sicherung“ einlesen.")
	}
	return Plan{to: id.Recipient()}, nil
}

// Reader liest eine Sicherung im Klartext.
type Reader struct {
	io.Reader
	Encrypted bool
}

// Finish liest eine verschlüsselte Sicherung bis zum Ende. Erst dann steht
// fest, dass sie vollständig und unverändert ist. Bei unverschlüsselten
// Sicherungen geschieht nichts.
func (r *Reader) Finish() error {
	if !r.Encrypted {
		return nil
	}
	_, err := io.Copy(io.Discard, r.Reader)
	return err
}

// Open erkennt am Anfang der Datei, ob sie verschlüsselt ist, und liefert den
// Klartext als Strom. Fehlt der Schlüssel, ist der Fehler ErrKeyMissing.
func (s *Service) Open(r io.Reader) (*Reader, error) {
	br := bufio.NewReaderSize(r, bufSize)
	start, err := br.Peek(len(header))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if string(start) != header {
		return &Reader{Reader: br}, nil
	}
	var ids []age.Identity
	if s != nil {
		s.mu.Lock()
		list, err := s.read()
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		for _, id := range list {
			ids = append(ids, id)
		}
	}
	missing := &svc.Error{Code: "backup_key_missing", Status: 409, Err: ErrKeyMissing,
		Message: "Diese Sicherung ist verschlüsselt und der passende Schlüssel fehlt auf diesem Server. Bitte den aufbewahrten Schlüssel unter „Sicherung“ einlesen."}
	if len(ids) == 0 {
		return nil, missing
	}
	src := &source{r: br}
	plain, err := age.Decrypt(src, ids...)
	if err != nil {
		if src.err != nil {
			return nil, src.err
		}
		var none *age.NoIdentityMatchError
		if errors.As(err, &none) {
			return nil, missing
		}
		return nil, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	return &Reader{Reader: &decrypted{r: plain, src: src}, Encrypted: true}, nil
}

// source merkt sich echte Lesefehler, damit ein abgebrochener Vorgang oder ein
// getrenntes Laufwerk nicht wie eine beschädigte Sicherung aussieht.
type source struct {
	r   io.Reader
	err error
}

func (s *source) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		s.err = err
	}
	return n, err
}

type decrypted struct {
	r   io.Reader
	src *source
}

func (d *decrypted) Read(p []byte) (int, error) {
	n, err := d.r.Read(p)
	if err == nil || err == io.EOF {
		return n, err
	}
	if d.src.err != nil {
		return n, d.src.err
	}
	return n, fmt.Errorf("%w: %v", ErrDamaged, err)
}

// Merge ergänzt die Schlüssel aus data in der Schlüsseldatei path. Vorhandene
// Schlüssel bleiben immer erhalten.
func Merge(path string, data []byte) error {
	_, err := (&Service{Path: path}).Import(string(data))
	return err
}

// Valid prüft den Inhalt einer Schlüsseldatei.
func Valid(data []byte) bool {
	ids, err := parse(data)
	return err == nil && len(ids) > 0
}

func find(ids []*age.X25519Identity, recipient string) *age.X25519Identity {
	for _, id := range ids {
		if id.Recipient().String() == recipient {
			return id
		}
	}
	return nil
}

func parse(data []byte) ([]*age.X25519Identity, error) {
	if len(data) > MaxKeyFile {
		return nil, errors.New("Schlüsseldatei zu groß")
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var out []*age.X25519Identity
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		id, err := age.ParseX25519Identity(line)
		if err != nil {
			return nil, errors.New("ungültiger Schlüssel")
		}
		if find(out, id.Recipient().String()) == nil {
			out = append(out, id)
		}
	}
	return out, nil
}

func format(ids []*age.X25519Identity) []byte {
	var b bytes.Buffer
	b.WriteString("# oraOS: Schlüssel für verschlüsselte Sicherungen / key for encrypted backups\n" +
		"# Geheim halten und außerhalb des Servers aufbewahren. Ohne ihn sind die Sicherungen verloren.\n" +
		"# Keep secret and store it outside of the server. Without it the backups are lost.\n" +
		"# Öffnen ohne oraOS / open without oraOS: age -d -i <this file> backup.tar.gz.age | tar -xz\n")
	for _, id := range ids {
		fmt.Fprintf(&b, "# public key: %s\n%s\n", id.Recipient(), id)
	}
	return b.Bytes()
}

// read liest die Schlüsseldatei. Sie darf fehlen, aber nicht unlesbar sein.
func (s *Service) read() ([]*age.X25519Identity, error) {
	fail := func(err error) error {
		return svc.Unavailable("backup_key_unavailable", "Die Schlüsseldatei für Sicherungen ist nicht lesbar.", err)
	}
	if s.Path == "" {
		return nil, nil
	}
	f, err := os.OpenFile(s.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fail(err)
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, fail(errors.New("keine normale Datei"))
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxKeyFile+1))
	if err != nil {
		return nil, fail(err)
	}
	ids, err := parse(raw)
	if err != nil {
		return nil, fail(err)
	}
	return ids, nil
}

func (s *Service) write(ids []*age.X25519Identity) error {
	if s.Path == "" {
		return svc.Unavailable("backup_key_unavailable", "Der Schutz der Sicherungen ist nicht verfügbar.", nil)
	}
	dir := filepath.Dir(s.Path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(s.Path)+"-*") // immer 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(format(ids))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), s.Path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
