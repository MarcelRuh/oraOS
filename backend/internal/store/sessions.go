package store

import (
	"context"
	"database/sql"
	"errors"
)

// Session ist eine Anmeldung (Regel 7). Das Token selbst kennt nur der
// Browser; hier liegt sein SHA-256.
type Session struct {
	ID        int64
	UserID    int64
	CSRFToken string
	IP        string
	UserAgent string
	IdleSecs  int64
	CreatedAt int64
	LastSeen  int64
	ExpiresAt int64
	User      User
}

// touchEvery: last_seen wird höchstens so oft aktualisiert (spart Schreibzugriffe).
const touchEvery = 60

// CreateSession legt eine Sitzung an. idleSecs = Ablauf bei Inaktivität,
// maxSecs = Höchstdauer ab Anmeldung.
func (s *Store) CreateSession(ctx context.Context, tokenHash []byte, user User,
	csrf, ip, userAgent string, idleSecs, maxSecs int64, use ...PasskeyUse) (Session, error) {
	if len(tokenHash) != 32 || csrf == "" || idleSecs <= 0 || maxSecs <= 0 {
		return Session{}, errors.New("store: ungültige Sitzungsdaten")
	}
	if len(userAgent) > 512 {
		userAgent = userAgent[:512]
	}
	userID := user.ID
	var sess Session
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var keyID any
		if len(use) > 0 {
			k := use[0]
			keyID = k.ID
			res, err := tx.ExecContext(ctx, `UPDATE passkeys SET data=? WHERE id=? AND user_id=? AND data=?
 AND EXISTS(SELECT 1 FROM users WHERE id=? AND disabled=0)`, k.After, k.ID, userID, k.Before, userID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return ErrNotFound
			}
		}
		// Passwort und Sperre können sich seit der Prüfung geändert haben.
		return tx.QueryRowContext(ctx, `INSERT INTO sessions
		(token_hash, user_id, csrf_token, ip, user_agent, idle_secs, created_at, last_seen, expires_at, passkey_id)
		SELECT ?, id, ?, ?, ?, ?, unixepoch(), unixepoch(), unixepoch() + ?, ?
		FROM users WHERE id=? AND disabled=0 AND password_hash=?
		RETURNING id, created_at, last_seen, expires_at`,
			tokenHash, csrf, ip, userAgent, idleSecs, maxSecs, keyID, userID, user.PasswordHash).
			Scan(&sess.ID, &sess.CreatedAt, &sess.LastSeen, &sess.ExpiresAt)
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, ErrNotFound
		}
		if isUnique(err) {
			return Session{}, ErrExists
		}
		return Session{}, err
	}
	sess.UserID, sess.CSRFToken, sess.IP, sess.UserAgent, sess.IdleSecs = userID, csrf, ip, userAgent, idleSecs
	u, err := s.UserByID(ctx, userID)
	sess.User = u
	return sess, err
}

// SessionByToken liefert eine gültige Sitzung samt Konto und frischt
// last_seen auf. Abgelaufene Sitzungen und gesperrte Konten → ErrNotFound.
func (s *Store) SessionByToken(ctx context.Context, tokenHash []byte) (Session, error) {
	return s.sessionByToken(ctx, tokenHash, true)
}

// LookupSession prüft Ablauf und Kontostatus, ohne die Inaktivitätsfrist zu verlängern.
func (s *Store) LookupSession(ctx context.Context, tokenHash []byte) (Session, error) {
	return s.sessionByToken(ctx, tokenHash, false)
}

func (s *Store) sessionByToken(ctx context.Context, tokenHash []byte, touch bool) (Session, error) {
	var sess Session
	var now int64
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT s.id, s.user_id, s.csrf_token, s.ip, s.user_agent,
			s.idle_secs, s.created_at, s.last_seen, s.expires_at, unixepoch(),
			u.id, u.name, u.password_hash, u.role, u.lang, u.disabled, u.created_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?
		  AND s.expires_at > unixepoch()
		  AND s.last_seen + s.idle_secs > unixepoch()
		  AND u.disabled = 0`, tokenHash).
		Scan(&sess.ID, &sess.UserID, &sess.CSRFToken, &sess.IP, &sess.UserAgent,
			&sess.IdleSecs, &sess.CreatedAt, &sess.LastSeen, &sess.ExpiresAt, &now,
			&u.ID, &u.Name, &u.PasswordHash, &u.Role, &u.Lang, &u.Disabled, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	sess.User = u
	// Regelmäßige Prüfungen und kurze Abrufintervalle brauchen keinen Schreibzugriff.
	if !touch || now-sess.LastSeen < touchEvery {
		return sess, nil
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_seen = unixepoch()
		WHERE token_hash = ? AND last_seen = ? AND expires_at > unixepoch()
		AND last_seen + idle_secs > unixepoch()`, tokenHash, sess.LastSeen); err != nil {
		return Session{}, err
	}
	return sess, nil
}

