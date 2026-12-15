package store

import (
	"context"
	"database/sql"
	"errors"
)

// SeenDisk ist eine bekannte Platte.
type SeenDisk struct {
	Identity  string `json:"identity"`
	ByID      string `json:"byId"`
	Model     string `json:"model"`
	SizeBytes uint64 `json:"sizeBytes"`
	FirstSeen int64  `json:"firstSeen"`
	LastSeen  int64  `json:"lastSeen"`
}

// MarkDisksSeen trägt Platten ein bzw. frischt last_seen auf und liefert die
// Identitäten, die zum ersten Mal gesehen wurden ("neue Platte erkannt").
func (s *Store) MarkDisksSeen(ctx context.Context, ds []SeenDisk) (newOnes []string, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		newOnes = newOnes[:0]
		for _, d := range ds {
			if d.Identity == "" {
				continue
			}
			var x int
			err := tx.QueryRowContext(ctx, "SELECT 1 FROM disks_seen WHERE identity = ?", d.Identity).Scan(&x)
			isNew := errors.Is(err, sql.ErrNoRows)
			if err != nil && !isNew {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO disks_seen(identity, by_id, model, size_bytes, first_seen, last_seen)
				VALUES (?, ?, ?, ?, unixepoch(), unixepoch())
				ON CONFLICT(identity) DO UPDATE SET by_id = excluded.by_id, model = excluded.model,
					size_bytes = excluded.size_bytes, last_seen = excluded.last_seen`,
				d.Identity, d.ByID, d.Model, int64(d.SizeBytes)); err != nil {
				return err
			}
			if isNew {
				newOnes = append(newOnes, d.Identity)
			}
		}
		return nil
	})
	return newOnes, err
}

// SeenDisks listet alle bekannten Platten.
func (s *Store) SeenDisks(ctx context.Context) ([]SeenDisk, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT identity, by_id, model, size_bytes, first_seen, last_seen
		FROM disks_seen ORDER BY identity`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SeenDisk{}
	for rows.Next() {
		var d SeenDisk
		var size int64
		if err := rows.Scan(&d.Identity, &d.ByID, &d.Model, &size, &d.FirstSeen, &d.LastSeen); err != nil {
			return nil, err
		}
		d.SizeBytes = uint64(size)
		out = append(out, d)
	}
	return out, rows.Err()
}
