package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// AuditEntry ist ein Eintrag im Audit-Log (Regel 2). Das Log ist nur
// anhängend (Trigger verbieten UPDATE/DELETE) und bildet eine Hash-Kette:
// Jeder Eintrag enthält den Hash des vorherigen.
type AuditEntry struct {
	ID       int64           `json:"id"`
	At       int64           `json:"at"`
	UserID   int64           `json:"userId,omitempty"`
	UserName string          `json:"userName"`
	IP       string          `json:"ip"`
	Action   string          `json:"action"`
	Event    string          `json:"event"`
	PlanID   string          `json:"planId,omitempty"`
	Detail   json.RawMessage `json:"detail"`
	PrevHash string          `json:"prevHash"`
	Hash     string          `json:"hash"`
}

// GenesisHash ist der "vorherige Hash" des ersten Eintrags.
var GenesisHash = strings.Repeat("0", 64)

// MaxAuditDetail begrenzt die Größe eines Eintrags; Ausgaben von Befehlen
// müssen vorher gekürzt werden.
const MaxAuditDetail = 256 << 10

// ErrAuditChain: Die Hash-Kette ist unterbrochen (Eintrag verändert oder
// gelöscht).
var ErrAuditChain = errors.New("Audit-Log: Hash-Kette unterbrochen")

// auditHash berechnet den Hash eines Eintrags. Alle Felder außer Hash gehen
// ein, Detail als exakt gespeicherte Zeichenkette.
func auditHash(e AuditEntry) string {
	in := struct {
		ID       int64  `json:"id"`
		At       int64  `json:"at"`
		UserID   int64  `json:"userId"`
		UserName string `json:"userName"`
		IP       string `json:"ip"`
		Action   string `json:"action"`
		Event    string `json:"event"`
		PlanID   string `json:"planId"`
		Detail   string `json:"detail"`
		PrevHash string `json:"prevHash"`
	}{e.ID, e.At, e.UserID, e.UserName, e.IP, e.Action, e.Event, e.PlanID, string(e.Detail), e.PrevHash}
	b, err := json.Marshal(in)
	if err != nil {
		panic("store: auditHash: " + err.Error()) // nur Strings und Zahlen – kann nicht scheitern
	}
	sum := sha256.Sum256(append([]byte("oraos-audit-v1\n"), b...))
	return hex.EncodeToString(sum[:])
}

// AppendAudit hängt einen Eintrag an. Gesetzt werden ID, At, PrevHash und
// Hash; Detail muss gültiges JSON sein (leer = {}). Jeder Eintrag geht
// zusätzlich ins Journal (Logger von orad).
func (s *Store) AppendAudit(ctx context.Context, e AuditEntry) (AuditEntry, error) {
	if e.Action == "" || e.Event == "" {
		return AuditEntry{}, errors.New("store: Audit-Eintrag ohne Aktion/Ereignis")
	}
	if len(e.Detail) == 0 {
		e.Detail = json.RawMessage("{}")
	}
	if !json.Valid(e.Detail) {
		return AuditEntry{}, errors.New("store: Audit-Detail ist kein gültiges JSON")
	}
	if len(e.Detail) > MaxAuditDetail {
		return AuditEntry{}, fmt.Errorf("store: Audit-Detail zu groß (%d Bytes)", len(e.Detail))
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var lastID int64
		var lastHash string
		err := tx.QueryRowContext(ctx, "SELECT id, hash FROM audit_log ORDER BY id DESC LIMIT 1").Scan(&lastID, &lastHash)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			lastHash = GenesisHash
		case err != nil:
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT unixepoch()").Scan(&e.At); err != nil {
			return err
		}
		e.ID = lastID + 1
		e.PrevHash = lastHash
		e.Hash = auditHash(e)
		var uid any
		if e.UserID != 0 {
			uid = e.UserID
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO audit_log
			(id, at, user_id, user_name, ip, action, event, plan_id, detail, prev_hash, hash)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			e.ID, e.At, uid, e.UserName, e.IP, e.Action, e.Event, e.PlanID, string(e.Detail), e.PrevHash, e.Hash)
		return err
	})
	if err != nil {
		// Auch ein gescheiterter Eintrag gehört ins Journal.
		s.log.Error("AUDIT (nicht gespeichert)", "action", e.Action, "event", e.Event,
			"plan", e.PlanID, "user", e.UserName, "ip", e.IP, "detail", string(e.Detail), "err", err)
		return AuditEntry{}, fmt.Errorf("store: Audit-Eintrag: %w", err)
	}
	s.log.Info("AUDIT", "id", e.ID, "action", e.Action, "event", e.Event, "plan", e.PlanID,
		"user", e.UserName, "ip", e.IP, "detail", string(e.Detail), "hash", e.Hash)
	return e, nil
}

const auditCols = "id, at, COALESCE(user_id, 0), user_name, ip, action, event, plan_id, detail, prev_hash, hash"

func scanAudit(row interface{ Scan(...any) error }) (AuditEntry, error) {
	var e AuditEntry
	var detail string
	err := row.Scan(&e.ID, &e.At, &e.UserID, &e.UserName, &e.IP, &e.Action, &e.Event, &e.PlanID,
		&detail, &e.PrevHash, &e.Hash)
	e.Detail = json.RawMessage(detail)
	return e, err
}

// AuditList liefert bis zu limit Einträge, neueste zuerst; beforeID > 0
// blättert zurück.
func (s *Store) AuditList(ctx context.Context, beforeID int64, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if beforeID <= 0 {
		beforeID = 1 << 62
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+auditCols+
		" FROM audit_log WHERE id < ? ORDER BY id DESC LIMIT ?", beforeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		e, err := scanAudit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// VerifyAudit prüft die ganze Kette. Liefert die Zahl geprüfter Einträge;
// bei einem Bruch ErrAuditChain mit der ID des ersten fehlerhaften Eintrags.
// Hinweis: Das Abschneiden am Ende der Kette erkennt nur der Abgleich mit
// dem Journal, in das jeder Eintrag zusätzlich geht.
func (s *Store) VerifyAudit(ctx context.Context) (int64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+auditCols+" FROM audit_log ORDER BY id")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	prev := GenesisHash
	var n int64
	for rows.Next() {
		e, err := scanAudit(rows)
		if err != nil {
			return n, err
		}
		n++
		if e.ID != n {
			return n, fmt.Errorf("%w: Eintrag %d fehlt", ErrAuditChain, n)
		}
		if e.PrevHash != prev || auditHash(e) != e.Hash {
			return n, fmt.Errorf("%w: Eintrag %d verändert", ErrAuditChain, e.ID)
		}
		prev = e.Hash
	}
	return n, rows.Err()
}
