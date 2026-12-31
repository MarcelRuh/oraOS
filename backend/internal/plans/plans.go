// Package plans setzt Regel 2 um: Jede zerstörerische Aktion läuft als
// Trockenlauf (Plan) → Bestätigung durch Eintippen → Ausführung genau der
// gezeigten Befehle, mit erneuter Prüfung unter Sperre und Audit-Log
// (ARCHITECTURE.md §4).
package plans

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"oraos/internal/disks"
	"oraos/internal/mdraid"
	"oraos/internal/single"
	"oraos/internal/store"
	"oraos/internal/sysexec"
)

// DefaultTTL ist die Gültigkeit einer Vorschau.
const DefaultTTL = 10 * time.Minute

// prepareTimeout begrenzt die Nachprüfung unter der Sperre.
const prepareTimeout = 2 * time.Minute

// auditOutputMax kürzt stdout/stderr eines Befehls im Audit-Log.
const auditOutputMax = 4096

// DiskScanner liest Platten ein und baut die Prüfung vor jedem Befehl.
// *disks.Scanner erfüllt es.
type DiskScanner interface {
	Scan(ctx context.Context) (*disks.Inventory, error)
	Identify(ctx context.Context) (*disks.Inventory, error)
	PermitCheck(fps []disks.Fingerprint) func(ctx context.Context, c sysexec.Cmd) error
}

// Actor ist die angemeldete Person, die eine Aktion auslöst.
type Actor struct {
	UserID    int64
	UserName  string
	SessionID int64
	IP        string
	Admin     bool
}

// Service erstellt und führt Pläne aus.
type Service struct {
	RAID    *mdraid.Manager
	Single  *single.Manager
	Store   *store.Store
	Disks   DiskScanner
	Run     sysexec.Runner
	Log     *slog.Logger
	TTL     time.Duration // 0 = DefaultTTL
	DevMode bool
	// MountpointBusy meldet, ob ein Einhängepunkt schon belegt ist
	// (nil = Ordner existiert und ist nicht leer).
	MountpointBusy func(path string) (bool, error)
	// OnJob wird nach jeder Änderung eines Auftrags aufgerufen (optional).
	OnJob func(store.Job)
	// InUse nennt Gründe, warum ein Pool oder Dataset noch verwendet wird
	// (Freigaben, Apps). nil = nichts bekannt.
	InUse func(ctx context.Context, target string) []string
	// AppInfo liefert die Daten einer installierten App (für app.remove).
	AppInfo func(ctx context.Context, id string) (AppRef, error)
	// AfterSuccess räumt nach einem erfolgreichen Plan auf (Datenbank,
	// Ordner). Fehler werden protokolliert und als Hinweis gemeldet.
	AfterSuccess func(ctx context.Context, p store.Plan) error

	locks   lockTable
	wg      sync.WaitGroup
	mu      sync.Mutex
	closing bool
}

// Preview ist die Vorschau eines Plans für Oberfläche und API.
type Preview struct {
	ID          string              `json:"id"`
	Action      string              `json:"action"`
	State       string              `json:"state"`
	Summary     json.RawMessage     `json:"summary"`
	Commands    [][]string          `json:"commands"`
	ConfirmText string              `json:"confirmText"`
	ConfirmKind string              `json:"confirmKind"`
	Disks       []disks.Fingerprint `json:"disks"`
	CreatedAt   time.Time           `json:"createdAt"`
	ExpiresAt   time.Time           `json:"expiresAt"`
	JobID       string              `json:"jobId,omitempty"`
	Error       string              `json:"error,omitempty"`
}

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

func (s *Service) ttl() time.Duration {
	if s.TTL <= 0 {
		return DefaultTTL
	}
	return s.TTL
}

func (s *Service) mountpointBusy(path string) (bool, error) {
	if s.MountpointBusy != nil {
		return s.MountpointBusy(path)
	}
	return dirBusy(path)
}

