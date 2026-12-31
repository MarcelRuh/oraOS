package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Auftragszustände (§7).
const (
	JobQueued  = "queued"
	JobRunning = "running"
	JobDone    = "done"
	JobFailed  = "failed"
)

// Job ist ein Auftrag (alles, was länger als ~1 s dauert).
type Job struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	State      string          `json:"state"`
	Progress   float64         `json:"progress"`
	Message    string          `json:"message"`
	PlanID     string          `json:"planId,omitempty"`
	UserID     int64           `json:"-"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      string          `json:"error,omitempty"`
	CreatedAt  int64           `json:"createdAt"`
	StartedAt  int64           `json:"startedAt,omitempty"`
	FinishedAt int64           `json:"finishedAt,omitempty"`
}

const (
	jobStart = `id, kind, state, progress, message, COALESCE(plan_id, ''), COALESCE(user_id, 0), `
	jobEnd   = `, error, created_at, COALESCE(started_at, 0), COALESCE(finished_at, 0)`
	jobCols  = jobStart + "result" + jobEnd

	// Pfade fremder Kopieraufträge schon bei der Abfrage ausblenden.
	visibleResult = `CASE WHEN kind <> 'files.copy' THEN result
		WHEN user_id IS NULL OR user_id <= 0 OR user_id <> ? THEN '' `
	detailCols  = jobStart + visibleResult + `ELSE result END` + jobEnd
	summaryCols = jobStart + visibleResult + `WHEN json_valid(result)
		THEN json_remove(result, '$.copy.outcome') ELSE '' END` + jobEnd
)

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var result string
	err := row.Scan(&j.ID, &j.Kind, &j.State, &j.Progress, &j.Message, &j.PlanID, &j.UserID,
		&result, &j.Error, &j.CreatedAt, &j.StartedAt, &j.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if result != "" {
		j.Result = json.RawMessage(result)
	}
	return j, err
}

func nullable[T comparable](v T) any {
	var zero T
	if v == zero {
		return nil
	}
	return v
}

// CreateJob legt einen Auftrag im Zustand "queued" an.
func (s *Store) CreateJob(ctx context.Context, kind, planID string, userID int64) (Job, error) {
	return s.CreateJobWithResult(ctx, kind, planID, userID, nil)
}

// CreateJobWithResult speichert die Zuordnung zum Ziel bereits beim Anlegen.
// Auch eine Abfrage vor StartJob erhält so die vollständigen Auftragsdaten.
func (s *Store) CreateJobWithResult(ctx context.Context, kind, planID string, userID int64, initial json.RawMessage) (Job, error) {
	if len(initial) > 0 && !json.Valid(initial) {
		return Job{}, errors.New("store: Auftragsergebnis ist kein gültiges JSON")
	}
	if kind == "" {
		return Job{}, errors.New("store: Auftrag ohne Art")
	}
	return scanJob(s.db.QueryRowContext(ctx, `INSERT INTO jobs(id, kind, state, plan_id, user_id, result, created_at)
		VALUES (?, ?, 'queued', ?, ?, ?, unixepoch()) RETURNING `+jobCols,
		NewID(), kind, nullable(planID), nullable(userID), string(initial)))
}

// JobByID liest einen Auftrag.
func (s *Store) JobByID(ctx context.Context, id string) (Job, error) {
	return scanJob(s.db.QueryRowContext(ctx, "SELECT "+jobCols+" FROM jobs WHERE id = ?", id))
}

// VisibleJob liest Einzelheiten einer Kopie nur für den Auftraggeber.
func (s *Store) VisibleJob(ctx context.Context, id string, userID int64) (Job, error) {
	return scanJob(s.db.QueryRowContext(ctx, "SELECT "+detailCols+" FROM jobs WHERE id = ?", userID, id))
}

// JobSummaries lässt die oft große Liste kopierter Dateien in der Datenbank.
func (s *Store) JobSummaries(ctx context.Context, limit int, includeActive bool, userID int64) ([]Job, error) {
	return s.recentJobs(ctx, limit, includeActive, summaryCols, userID)
}

// ListJobs liefert die neuesten Aufträge.
func (s *Store) ListJobs(ctx context.Context, limit int) ([]Job, error) {
	return s.RecentJobs(ctx, limit, false)
}

// RecentJobs kann längere Aufträge auch jenseits der letzten Ergebnisse liefern.
func (s *Store) RecentJobs(ctx context.Context, limit int, includeActive bool) ([]Job, error) {
	return s.recentJobs(ctx, limit, includeActive, jobCols)
}

func (s *Store) recentJobs(ctx context.Context, limit int, includeActive bool, cols string, args ...any) ([]Job, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := "SELECT " + cols + " FROM jobs "
	const order = "ORDER BY created_at DESC, rowid DESC"
	if includeActive {
		q += "WHERE state IN ('queued','running') OR rowid IN (SELECT rowid FROM jobs " + order + " LIMIT ?) " + order
	} else {
		q += order + " LIMIT ?"
	}
	rows, err := s.db.QueryContext(ctx, q, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// StartJob setzt queued → running.
func (s *Store) StartJob(ctx context.Context, id string) error {
	return s.jobUpdate(ctx, `UPDATE jobs SET state = 'running', started_at = unixepoch()
		WHERE id = ? AND state = 'queued'`, id)
}

// JobProgress aktualisiert Fortschritt (0..1) und Meldung eines laufenden Auftrags.
func (s *Store) JobProgress(ctx context.Context, id string, progress float64, msg string) error {
	if progress < 0 {
		progress = 0
	}
	if progress > 1 {
		progress = 1
	}
	return s.jobUpdate(ctx, `UPDATE jobs SET progress = ?, message = ? WHERE id = ? AND state = 'running'`,
		progress, msg, id)
}

// FinishJob beendet einen laufenden Auftrag.
func (s *Store) FinishJob(ctx context.Context, id string, ok bool, result json.RawMessage, errText string) error {
	state, progress := JobDone, 1.0
	if !ok {
		state, progress = JobFailed, -1
	}
	res := ""
	if len(result) > 0 {
		if !json.Valid(result) {
			return errors.New("store: Auftragsergebnis ist kein gültiges JSON")
		}
		res = string(result)
	}
	// Bei Fehlern bleibt der letzte Fortschritt stehen (progress = -1 → unverändert).
	return s.jobUpdate(ctx, `UPDATE jobs SET state = ?, result = ?, error = ?, finished_at = unixepoch(),
		progress = CASE WHEN ? < 0 THEN progress ELSE ? END
		WHERE id = ? AND state IN ('queued', 'running')`, state, res, errText, progress, progress, id)
}

func (s *Store) jobUpdate(ctx context.Context, q string, args ...any) error {
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("store: Auftrag %v nicht im passenden Zustand", args[len(args)-1])
	}
	return nil
}

// ActiveJobs zählt wartende und laufende Aufträge.
func (s *Store) ActiveJobs(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE state IN ('queued', 'running')`).Scan(&n)
	return n, err
}

// InstallProgress schreibt Messwerte und Fortschritt gemeinsam. Späte
// Download-Meldungen dürfen abgeschlossene Aufträge nicht mehr ändern.
func (s *Store) InstallProgress(ctx context.Context, id string, p float64, msg string, data json.RawMessage) error {
	return s.measuredProgress(ctx, id, "app.install", p, msg, data)
}

func (s *Store) CopyProgress(ctx context.Context, id string, p float64, msg string, data json.RawMessage) error {
	return s.measuredProgress(ctx, id, "files.copy", p, msg, data)
}

func (s *Store) measuredProgress(ctx context.Context, id, kind string, p float64, msg string, data json.RawMessage) error {
	if !json.Valid(data) || p < 0 || p > 1 {
		return errors.New("ungültiger Auftragsfortschritt")
	}
	return s.jobUpdate(ctx, `UPDATE jobs SET progress = ?, message = ?, result = ? WHERE id = ? AND state = 'running' AND kind = ?`, p, msg, string(data), id, kind)
}
