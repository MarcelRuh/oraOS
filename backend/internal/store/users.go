package store

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
)

// Rollen.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// User ist ein Benutzerkonto.
type User struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"`
	Lang         string `json:"lang"`
	Disabled     bool   `json:"disabled"`
	CreatedAt    int64  `json:"createdAt"`
}

// IsAdmin meldet die Admin-Rolle eines aktiven Kontos.
func (u User) IsAdmin() bool { return u.Role == RoleAdmin && !u.Disabled }

const userCols = "id, name, password_hash, role, lang, disabled, created_at"

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Name, &u.PasswordHash, &u.Role, &u.Lang, &u.Disabled, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// UserByName sucht ein Konto (Groß-/Kleinschreibung egal).
func (s *Store) UserByName(ctx context.Context, name string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, "SELECT "+userCols+" FROM users WHERE name = ?", name))
}

// UserByID sucht ein Konto.
func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, "SELECT "+userCols+" FROM users WHERE id = ?", id))
}

// HasAdmin meldet, ob es mindestens ein aktives Admin-Konto gibt.
func (s *Store) HasAdmin(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0").Scan(&n)
	return n > 0, err
}

// CreateUser legt ein Konto an. Der Name wird hier nicht geprüft (das macht
// auth), nur Eindeutigkeit.
func (s *Store) CreateUser(ctx context.Context, name, passwordHash, role string) (User, error) {
	var u User
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		u, err = insertUser(ctx, tx, name, passwordHash, role)
		return err
	})
	return u, err
}

func insertUser(ctx context.Context, tx *sql.Tx, name, hash, role string) (User, error) {
	if role != RoleAdmin && role != RoleUser {
		return User{}, fmt.Errorf("store: unbekannte Rolle %q", role)
	}
	if name == "" || hash == "" {
		return User{}, errors.New("store: Name und Passwort-Hash nötig")
	}
	row := tx.QueryRowContext(ctx, `INSERT INTO users(name, password_hash, role, created_at, updated_at)
		VALUES (?, ?, ?, unixepoch(), unixepoch()) RETURNING `+userCols, name, hash, role)
	u, err := scanUser(row)
	if isUnique(err) {
		return User{}, ErrExists
	}
	return u, err
}

// RehashPassword aktualisiert nur die Hash-Parameter einer unveränderten Anmeldung.
func (s *Store) RehashPassword(ctx context.Context, userID int64, old, hash string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE users SET password_hash=? WHERE id=? AND password_hash=?", hash, userID, old)
	return err
}

// SetPasswordHash widerruft zugleich alle Passkeys und die übrigen Sitzungen.
func (s *Store) SetPasswordHash(ctx context.Context, userID int64, hash string, keepID int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			"UPDATE users SET password_hash = ?, updated_at = unixepoch() WHERE id = ?", hash, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=? AND id<>?", userID, keepID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM passkeys WHERE user_id=?", userID)
		return err
	})
}

// SetUserDisabled sperrt ein Konto (oder hebt die Sperre auf). Beim Sperren
// werden alle Sitzungen in derselben Transaktion beendet.
func (s *Store) SetUserDisabled(ctx context.Context, userID int64, disabled bool) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			"UPDATE users SET disabled = ?, updated_at = unixepoch() WHERE id = ?", disabled, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		if disabled {
			_, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", userID)
		}
		return err
	})
}

// --- Einrichtungs-Code (Regel 7, §18) --------------------------------------

// Fehler rund um den Einrichtungs-Code.
var (
	ErrSetupDone    = errors.New("Einrichtung ist bereits abgeschlossen")
	ErrSetupCode    = errors.New("Einrichtungs-Code falsch oder abgelaufen")
	ErrSetupNoCode  = errors.New("kein gültiger Einrichtungs-Code vorhanden")
	errSetupRetired = errors.New("Einrichtungs-Code nach zu vielen Fehlversuchen verworfen")
	errSetupWrong   = errors.New("Einrichtungs-Code falsch")
)

// SetupMaxFailures: nach so vielen Fehlversuchen wird der Code verworfen.
const SetupMaxFailures = 10

