// Package store ist die Datenhaltung von orad (ARCHITECTURE.md §6).
//
// SQLite über modernc.org/sqlite (reines Go, kein cgo), WAL-Modus,
// foreign_keys=on. Migrationen sind nummerierte SQL-Dateien, per embed
// eingebaut und beim Öffnen automatisch angewendet; die Version steht in
// schema_migrations.
//
// Zeitpunkte für Ablauf-Prüfungen (Pläne, Sitzungen) kommen aus SQLite selbst
// (unixepoch()), damit Prüfung und Speicherung dieselbe Uhr verwenden.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	_ "modernc.org/sqlite" // Treiber "sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// FileName ist der Name der Datenbank im Datenverzeichnis.
const FileName = "oraos.db"

var (
	// ErrNotFound: Eintrag existiert nicht.
	ErrNotFound = errors.New("nicht gefunden")
	// ErrExists: Eintrag existiert bereits (z. B. Benutzername vergeben).
	ErrExists = errors.New("existiert bereits")
)

// Store kapselt die Datenbank.
type Store struct {
	path      string
	receiptMu sync.Mutex
	historyMu sync.Mutex
	history   *sql.DB
	db        *sql.DB
	log       *slog.Logger
}

// Open öffnet (bzw. erzeugt) dataDir/oraos.db und wendet Migrationen an.
func Open(ctx context.Context, dataDir string, log *slog.Logger) (*Store, error) {
	if !filepath.IsAbs(dataDir) {
		return nil, fmt.Errorf("store: Datenverzeichnis muss absolut sein: %q", dataDir)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("store: Datenverzeichnis anlegen: %w", err)
	}
	return OpenFile(ctx, filepath.Join(dataDir, FileName), log)
}

// OpenFile öffnet die Datenbank unter path (absolut).
func OpenFile(ctx context.Context, path string, log *slog.Logger) (*Store, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "?#") {
		return nil, fmt.Errorf("store: ungültiger Datenbankpfad %q", path)
	}
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(10000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	// FULL: Audit-Einträge und Planzustände sollen einen Stromausfall
	// überstehen. Schreiblast ist auf einem Heimserver gering.
	q.Add("_pragma", "synchronous(FULL)")
	// Schreibende Transaktionen sofort sperren: vermeidet SQLITE_BUSY bei
	// gleichzeitigem Lesen-dann-Schreiben (Audit-Kette, Plan übernehmen).
	q.Set("_txlock", "immediate")

	db, err := sql.Open("sqlite", path+"?"+q.Encode())
	if err != nil {
		return nil, fmt.Errorf("store: öffnen: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	s := &Store{db: db, log: log, path: path}
	if err := s.ping(ctx); err != nil {
		db.Close()
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
		db.Close()
		return nil, fmt.Errorf("store: Rechte setzen: %w", err)
	}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) ping(ctx context.Context) error {
	var fk int
	if err := s.db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
		return fmt.Errorf("store: Verbindung prüfen: %w", err)
	}
	if fk != 1 {
		return errors.New("store: foreign_keys nicht aktiv")
	}
	return nil
}

// Close schließt die Datenbank.
func (s *Store) Close() error {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	var err error
	if s.history != nil {
		err = s.history.Close()
	}
	return errors.Join(err, s.db.Close())
}

// DB gibt die Verbindung für Tests und Diagnose frei.
func (s *Store) DB() *sql.DB { return s.db }

type migration struct {
	version int
	name    string
	sql     string
}

func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return nil, err
	}
	var out []migration
	seen := map[int]bool{}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		num, _, ok := strings.Cut(name, "_")
		if !ok {
			return nil, fmt.Errorf("store: Migration ohne Nummer: %s", name)
		}
		v, err := strconv.Atoi(num)
		if err != nil || v <= 0 {
			return nil, fmt.Errorf("store: ungültige Migrationsnummer: %s", name)
		}
		if seen[v] {
			return nil, fmt.Errorf("store: doppelte Migrationsnummer %d", v)
		}
		seen[v] = true
		b, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: v, name: name, sql: string(b)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	for i, m := range out {
		if m.version != i+1 {
			return nil, fmt.Errorf("store: Migrationen lückenhaft bei %s", m.name)
		}
	}
	return out, nil
}

// CheckBackupSchema prüft die Kopie vor dem Austausch der laufenden Datenbank.
func CheckBackupSchema(ctx context.Context, db *sql.DB) error {
	ms, err := loadMigrations()
	if err != nil {
		return err
	}
	_, err = checkedVersion(ctx, db, len(ms))
	return err
}

func checkedVersion(ctx context.Context, db *sql.DB, latest int) (int, error) {
	var cur int
	if err := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&cur); err != nil {
		return 0, fmt.Errorf("store: Schemaversion lesen: %w", err)
	}
	if cur < 0 || cur > latest {
		return 0, fmt.Errorf("store: Datenbank hat Schemaversion %d, dieses orad kennt nur %d – älteres orad auf neuerer Datenbank?", cur, latest)
	}
	return cur, nil
}

func (s *Store) migrate(ctx context.Context) error {
	ms, err := loadMigrations()
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER PRIMARY KEY,
		name       TEXT NOT NULL,
		applied_at INTEGER NOT NULL
	) STRICT`); err != nil {
		return fmt.Errorf("store: schema_migrations: %w", err)
	}
	cur, err := checkedVersion(ctx, s.db, len(ms))
	if err != nil {
		return err
	}
	for _, m := range ms[cur:] {
		err := s.tx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, m.sql); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx,
				"INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, unixepoch())",
				m.version, m.name)
			return err
		})
		if err != nil {
			return fmt.Errorf("store: Migration %s: %w", m.name, err)
		}
		s.log.Info("Datenbank-Migration angewendet", "version", m.version, "name", m.name)
	}
	return nil
}

// SchemaVersion liefert die angewendete Schemaversion.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := s.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&v)
	return v, err
}

// tx führt fn in einer Transaktion aus (BEGIN IMMEDIATE, siehe _txlock).
func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// NewID erzeugt eine zufällige ID (128 Bit, hex) für Pläne und Aufträge.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("store: Zufallsquelle: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

// ValidID prüft das Format einer ID aus NewID (z. B. aus einer URL).
func ValidID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
