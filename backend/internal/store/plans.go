package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Planzustände.
const (
	PlanReady     = "ready"
	PlanRunning   = "running"
	PlanDone      = "done"
	PlanFailed    = "failed"
	PlanCancelled = "cancelled"
)

// ErrPlanNotReady: Plan abgelaufen, schon gestartet, gehört zu einer anderen
// Sitzung oder existiert nicht (Regel 2: genau 1 geänderte Zeile, sonst Abbruch).
var ErrPlanNotReady = errors.New("Plan ist abgelaufen, wurde schon ausgeführt oder gehört nicht zu dieser Sitzung")

// Plan ist ein gespeicherter Trockenlauf. Params, Summary, Commands und
// Fingerprints sind rohes JSON – der Inhalt gehört dem Paket plans; store
// speichert ihn nur unverändert.
type Plan struct {
	ID           string
	Action       string
	Params       json.RawMessage
	Summary      json.RawMessage
	Commands     json.RawMessage
	Fingerprints json.RawMessage
	Locks        []string
	ConfirmText  string
	State        string
	SessionID    int64
	UserID       int64
	JobID        string
	Error        string
	CreatedAt    int64
	ExpiresAt    int64
	StartedAt    int64
	FinishedAt   int64
}

// CreatePlan speichert einen Plan im Zustand "ready". ttlSecs: Gültigkeit.
// ID, CreatedAt und ExpiresAt werden gesetzt.
func (s *Store) CreatePlan(ctx context.Context, p *Plan, ttlSecs int64) error {
	if p.Action == "" || p.ConfirmText == "" || ttlSecs <= 0 || p.SessionID == 0 || p.UserID == 0 {
		return errors.New("store: Plan unvollständig")
	}
	for _, raw := range []json.RawMessage{p.Params, p.Summary, p.Commands, p.Fingerprints} {
		if !json.Valid(raw) {
			return errors.New("store: Plan enthält ungültiges JSON")
		}
	}
	locks, err := json.Marshal(nonNil(p.Locks))
	if err != nil {
		return err
	}
	p.ID = NewID()
	p.State = PlanReady
	return s.db.QueryRowContext(ctx, `INSERT INTO plans
		(id, action, params, summary, commands, fingerprints, locks, confirm_text, state,
		 session_id, user_id, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'ready', ?, ?, unixepoch(), unixepoch() + ?)
		RETURNING created_at, expires_at`,
		p.ID, p.Action, string(p.Params), string(p.Summary), string(p.Commands),
		string(p.Fingerprints), string(locks), p.ConfirmText, p.SessionID, p.UserID, ttlSecs).
		Scan(&p.CreatedAt, &p.ExpiresAt)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

const planCols = `id, action, params, summary, commands, fingerprints, locks, confirm_text, state,
	COALESCE(session_id, 0), user_id, COALESCE(job_id, ''), error, created_at, expires_at,
	COALESCE(started_at, 0), COALESCE(finished_at, 0)`

func scanPlan(row interface{ Scan(...any) error }) (Plan, error) {
	var p Plan
	var params, summary, cmds, fps, locks string
	err := row.Scan(&p.ID, &p.Action, &params, &summary, &cmds, &fps, &locks, &p.ConfirmText,
		&p.State, &p.SessionID, &p.UserID, &p.JobID, &p.Error, &p.CreatedAt, &p.ExpiresAt,
		&p.StartedAt, &p.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Plan{}, ErrNotFound
	}
	if err != nil {
		return Plan{}, err
	}
	p.Params, p.Summary, p.Commands, p.Fingerprints =
		json.RawMessage(params), json.RawMessage(summary), json.RawMessage(cmds), json.RawMessage(fps)
	if err := json.Unmarshal([]byte(locks), &p.Locks); err != nil {
		return Plan{}, fmt.Errorf("store: Plan %s: Sperren: %w", p.ID, err)
	}
	return p, nil
}

// PlanByID liest einen Plan.
func (s *Store) PlanByID(ctx context.Context, id string) (Plan, error) {
	return scanPlan(s.db.QueryRowContext(ctx, "SELECT "+planCols+" FROM plans WHERE id = ?", id))
}

// ClaimPlan übernimmt einen Plan atomar (Regel 2):
//
//	UPDATE plans SET state='running' WHERE id=? AND state='ready' AND expires_at > unixepoch()
//
// zusätzlich gebunden an die Sitzung. Genau eine Zeile muss sich ändern,
// sonst ErrPlanNotReady. Der zurückgegebene Plan ist der gespeicherte Stand.
func (s *Store) ClaimPlan(ctx context.Context, id string, sessionID int64) (Plan, error) {
	var p Plan
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE plans SET state = 'running', started_at = unixepoch()
			WHERE id = ? AND session_id = ? AND state = 'ready' AND expires_at > unixepoch()`, id, sessionID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrPlanNotReady
		}
		p, err = scanPlan(tx.QueryRowContext(ctx, "SELECT "+planCols+" FROM plans WHERE id = ?", id))
		return err
	})
	return p, err
}

// SetPlanJob verknüpft den laufenden Plan mit seinem Auftrag.
func (s *Store) SetPlanJob(ctx context.Context, planID, jobID string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE plans SET job_id = ? WHERE id = ?", jobID, planID)
	return err
}

// FinishPlan setzt einen laufenden Plan auf done bzw. failed.
func (s *Store) FinishPlan(ctx context.Context, id string, ok bool, errText string) error {
	state := PlanDone
	if !ok {
		state = PlanFailed
	}
	res, err := s.db.ExecContext(ctx, `UPDATE plans SET state = ?, error = ?, finished_at = unixepoch()
		WHERE id = ? AND state = 'running'`, state, errText, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("store: Plan %s läuft nicht", id)
	}
	return nil
}

// CancelPlan verwirft einen noch nicht gestarteten Plan der Sitzung.
func (s *Store) CancelPlan(ctx context.Context, id string, sessionID int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE plans SET state = 'cancelled', finished_at = unixepoch()
		WHERE id = ? AND session_id = ? AND state = 'ready'`, id, sessionID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrPlanNotReady
	}
	return nil
}

// FailInterrupted setzt beim Start alle Pläne und Aufträge, die beim letzten
// Lauf noch liefen, auf "failed" – sie werden nie automatisch wiederholt.
// Liefert die IDs der betroffenen Pläne (für das Audit-Log).
func (s *Store) FailInterrupted(ctx context.Context) ([]string, error) {
	var ids []string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id FROM plans WHERE state = 'running' ORDER BY id")
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		const msg = "orad wurde während der Ausführung beendet"
		if _, err := tx.ExecContext(ctx, `UPDATE plans SET state = 'failed', error = ?, finished_at = unixepoch()
			WHERE state = 'running'`, msg); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE jobs SET state = 'failed', error = ?, finished_at = unixepoch()
			WHERE state IN ('queued', 'running')`, msg)
		return err
	})
	return ids, err
}
