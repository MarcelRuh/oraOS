package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"regexp"
)

const recoveryKey = "files.sync.recovery"
const indexLimit = 4 << 20

var recordID = regexp.MustCompile(`^[0-9]{14}\.[0-9]{9}-[A-Z2-7]{26}$`)

// AddSyncIndex augments only the encrypted export's database copy. Restoring
// old baselines could silently overwrite changes, so export no comparison data.
func (s *Store) AddSyncIndex(ctx context.Context, copyPath string, maxSize int64) (count int, truncated bool, err error) {
	if _, err = os.Stat(s.path + ".sync-history"); errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	} else if err != nil {
		return 0, false, err
	}
	info, err := os.Stat(copyPath)
	if err != nil {
		return 0, false, err
	}
	budget := min(int64(indexLimit), (maxSize-info.Size()-65536)/2)
	db, err := s.SyncHistory(ctx)
	if err != nil {
		return 0, false, err
	}
	rows, err := db.QueryContext(ctx, "SELECT record FROM trash ORDER BY id DESC LIMIT 10001")
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	var items []json.RawMessage
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return 0, false, err
		}
		budget -= int64(len(raw) + 1)
		if budget < 2 || len(items) >= 10000 {
			truncated = true
			break
		}
		items = append(items, json.RawMessage(raw))
	}
	if err = rows.Err(); err != nil || len(items) == 0 {
		return 0, truncated, err
	}
	data, err := json.Marshal(items)
	if err != nil {
		return 0, false, err
	}
	dst, err := sql.Open("sqlite", copyPath)
	if err != nil {
		return 0, false, err
	}
	defer dst.Close()
	_, err = dst.ExecContext(ctx, "INSERT OR REPLACE INTO settings(key,value,updated_at) VALUES(?,?,unixepoch())", recoveryKey, string(data))
	return len(items), truncated, err
}

// Merge once, never overwrite a local entry or arm automatic deletions from
// an old export. The normal restore path checks the pinned root and file.
func (s *Store) restoreSyncIndex(ctx context.Context, db *sql.DB) error {
	raw, ok, err := s.Setting(ctx, recoveryKey)
	if err != nil || !ok {
		return err
	}
	var items []json.RawMessage
	if len(raw) > indexLimit || json.Unmarshal([]byte(raw), &items) != nil || len(items) > 10000 {
		return errors.New("ungültiger Sync-Index")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO trash(id,record,expires) VALUES(?,json_set(?, '$.expires','9999-12-31T23:59:59Z'),'9999-12-31T23:59:59Z')`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, v := range items {
		var item struct{ ID, Action string }
		if json.Unmarshal(v, &item) != nil || !recordID.MatchString(item.ID) || (item.Action != "version" && item.Action != "trash") {
			continue
		}
		if _, err = stmt.ExecContext(ctx, item.ID, string(v)); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "DELETE FROM settings WHERE key=?", recoveryKey)
	return err
}