// DeleteSession meldet ab (serverseitig).
// Eine ausstehende Abmeldung darf keine neu vergebene SQLite-ID treffen.
// Das zufällige CSRF-Token bleibt für die Lebensdauer einer Sitzung gleich.
func (s *Store) DeleteSession(ctx context.Context, sess Session) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id = ? AND user_id = ? AND csrf_token = ?", sess.ID, sess.UserID, sess.CSRFToken)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteUserSessions meldet alle Sitzungen eines Kontos ab.
func (s *Store) DeleteUserSessions(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", userID)
	return err
}

// DeleteOtherSessions meldet alle Sitzungen eines Kontos außer keepID ab
// (z. B. nach einer Passwortänderung).
func (s *Store) DeleteOtherSessions(ctx context.Context, userID, keepID int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ? AND id <> ?", userID, keepID)
	return err
}

// --- Rate-Limit (login_attempts) --------------------------------------------

// BlockPolicy bestimmt aus der Zahl der Fehlversuche die Wartezeit in
// Sekunden (0 = noch keine Sperre).
type BlockPolicy func(failures int) int64

// failureMemory: Fehlversuche, die länger als 24 h zurückliegen, verfallen.
const failureMemory = 24 * 3600

// LoginBlockedFor liefert die längste verbleibende Sperre (Sekunden) über
// alle Schlüssel, 0 = nicht gesperrt.
func (s *Store) LoginBlockedFor(ctx context.Context, keys ...string) (int64, error) {
	var longest int64
	for _, k := range keys {
		var left int64
		err := s.db.QueryRowContext(ctx,
			"SELECT blocked_until - unixepoch() FROM login_attempts WHERE key = ?", k).Scan(&left)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if left > longest {
			longest = left
		}
	}
	return longest, nil
}

// LoginFailed zählt einen Fehlversuch für key und liefert die neue Sperre.
func (s *Store) LoginFailed(ctx context.Context, key string, policy BlockPolicy) (int64, error) {
	var block int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var failures int
		err := tx.QueryRowContext(ctx, `SELECT CASE WHEN last_failure < unixepoch() - ? THEN 0 ELSE failures END
			FROM login_attempts WHERE key = ?`, failureMemory, key).Scan(&failures)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		failures++
		block = policy(failures)
		_, err = tx.ExecContext(ctx, `INSERT INTO login_attempts(key, failures, last_failure, blocked_until)
			VALUES (?, ?, unixepoch(), unixepoch() + ?)
			ON CONFLICT(key) DO UPDATE SET failures = excluded.failures,
				last_failure = excluded.last_failure, blocked_until = excluded.blocked_until`,
			key, failures, block)
		return err
	})
	return block, err
}

// LoginSucceeded setzt den Zähler für key zurück.
func (s *Store) LoginSucceeded(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM login_attempts WHERE key = ?", key)
	return err
}

// Purge entfernt Abgelaufenes: Sitzungen, alte Fehlversuche, alte Pläne
// (nicht laufende, älter als 7 Tage). Das Audit-Log bleibt unberührt.
func (s *Store) Purge(ctx context.Context) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		stmts := []string{
			"DELETE FROM sessions WHERE expires_at <= unixepoch() OR last_seen + idle_secs <= unixepoch()",
			"DELETE FROM login_attempts WHERE last_failure < unixepoch() - 86400 AND blocked_until <= unixepoch()",
			"DELETE FROM plans WHERE state <> 'running' AND created_at < unixepoch() - 7*86400",
		}
		for _, q := range stmts {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
}
