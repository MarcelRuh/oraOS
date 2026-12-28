package files

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"oraos/internal/svc"
)

type SyncRecord struct {
	ID      string `json:"id"`
	At      string `json:"at"`
	Plan    string `json:"plan"`
	Run     string `json:"run"`
	Action  string `json:"action"`
	Path    string `json:"path"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Message string `json:"message,omitempty"`
	Expires string `json:"expires,omitempty"`
}
type SyncPage struct {
	Rows []SyncRecord `json:"rows"`
	Next string       `json:"next,omitempty"`
}

func newJournalID() string {
	return time.Now().UTC().Format("20060102150405.000000000") + "-" + rand.Text()
}
func (p SyncPlan) label() string {
	if p.Name != "" {
		return p.Name
	}
	return p.Source
}
func (j *SyncJobs) Journal(ctx context.Context, kind, before string) (SyncPage, error) {
	return j.journal(ctx, kind, before, "")
}
func (j *SyncJobs) Timeline(ctx context.Context, before, filter string) (SyncPage, error) {
	return j.journal(ctx, "versions", before, filter)
}
func (j *SyncJobs) journal(ctx context.Context, kind, before, filter string) (SyncPage, error) {
	page := SyncPage{Rows: []SyncRecord{}}
	query := "SELECT record FROM events WHERE id < ? ORDER BY id DESC LIMIT 101"
	if kind == "trash" {
		query = "SELECT record FROM trash WHERE id < ? ORDER BY id DESC LIMIT 101"
	} else if kind == "versions" {
		query = `SELECT record FROM trash WHERE id < ? AND json_extract(record,'$.action')='version' AND instr(lower(json_extract(record,'$.path')),lower(?))>0 ORDER BY id DESC LIMIT 101`
	} else if kind != "history" {
		return page, svc.Bad("sync_kind", "Ungültige Ansicht.")
	}
	if len(filter) > 512 || len(before) > 128 {
		return page, syncStale()
	}
	db, err := j.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return page, err
	}
	if before == "" {
		before = "~"
	}
	args := []any{before}
	if kind == "versions" {
		args = append(args, filter)
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Rows) == 100 {
			page.Next = page.Rows[99].ID
			break
		}
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return page, err
		}
		var r SyncRecord
		if err = json.Unmarshal([]byte(raw), &r); err != nil {
			return page, err
		}
		page.Rows = append(page.Rows, r)
	}
	return page, rows.Err()
}
func (j *SyncJobs) recordSummary(ctx context.Context, id, action string, s SyncStatus) error {
	r := SyncRecord{ID: id + "-end", At: s.Finished, Plan: j.cfg.Plan.label(), Run: id, Action: action + " · " + s.Phase, Message: s.Message, Path: s.Current, From: j.cfg.Plan.Source}
	if action == "emergency" || action == "salvage" {
		r.Plan, r.From = "Notfallrettung", ""
	}
	return j.record(ctx, r)
}
func (j *SyncJobs) record(ctx context.Context, r SyncRecord) error {
	return (&syncRun{jobs: j, log: []SyncRecord{r}}).flush(ctx)
}
func (x *syncRun) record(p SyncPlan, o syncOp) error {
	label := func(i int) string {
		if i == 0 {
			return p.Source
		}
		return p.Targets[i-1]
	}
	x.sequence++
	x.log = append(x.log, SyncRecord{ID: fmt.Sprintf("%s-%08d", x.runID, x.sequence), Run: x.runID, At: time.Now().UTC().Format(time.RFC3339), Plan: p.label(), Action: o.action, From: label(o.from), To: label(o.to), Path: o.name})
	if len(x.log) >= 256 {
		return x.flush(context.WithoutCancel(x.ctx))
	}
	return nil
}

// Keep full path history out of the polling endpoint. Commit in groups to
// avoid a separate SQLite sync for every small file on SD storage.
func (x *syncRun) flush(ctx context.Context) error {
	if len(x.log) == 0 {
		return nil
	}
	db, err := x.jobs.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO events(id,record) VALUES(?,?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range x.log {
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, err = stmt.ExecContext(ctx, r.ID, string(raw)); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err == nil {
		x.log = x.log[:0]
	}
	return err
}

// A settings export carries only a generation identifier. After a restore,
// divergent files remain conflicts unless this exact comparison is present.
// Older versions stored the map inline. Use it until the next successful run.
func (j *SyncJobs) loadAgreement(ctx context.Context, key string, a *agreement) error {
	if err := j.Folders.get(ctx, key, a); err != nil || a.Generation == "" {
		return err
	}
	a.Files = nil
	db, err := j.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return err
	}
	var raw []byte
	err = db.QueryRowContext(ctx, "SELECT paths FROM baselines WHERE plan=? AND generation=?", key, a.Generation).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, &a.Files)
}
func (j *SyncJobs) saveAgreement(ctx context.Context, key string, keys []string, files map[string]string) error {
	db, err := j.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(files)
	if err != nil {
		return err
	}
	ref := agreement{Keys: keys, Generation: rand.Text()}
	if err := j.Folders.put(ctx, key, ref); err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "INSERT OR REPLACE INTO baselines(plan,generation,paths) VALUES(?,?,?)", key, ref.Generation, raw)
	return err
}
