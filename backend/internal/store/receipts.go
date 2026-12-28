package store

import (
	"context"
	"encoding/json"
	"path"
	"slices"
	"time"
)

// Keep a bounded record of successful manual operations, even when there
// is no schedule. Store the UI selector, never the resolved server path.
type BackupReceipt struct {
	Kind, Folder     string
	Copied, Restored int64
}

const receiptKey = "backup.receipts"

func (s *Store) BackupReceipts(ctx context.Context) (out []BackupReceipt, err error) {
	raw, ok, err := s.Setting(ctx, receiptKey)
	if err != nil || !ok {
		return nil, err
	}
	err = json.Unmarshal([]byte(raw), &out)
	return out, err
}

func (s *Store) RecordBackup(ctx context.Context, kind, folder string, restore bool) {
	if s == nil || folder == "" || len(folder) > 4096 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	s.receiptMu.Lock()
	defer s.receiptMu.Unlock()
	rows, err := s.BackupReceipts(ctx)
	if err == nil {
		r := BackupReceipt{Kind: kind, Folder: path.Clean(folder)}
		for i, old := range rows {
			if old.Kind == kind && old.Folder == r.Folder {
				r = old
				rows = slices.Delete(rows, i, i+1)
				break
			}
		}
		now := time.Now().Unix()
		if restore {
			r.Restored = now
		} else {
			r.Copied = now
		}
		rows = append([]BackupReceipt{r}, rows[:min(len(rows), 127)]...)
		var b []byte
		b, err = json.Marshal(rows)
		if err == nil {
			err = s.SetSetting(ctx, receiptKey, string(b))
		}
	}
	if err != nil {
		s.log.Warn("Sicherungserfolg konnte nicht gespeichert werden", "err", err)
	}
}