// SetSetupCode speichert den Hash eines neuen Codes (ersetzt den alten).
func (s *Store) SetSetupCode(ctx context.Context, code string, ttlSecs int64) error {
	h := sha256.Sum256([]byte(code))
	_, err := s.db.ExecContext(ctx, `INSERT INTO setup_code(id, code_hash, failures, expires_at)
		VALUES (1, ?, 0, unixepoch() + ?)
		ON CONFLICT(id) DO UPDATE SET code_hash = excluded.code_hash, failures = 0,
			expires_at = excluded.expires_at`, h[:], ttlSecs)
	return err
}

// SetupCodeValid meldet, ob ein unverbrauchter, nicht abgelaufener Code
// existiert (sonst muss orad einen neuen erzeugen und anzeigen).
func (s *Store) SetupCodeValid(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM setup_code
		WHERE expires_at > unixepoch() AND failures < ?`, SetupMaxFailures).Scan(&n)
	return n > 0, err
}

// ClearSetupCode entfernt den Code (nach abgeschlossener Einrichtung).
func (s *Store) ClearSetupCode(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM setup_code")
	return err
}

// CreateFirstAdmin prüft den Einrichtungs-Code, verbraucht ihn und legt den
// ersten Admin an – alles in EINER Transaktion: Zwei gleichzeitige Versuche
// können nicht beide einen Admin anlegen.
//
// Ein falscher Code zählt einen Fehlversuch (wird auch bei Fehler
// gespeichert); retired=true heißt, der Code wurde dabei verworfen und orad
// muss einen neuen erzeugen.
func (s *Store) CreateFirstAdmin(ctx context.Context, code, name, passwordHash string) (u User, retired bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		var admins int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE role = 'admin'").Scan(&admins); err != nil {
			return err
		}
		if admins > 0 {
			return ErrSetupDone
		}
		var stored []byte
		var failures int
		var valid bool
		err := tx.QueryRowContext(ctx, `SELECT code_hash, failures, expires_at > unixepoch()
			FROM setup_code WHERE id = 1`).Scan(&stored, &failures, &valid)
		if errors.Is(err, sql.ErrNoRows) || err == nil && (!valid || failures >= SetupMaxFailures) {
			return ErrSetupNoCode
		}
		if err != nil {
			return err
		}
		h := sha256.Sum256([]byte(code))
		if subtle.ConstantTimeCompare(stored, h[:]) != 1 {
			if failures+1 >= SetupMaxFailures {
				return errSetupRetired
			}
			return errSetupWrong
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM setup_code WHERE id = 1"); err != nil {
			return err
		}
		u, err = insertUser(ctx, tx, name, passwordHash, RoleAdmin)
		return err
	})
	// tx() rollt bei Fehlern zurück – den Fehlversuch deshalb danach gesondert
	// zählen (ein paralleler Versuch zählt ebenfalls; das ist gewollt).
	switch {
	case errors.Is(err, errSetupWrong), errors.Is(err, errSetupRetired):
		retired = errors.Is(err, errSetupRetired)
		if cerr := s.countSetupFailure(ctx); cerr != nil {
			return User{}, retired, cerr
		}
		return User{}, retired, ErrSetupCode
	}
	return u, false, err
}

func (s *Store) countSetupFailure(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "UPDATE setup_code SET failures = failures + 1 WHERE id = 1")
	return err
}

// --- Einstellungen ---------------------------------------------------------

// Setting liest einen Wert; ok=false, wenn nicht gesetzt.
func (s *Store) Setting(ctx context.Context, key string) (value string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

const upsertSetting = `INSERT INTO settings(key, value, updated_at) VALUES (?, ?, unixepoch())
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`

// SetSetting schreibt einen Wert.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, upsertSetting, key, value)
	return err
}

// SetSettings schreibt zusammengehörige Einstellungen in einer Transaktion.
func (s *Store) SetSettings(ctx context.Context, values map[string]string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for key, value := range values {
			if _, err := tx.ExecContext(ctx, upsertSetting, key, value); err != nil {
				return err
			}
		}
		return nil
	})
}
