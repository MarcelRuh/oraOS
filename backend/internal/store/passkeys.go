package store

import (
	"context"
	"database/sql"
	"errors"
)

type Passkey struct {
	ID, Name, RPID, Origin string
	UserID, CreatedAt      int64
	Handle, Data           []byte
}

func (s *Store) Passkeys(ctx context.Context, uid int64) ([]Passkey, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,name,rp_id,origin,handle,data,created_at FROM passkeys WHERE user_id=? ORDER BY created_at,id", uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []Passkey
	for rows.Next() {
		k := Passkey{UserID: uid}
		if err := rows.Scan(&k.ID, &k.Name, &k.RPID, &k.Origin, &k.Handle, &k.Data, &k.CreatedAt); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (s *Store) Passkey(ctx context.Context, id, rp, origin string) (Passkey, error) {
	k := Passkey{ID: id, RPID: rp, Origin: origin}
	err := s.db.QueryRowContext(ctx, "SELECT user_id,handle,data FROM passkeys WHERE id=? AND rp_id=? AND origin=?", id, rp, origin).Scan(&k.UserID, &k.Handle, &k.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return Passkey{}, ErrNotFound
	}
	return k, err
}

// Auch zwischen Passwortprüfung und Abschluss können sich Sitzung und Passwort ändern.
func (s *Store) AddPasskey(ctx context.Context, k Passkey, sid int64, hash string) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO passkeys (id,user_id,name,rp_id,origin,handle,data,created_at)
 SELECT ?,u.id,?,?,?,?,?,unixepoch() FROM users u JOIN sessions s ON s.user_id=u.id
 WHERE s.id=? AND u.id=? AND u.disabled=0 AND u.password_hash=?
 AND s.expires_at>unixepoch() AND s.last_seen+s.idle_secs>unixepoch()
 AND (SELECT count(*) FROM passkeys WHERE user_id=u.id)<10`, k.ID, k.Name, k.RPID, k.Origin, k.Handle, k.Data, sid, k.UserID, hash)
	if isUnique(err) {
		return ErrExists
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

// Nur die gerade per Passwort bestätigte Sitzung darf am entfernten Schlüssel hängen bleiben.
func (s *Store) RemovePasskey(ctx context.Context, uid int64, id string, keepID int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=? AND passkey_id=? AND id<>?", uid, id, keepID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM passkeys WHERE user_id=? AND id=?", uid, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return nil
	})
}

// PasskeyUse bindet die Sitzung an genau den geprüften Datenstand.
type PasskeyUse struct {
	ID            string
	Before, After []byte
}
