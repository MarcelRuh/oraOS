package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// ActiveSession enthält ausschließlich Anzeigedaten des eigenen Kontos.
// Die SQLite-ID kann nach einer Löschung erneut vergeben werden.
type ActiveSession struct {
	ID      string    `json:"id"`
	Current bool      `json:"current"`
	IP      string    `json:"ip"`
	Agent   string    `json:"agent"`
	Created time.Time `json:"createdAt"`
	Seen    time.Time `json:"lastSeen"`
	Expires time.Time `json:"expiresAt"`
}

const validSession = "user_id=? AND expires_at>unixepoch() AND last_seen+idle_secs>unixepoch()"

func sessionHandle(tokenHash []byte) string {
	h := sha256.Sum256(append([]byte("oraos-session-reference-v1:"), tokenHash...))
	return hex.EncodeToString(h[:])
}

func (s *Store) ActiveSessions(ctx context.Context, me Session) ([]ActiveSession, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT token_hash, id, ip, user_agent, created_at, last_seen,
 min(expires_at,last_seen+idle_secs) FROM sessions WHERE `+validSession+` ORDER BY last_seen DESC,id DESC`, me.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]ActiveSession, 0)
	for rows.Next() {
		var a ActiveSession
		var token []byte
		var id, created, seen, expires int64
		if err := rows.Scan(&token, &id, &a.IP, &a.Agent, &created, &seen, &expires); err != nil {
			return nil, err
		}
		a.ID = sessionHandle(token)
		a.Current = id == me.ID
		a.Created = time.Unix(created, 0).UTC()
		a.Seen = time.Unix(seen, 0).UTC()
		a.Expires = time.Unix(expires, 0).UTC()
		list = append(list, a)
	}
	return list, rows.Err()
}

func (s *Store) RevokeSession(ctx context.Context, me Session, handle string) error {
	if len(handle) != 64 {
		return ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx, "SELECT token_hash FROM sessions WHERE "+validSession+" AND id<>?", me.UserID, me.ID)
	if err != nil {
		return err
	}
	var target []byte
	for rows.Next() {
		var h []byte
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			return err
		}
		if sessionHandle(h) == handle {
			target = h
			break
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if target == nil {
		return ErrNotFound
	}
	res, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE "+validSession+" AND id<>? AND token_hash=?", me.UserID, me.ID, target)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}
