package api

import (
	"encoding/json"
	"time"

	"oraos/internal/store"
)

// Antwortformate. Die Datenbank speichert Unix-Sekunden; nach außen gehen
// Zeiten als RFC 3339 in UTC (§14).

func rfc3339(unix int64) string {
	if unix <= 0 {
		return ""
	}
	return time.Unix(unix, 0).UTC().Format(time.RFC3339)
}

type userDTO struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
	Lang string `json:"lang"`
}

func toUser(u store.User) userDTO {
	return userDTO{ID: u.ID, Name: u.Name, Role: u.Role, Lang: u.Lang}
}

type sessionDTO struct {
	User      userDTO `json:"user"`
	CSRFToken string  `json:"csrfToken"`
	ExpiresAt string  `json:"expiresAt"` // spätestes Ende (ohne Inaktivität)
	IdleSecs  int64   `json:"idleSeconds"`
}

func toSession(s store.Session) sessionDTO {
	return sessionDTO{User: toUser(s.User), CSRFToken: s.CSRFToken,
		ExpiresAt: rfc3339(s.ExpiresAt), IdleSecs: s.IdleSecs}
}

type jobDTO struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	State      string          `json:"state"`
	Progress   float64         `json:"progress"`
	Message    string          `json:"message"`
	PlanID     string          `json:"planId,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      string          `json:"error,omitempty"`
	CreatedAt  string          `json:"createdAt"`
	StartedAt  string          `json:"startedAt,omitempty"`
	FinishedAt string          `json:"finishedAt,omitempty"`
}

func toJob(j store.Job) jobDTO {
	return jobDTO{ID: j.ID, Kind: j.Kind, State: j.State, Progress: j.Progress,
		Message: j.Message, PlanID: j.PlanID, Result: j.Result, Error: j.Error,
		CreatedAt: rfc3339(j.CreatedAt), StartedAt: rfc3339(j.StartedAt),
		FinishedAt: rfc3339(j.FinishedAt)}
}

type auditDTO struct {
	ID       int64           `json:"id"`
	At       string          `json:"at"`
	UserID   int64           `json:"userId,omitempty"`
	UserName string          `json:"userName"`
	IP       string          `json:"ip"`
	Action   string          `json:"action"`
	Event    string          `json:"event"`
	PlanID   string          `json:"planId,omitempty"`
	Detail   json.RawMessage `json:"detail,omitempty"`
	Hash     string          `json:"hash"`
}

func toAudit(e store.AuditEntry) auditDTO {
	d := e.Detail
	if len(d) == 0 {
		d = nil
	}
	return auditDTO{ID: e.ID, At: rfc3339(e.At), UserID: e.UserID, UserName: e.UserName,
		IP: e.IP, Action: e.Action, Event: e.Event, PlanID: e.PlanID, Detail: d, Hash: e.Hash}
}