// dirBusy: fehlt der Ordner oder ist er leer, ist er frei.
func dirBusy(path string) (bool, error) {
	ents, err := os.ReadDir(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	return len(ents) > 0, nil
}

// confirmKind sagt der Oberfläche, was eingetippt werden muss.
func confirmKind(action string) string {
	switch action {
	case ActionPoolCreate, ActionPoolDestroy, ActionPoolExpand:
		return "pool"
	case ActionPoolReplace, ActionDiskCreate:
		return "serial"
	case ActionRaidCreate, ActionDatasetDestroy, ActionSnapshotRollback, ActionSnapshotDestroy, ActionAppRemove:
		return "name"
	}
	return "text"
}

func toPreview(p store.Plan) (*Preview, error) {
	cmds, fps, err := decodePlan(p)
	if err != nil {
		return nil, err
	}
	state := p.State
	if state == store.PlanReady && expired(p) {
		state = "expired"
	}
	out := &Preview{
		ID: p.ID, Action: p.Action, State: state, Summary: p.Summary,
		Commands: argv(cmds), ConfirmText: p.ConfirmText, ConfirmKind: confirmKind(p.Action),
		Disks: fps, CreatedAt: time.Unix(p.CreatedAt, 0).UTC(), ExpiresAt: time.Unix(p.ExpiresAt, 0).UTC(),
		JobID: p.JobID, Error: p.Error,
	}
	return out, nil
}

// expired ist nur eine Vorabprüfung; maßgeblich ist ClaimPlan in SQLite.
func expired(p store.Plan) bool { return p.ExpiresAt <= time.Now().Unix() }

func decodePlan(p store.Plan) ([]sysexec.Cmd, []disks.Fingerprint, error) {
	var cmds []sysexec.Cmd
	if err := json.Unmarshal(p.Commands, &cmds); err != nil {
		return nil, nil, fmt.Errorf("Plan %s: Befehle: %w", p.ID, err)
	}
	if len(cmds) == 0 {
		return nil, nil, fmt.Errorf("Plan %s enthält keine Befehle", p.ID)
	}
	var fps []disks.Fingerprint
	if err := json.Unmarshal(p.Fingerprints, &fps); err != nil {
		return nil, nil, fmt.Errorf("Plan %s: Fingerabdrücke: %w", p.ID, err)
	}
	return cmds, fps, nil
}

// argv: Befehle so, wie sie ausgeführt werden (Pfad + Argumente).
func argv(cmds []sysexec.Cmd) [][]string {
	out := make([][]string, 0, len(cmds))
	for _, c := range cmds {
		path, _ := c.Program().Path()
		out = append(out, append([]string{path}, c.Args()...))
	}
	return out
}

func cmdStrings(cmds []sysexec.Cmd) []string {
	out := make([]string, len(cmds))
	for i, c := range cmds {
		out[i] = c.String()
	}
	return out
}

// planFor liest einen Plan, der der Person gehört (sonst "nicht gefunden",
// damit fremde Plan-IDs nichts verraten).
func (s *Service) planFor(ctx context.Context, a Actor, id string) (store.Plan, error) {
	if !store.ValidID(id) {
		return store.Plan{}, errNotFound()
	}
	p, err := s.Store.PlanByID(ctx, id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return store.Plan{}, errNotFound()
	case err != nil:
		return store.Plan{}, errInternal(err)
	case p.UserID != a.UserID:
		return store.Plan{}, errNotFound()
	}
	return p, nil
}

// Get liefert einen eigenen Plan.
func (s *Service) Get(ctx context.Context, a Actor, id string) (*Preview, error) {
	if !a.Admin {
		return nil, errForbidden()
	}
	p, err := s.planFor(ctx, a, id)
	if err != nil {
		return nil, err
	}
	pv, err := toPreview(p)
	if err != nil {
		return nil, errInternal(err)
	}
	return pv, nil
}

// Cancel verwirft einen noch nicht gestarteten Plan der eigenen Sitzung.
func (s *Service) Cancel(ctx context.Context, a Actor, id string) error {
	if !a.Admin {
		return errForbidden()
	}
	p, err := s.planFor(ctx, a, id)
	if err != nil {
		return err
	}
	if p.SessionID != a.SessionID {
		return errNotFound()
	}
	if err := s.Store.CancelPlan(ctx, id, a.SessionID); err != nil {
		if errors.Is(err, store.ErrPlanNotReady) {
			return errNotReady(err)
		}
		return errInternal(err)
	}
	_ = s.audit(ctx, a, p.Action, "cancelled", p.ID, map[string]any{})
	return nil
}

// Execute führt einen Plan aus (Regel 2, Schritt 2). Es prüft synchron und
// startet die Befehle dann als Auftrag; der Auftrag wird zurückgegeben
// (API: 202 + Job-ID).
func (s *Service) Execute(ctx context.Context, a Actor, id, confirm string) (store.Job, error) {
	// 1. Rolle, eigene Sitzung, Bestätigung exakt.
	if !a.Admin {
		return store.Job{}, errForbidden()
	}
	p, err := s.planFor(ctx, a, id)
	if err != nil {
		return store.Job{}, err
	}
	if p.SessionID != a.SessionID {
		return store.Job{}, errNotFound()
	}
	if p.State != store.PlanReady || expired(p) {
		return store.Job{}, errNotReady(nil)
	}
	if subtle.ConstantTimeCompare([]byte(confirm), []byte(p.ConfirmText)) != 1 {
		_ = s.audit(ctx, a, p.Action, "rejected", p.ID, map[string]any{"code": CodeConfirmMismatch})
		return store.Job{}, newErr(CodeConfirmMismatch, http.StatusBadRequest,
			"Die Eingabe stimmt nicht. Bitte genau „"+p.ConfirmText+"“ eintippen.", nil)
	}
	if s.isClosing() {
		return store.Job{}, newErr(CodeBusy, http.StatusServiceUnavailable, "oraOS wird gerade beendet.", nil)
	}

	// 2. Atomar übernehmen – ab hier ist der Plan verbraucht.
	p, err = s.Store.ClaimPlan(ctx, id, a.SessionID)
	if errors.Is(err, store.ErrPlanNotReady) {
		return store.Job{}, errNotReady(err)
	}
	if err != nil {
		return store.Job{}, errInternal(err)
	}
	// Ein Abbruch der HTTP-Anfrage darf einen übernommenen Plan nicht in
	// einem halben Zustand lassen.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), prepareTimeout)
	defer cancel()

	cmds, fps, err := decodePlan(p)
	if err != nil {
		return s.abort(ctx, a, p, "", errInternal(err))
	}
	// 3. Sperren je Platte und Pool.
	if !s.locks.tryLock(p.ID, p.Locks) {
		return s.abort(ctx, a, p, "", errBusy())
	}
	// 4. Unter der Sperre erneut prüfen.
	if e := s.recheck(ctx, p, cmds, fps); e != nil {
		return s.abort(ctx, a, p, "", e)
	}
	// 5. Auftrag anlegen, Audit "gestartet", Befehle im Hintergrund.
	job, err := s.Store.CreateJob(ctx, p.Action, p.ID, a.UserID)
	if err != nil {
		return s.abort(ctx, a, p, "", errInternal(err))
	}
	if err := s.Store.SetPlanJob(ctx, p.ID, job.ID); err != nil {
		return s.abort(ctx, a, p, job.ID, errInternal(err))
	}
	if err := s.audit(ctx, a, p.Action, "started", p.ID, map[string]any{
		"jobId": job.ID, "commands": cmdStrings(cmds), "disks": fps,
	}); err != nil {
		return s.abort(ctx, a, p, job.ID, errInternal(err))
	}
	if !s.begin() {
		return s.abort(ctx, a, p, job.ID, newErr(CodeBusy, http.StatusServiceUnavailable, "oraOS wird gerade beendet.", nil))
	}
	go s.run(a, p, job.ID, cmds, fps)
	return job, nil
}

// abort beendet einen übernommenen Plan als fehlgeschlagen.
func (s *Service) abort(ctx context.Context, a Actor, p store.Plan, jobID string, e *Error) (store.Job, error) {
	s.locks.unlock(p.ID, p.Locks)
	if err := s.Store.FinishPlan(ctx, p.ID, false, e.Message); err != nil {
		s.log().Error("Plan konnte nicht beendet werden", "plan", p.ID, "err", err)
	}
	if jobID != "" {
		if err := s.Store.FinishJob(ctx, jobID, false, nil, e.Message); err != nil {
			s.log().Error("Auftrag konnte nicht beendet werden", "job", jobID, "err", err)
		}
		s.notify(ctx, jobID)
	}
	detail := map[string]any{"code": e.Code, "error": e.Message}
	if e.Err != nil {
		detail["cause"] = e.Err.Error()
	}
	_ = s.audit(ctx, a, p.Action, "failed", p.ID, detail)
	return store.Job{}, e
}

func (s *Service) recheck(ctx context.Context, p store.Plan, cmds []sysexec.Cmd, fps []disks.Fingerprint) *Error {
	switch p.Action {
	case ActionRaidCreate:
		return s.recheckRAID(ctx, p, cmds, fps)
	case ActionDiskCreate:
		return s.recheckSingle(ctx, p, cmds, fps, false)
	case ActionPoolCreate:
		return s.recheckPoolCreate(ctx, p, cmds, fps)
	case ActionPoolDestroy:
		return s.recheckPoolDestroy(ctx, p, fps)
	case ActionPoolReplace:
		return s.recheckPoolReplace(ctx, p, cmds, fps)
	case ActionPoolExpand:
		return s.recheckPoolExpand(ctx, p, cmds, fps)
	case ActionDatasetDestroy:
		return s.recheckDatasetDestroy(ctx, p)
	case ActionSnapshotRollback, ActionSnapshotDestroy:
		return s.recheckSnapshot(ctx, p)
	case ActionAppRemove:
		return s.recheckAppRemove(ctx, p)
	}
	return errInternal(fmt.Errorf("unbekannte Aktion %q", p.Action))
}

// run führt die Befehle eines Plans aus. Vor jedem verändernden Befehl
// prüft sysexec über die Freigabe Regel 1 und 4 erneut.
func (s *Service) run(a Actor, p store.Plan, jobID string, cmds []sysexec.Cmd, fps []disks.Fingerprint) {
	defer s.wg.Done()
	defer s.locks.unlock(p.ID, p.Locks)
	ctx := context.Background()
	if err := s.Store.StartJob(ctx, jobID); err != nil {
		s.log().Error("Auftrag konnte nicht gestartet werden", "job", jobID, "err", err)
	}
	s.notify(ctx, jobID)
	check := s.permitCheck(fps, planPool(p))
	if p.Action == ActionRaidCreate {
		check = s.raidPermit(p, cmds, fps)
	}
	if p.Action == ActionDiskCreate {
		original := check
		check = func(ctx context.Context, cmd sysexec.Cmd) error {
			if err := original(ctx, cmd); err != nil {
				return err
			}
			// A new filesystem may have appeared since the plan was confirmed.
			if e := s.recheckSingle(ctx, p, cmds, fps, cmd.Program() == sysexec.Mke2fs); e != nil {
				return e
			}
			return nil
		}
	}
	pctx := sysexec.WithPermit(ctx, sysexec.Permit{PlanID: p.ID, Check: check})

	var failure *Error
	for i, c := range cmds {
		if err := s.Store.JobProgress(ctx, jobID, float64(i)/float64(len(cmds)), progressText(c)); err != nil {
			s.log().Warn("Fortschritt nicht gespeichert", "job", jobID, "err", err)
		}
		s.notify(ctx, jobID)
		start := time.Now()
		res, err := s.Run.Run(pctx, c)
		detail := map[string]any{
			"index": i, "command": c.String(), "exitCode": res.ExitCode,
			"durationMs": time.Since(start).Milliseconds(),
			"stdout":     clip(res.Stdout, auditOutputMax), "stderr": clip(res.Stderr, auditOutputMax),
		}
		if err != nil {
			detail["error"] = err.Error()
		}
		if aerr := s.audit(ctx, a, p.Action, "command", p.ID, detail); aerr != nil {
			failure = newErr(CodeInternal, http.StatusInternalServerError,
				"Das Audit-Log ist nicht beschreibbar. Die Ausführung wurde angehalten.", aerr)
			break
		}
		if err != nil {
			failure = commandError(c, err)
			break
		}
	}

	if failure == nil && p.Action == ActionRaidCreate {
		failure = s.attachRAID(p)
	}
	if failure == nil && p.Action == ActionDiskCreate {
		failure = s.attachSingle(p)
	}
	if failure == nil {
		result := planResult(p)
		if s.AfterSuccess != nil {
			if err := s.AfterSuccess(ctx, p); err != nil {
				s.log().Warn("Aufräumen nach Plan unvollständig", "plan", p.ID, "action", p.Action, "err", err)
				result = withWarning(result, "Die Aktion war erfolgreich, beim Aufräumen gab es aber ein Problem. Details stehen im Protokoll.")
			}
		}
		if err := s.Store.FinishPlan(ctx, p.ID, true, ""); err != nil {
			s.log().Error("Plan konnte nicht beendet werden", "plan", p.ID, "err", err)
		}
		if err := s.Store.FinishJob(ctx, jobID, true, result, ""); err != nil {
			s.log().Error("Auftrag konnte nicht beendet werden", "job", jobID, "err", err)
		}
		_ = s.audit(ctx, a, p.Action, "done", p.ID, map[string]any{"jobId": jobID, "result": result})
	} else {
		if err := s.Store.FinishPlan(ctx, p.ID, false, failure.Message); err != nil {
			s.log().Error("Plan konnte nicht beendet werden", "plan", p.ID, "err", err)
		}
		if err := s.Store.FinishJob(ctx, jobID, false, nil, failure.Message); err != nil {
			s.log().Error("Auftrag konnte nicht beendet werden", "job", jobID, "err", err)
		}
		_ = s.audit(ctx, a, p.Action, "failed", p.ID, map[string]any{
			"jobId": jobID, "code": failure.Code, "error": failure.Message,
		})
	}
	s.notify(ctx, jobID)
}

// commandError übersetzt den Fehler eines Befehls für Menschen.
func commandError(c sysexec.Cmd, err error) *Error {
	switch {
	case errors.Is(err, disks.ErrChanged):
		return newErr(CodeDiskChanged, http.StatusConflict, disks.ErrChanged.Error(), err)
	case errors.Is(err, disks.ErrNotAvailable), errors.Is(err, disks.ErrUnknownDisk):
		return newErr(CodeDiskNotAvailable, http.StatusConflict,
			"Eine Platte ist nicht mehr frei verwendbar. Es wurde nichts weiter ausgeführt.", err)
	}
	var ee *sysexec.ExitError
	if errors.As(err, &ee) {
		msg := strings.TrimSpace(ee.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("Exit-Code %d", ee.Code)
		}
		return newErr(CodeInternal, http.StatusInternalServerError,
			fmt.Sprintf("„%s“ ist fehlgeschlagen: %s", c.Program(), clip([]byte(msg), 300)), err)
	}
	return newErr(CodeInternal, http.StatusInternalServerError,
		fmt.Sprintf("„%s“ konnte nicht ausgeführt werden: %s", c.Program(), err), err)
}

func progressText(c sysexec.Cmd) string {
	args := c.Args()
	switch c.Program() {
	case sysexec.Wipefs:
		if d := c.Devices(); len(d) > 0 {
			return "Alte Daten werden gelöscht: " + d[0].Name()
		}
	case sysexec.Mdadm:
		return "Linux-RAID wird angelegt …"
	case sysexec.Mke2fs:
		return "Laufwerk wird mit ext4 formatiert …"
	case sysexec.Udevadm:
		return "Warte auf das System …"
	case sysexec.Zpool:
		if len(args) > 0 {
			switch args[0] {
			case "create":
				return "Speicher wird angelegt …"
			case "destroy":
				return "Speicher wird gelöscht …"
			case "replace":
				return "Platte wird getauscht …"
			case "attach", "add":
				return "Speicher wird erweitert …"
			}
		}
	case sysexec.Zfs:
		if len(args) > 0 {
			switch args[0] {
			case "destroy":
				return "Wird gelöscht …"
			case "rollback":
				return "Wird zurückgesetzt …"
			}
		}
	case sysexec.Docker:
		return "App wird gestoppt …"
	}
	return string(c.Program()) + " …"
}

// planResult ist das Ergebnis eines erfolgreichen Auftrags.
func planResult(p store.Plan) json.RawMessage {
	switch p.Action {
	case ActionDiskCreate:
		var plan diskCreatePlan
		if json.Unmarshal(p.Params, &plan) == nil {
			b, _ := json.Marshal(plan.Config)
			return b
		}
	case ActionPoolCreate:
		var params PoolCreateParams
		if json.Unmarshal(p.Params, &params) == nil {
			b, _ := json.Marshal(map[string]string{
				"pool": params.Name, "mountpoint": sysexec.MountRoot + params.Name,
			})
			return b
		}
	default:
		if len(p.Params) > 0 && json.Valid(p.Params) {
			return append(json.RawMessage{}, p.Params...)
		}
	}
	return json.RawMessage("{}")
}

// withWarning ergänzt ein Ergebnis um einen Hinweis.
func withWarning(result json.RawMessage, w string) json.RawMessage {
	m := map[string]any{}
	_ = json.Unmarshal(result, &m)
	m["warning"] = w
	b, err := json.Marshal(m)
	if err != nil {
		return result
	}
	return b
}

// permitCheck baut die Prüfung vor jedem verändernden Befehl. Pläne mit
// Platten prüfen Regel 1 und 4 über den Scanner; Pläne ohne Platten
// dürfen keine Platte anfassen. Zusätzlich darf der Ziel-Pool nie ein
// System-Pool sein (Regel 1).
func (s *Service) permitCheck(fps []disks.Fingerprint, pool string) func(ctx context.Context, c sysexec.Cmd) error {
	var base func(ctx context.Context, c sysexec.Cmd) error
	if len(fps) > 0 {
		base = s.Disks.PermitCheck(fps)
	}
	return func(ctx context.Context, c sysexec.Cmd) error {
		if base != nil {
			if err := base(ctx, c); err != nil {
				return err
			}
		} else if len(c.Devices()) > 0 {
			return fmt.Errorf("%w: Befehl nennt Platten, der Plan aber keine", disks.ErrNotAvailable)
		}
		if pool == "" {
			return nil
		}
		inv, err := s.Disks.Identify(ctx)
		if err != nil {
			return err
		}
		if inv.FailClosed {
			return fmt.Errorf("%w Systemprüfung unvollständig", disks.ErrNotAvailable)
		}
		for _, sp := range inv.SystemPools {
			if sp == pool {
				return fmt.Errorf("%w: auf dem Pool %s liegt das System", disks.ErrNotAvailable, pool)
			}
		}
		return nil
	}
}

// planPool liefert den Pool, auf den ein Plan wirkt ("" = neuer Pool).
func planPool(p store.Plan) string {
	var v struct {
		Pool    string `json:"pool"`
		Dataset string `json:"dataset"`
	}
	_ = json.Unmarshal(p.Params, &v)
	switch p.Action {
	case ActionPoolCreate:
		return ""
	case ActionPoolDestroy, ActionPoolReplace, ActionPoolExpand, ActionAppRemove:
		return v.Pool
	case ActionDatasetDestroy, ActionSnapshotRollback, ActionSnapshotDestroy:
		if i := strings.IndexAny(v.Dataset, "/@"); i > 0 {
			return v.Dataset[:i]
		}
		return v.Dataset
	}
	return ""
}

// clip kürzt Ausgabe UTF-8-sicher.
func clip(b []byte, n int) string {
	s := strings.ToValidUTF8(string(b), "�")
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func (s *Service) audit(ctx context.Context, a Actor, action, event, planID string, detail any) error {
	b, err := json.Marshal(detail)
	if err == nil {
		_, err = s.Store.AppendAudit(ctx, store.AuditEntry{
			UserID: a.UserID, UserName: a.UserName, IP: a.IP,
			Action: action, Event: event, PlanID: planID, Detail: b,
		})
	}
	if err != nil {
		s.log().Error("Audit-Eintrag fehlgeschlagen", "action", action, "event", event, "plan", planID, "err", err)
	}
	return err
}

func (s *Service) notify(ctx context.Context, jobID string) {
	if s.OnJob == nil {
		return
	}
	if j, err := s.Store.JobByID(ctx, jobID); err == nil {
		s.OnJob(j)
	}
}

func (s *Service) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing
}

func (s *Service) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return false
	}
	s.wg.Add(1)
	return true
}

// Wait nimmt keine neuen Aufträge mehr an und wartet, bis laufende fertig
// sind (beim Herunterfahren). Laufende Befehle werden nie abgebrochen.
func (s *Service) Wait(ctx context.Context) error {
	s.mu.Lock()
	s.closing = true
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Recover setzt beim Start Pläne und Aufträge, die beim letzten Lauf noch
// liefen, auf "failed" und vermerkt das im Audit-Log. Nichts wird
// automatisch wiederholt.
func (s *Service) Recover(ctx context.Context) error {
	ids, err := s.Store.FailInterrupted(ctx)
	if err != nil {
		return err
	}
	sys := Actor{UserName: "system"}
	for _, id := range ids {
		action := "plan"
		if p, err := s.Store.PlanByID(ctx, id); err == nil {
			action = p.Action
		}
		s.log().Warn("Unterbrochener Plan auf failed gesetzt", "plan", id)
		if err := s.audit(ctx, sys, action, "interrupted", id, map[string]any{
			"error": "orad wurde während der Ausführung beendet. Bitte den Zustand prüfen.",
		}); err != nil {
			return err
		}
	}
	return nil
}
