// Package svc enthält gemeinsame Bausteine der Fachdienste (Speicher, Konten,
// Freigaben, Apps, System): verständliche Fehler, Audit-Einträge und die
// Erlaubnis für genau die Befehle, die ein Dienst ausführen will (Regel 6).
package svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/sysexec"
)

// Error ist ein Fehler mit verständlicher Meldung für die Oberfläche.
// Err (die technische Ursache) landet nur im Log.
type Error struct {
	Code    string
	Message string
	Status  int
	Err     error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Code + ": " + e.Message + ": " + e.Err.Error()
	}
	return e.Code + ": " + e.Message
}

func (e *Error) Unwrap() error { return e.Err }

// Bad meldet eine ungültige Eingabe (400).
func Bad(code, msg string) *Error {
	return &Error{Code: code, Message: msg, Status: http.StatusBadRequest}
}

// NotFound meldet etwas Unbekanntes (404).
func NotFound(code, msg string) *Error {
	return &Error{Code: code, Message: msg, Status: http.StatusNotFound}
}

// Conflict meldet einen Widerspruch zum aktuellen Zustand (409).
func Conflict(code, msg string) *Error {
	return &Error{Code: code, Message: msg, Status: http.StatusConflict}
}

// Forbidden meldet eine gesperrte Aktion (403).
func Forbidden(code, msg string) *Error {
	return &Error{Code: code, Message: msg, Status: http.StatusForbidden}
}

// Unavailable meldet einen vorübergehend nicht nutzbaren Dienst (503).
func Unavailable(code, msg string, err error) *Error {
	return &Error{Code: code, Message: msg, Status: http.StatusServiceUnavailable, Err: err}
}

// Internal verpackt eine technische Ursache (500).
func Internal(msg string, err error) *Error {
	if msg == "" {
		msg = "Da ist intern etwas schiefgelaufen. Details stehen im Systemprotokoll."
	}
	return &Error{Code: "internal", Message: msg, Status: http.StatusInternalServerError, Err: err}
}

// Failed verpackt einen fehlgeschlagenen Systembefehl. Bekannte Ursachen
// (fehlendes Programm, Abbruch) bleiben erkennbar.
func Failed(msg string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sysexec.ErrProgramMissing) || errors.Is(err, sysexec.ErrZFSUnavailable) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var se *Error
	if errors.As(err, &se) {
		return se
	}
	return Internal(msg, err)
}

// Exactly erlaubt genau die angegebenen Befehle (Prüfung für sysexec.WithOp).
func Exactly(cmds ...sysexec.Cmd) func(ctx context.Context, c sysexec.Cmd) error {
	return func(_ context.Context, c sysexec.Cmd) error {
		for _, w := range cmds {
			if c.Equal(w) {
				return nil
			}
		}
		return fmt.Errorf("%w: Befehl nicht freigegeben: %s", sysexec.ErrNoPermit, c.String())
	}
}

// Do führt einen einzelnen verändernden Befehl mit eigener Erlaubnis aus.
func Do(ctx context.Context, run sysexec.Runner, op string, c sysexec.Cmd) (sysexec.Result, error) {
	return run.Run(sysexec.WithOp(ctx, op, Exactly(c)), c)
}

// Audit schreibt einen Eintrag ins Audit-Protokoll. Fehler werden geloggt
// und zurückgegeben; der Aufrufer entscheidet, ob er abbricht.
func Audit(ctx context.Context, st *store.Store, log *slog.Logger, a plans.Actor, action, event string, detail any) error {
	if st == nil {
		return nil
	}
	b, err := json.Marshal(detail)
	if err == nil {
		_, err = st.AppendAudit(ctx, store.AuditEntry{
			UserID: a.UserID, UserName: a.UserName, IP: a.IP,
			Action: action, Event: event, Detail: b,
		})
	}
	if err != nil && log != nil {
		log.Error("Audit-Eintrag fehlgeschlagen", "action", action, "event", event, "err", err)
	}
	return err
}

// System ist der Akteur für Aufgaben, die orad selbst anstößt (Zeitplan).
var System = plans.Actor{UserName: "system", IP: "-"}

// Publisher verteilt Ereignisse an verbundene Oberflächen (WebSocket).
type Publisher interface {
	Publish(kind string, data any)
}

// Publish ruft p.Publish auf, wenn p gesetzt ist.
func Publish(p Publisher, kind string, data any) {
	if p != nil {
		p.Publish(kind, data)
	}
}
