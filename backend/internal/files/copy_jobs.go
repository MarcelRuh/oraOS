package files

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"path"
	"sync"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

const JobCopy = "files.copy"
const answerTimeout = 30 * time.Minute

type copyJobs struct {
	mu     sync.Mutex
	closed bool
	active map[int64]*copyTask
}

type CopyAnswer struct {
	ID     string `json:"id"`
	Choice string `json:"choice"`
	All    bool   `json:"all"`
}

type copyQuestion struct {
	ID       string        `json:"id"`
	Path     string        `json:"path"`
	Dest     string        `json:"dest"`
	Conflict *CopyConflict `json:"conflict"`
	More     int           `json:"more"`
	Changed  bool          `json:"changed"`
}

type copyFailure struct {
	Path  string `json:"path"`
	Error string `json:"error,omitempty"`
}

type copyOutcome struct {
	Dest     string        `json:"dest"`
	Made     []string      `json:"made"`
	Renamed  []string      `json:"renamed"`
	Replaced []string      `json:"replaced"`
	Skipped  []string      `json:"skipped"`
	Stopped  []string      `json:"stopped"`
	Left     []string      `json:"left"`
	Failed   []copyFailure `json:"failed"`
}

type copyStatus struct {
	Phase       string        `json:"phase"`
	Dest        string        `json:"dest"`
	Path        string        `json:"path"`
	Total       int           `json:"total"`
	Done        int           `json:"done"`
	Copied      int           `json:"copied"`
	FailedCount int           `json:"failedCount"`
	Bytes       int64         `json:"bytes"`
	TotalBytes  int64         `json:"totalBytes"`
	Question    *copyQuestion `json:"question,omitempty"`
	Outcome     *copyOutcome  `json:"outcome,omitempty"`
}

type copyResult struct {
	Copy      copyStatus `json:"copy"`
	Cancelled bool       `json:"cancelled,omitempty"`
}

func (r copyResult) json() json.RawMessage {
	data, _ := json.Marshal(r)
	return data
}

// CopyJobView zeigt Pfade und Fragen nur dem Auftraggeber. Alte Fragen
// eines beim Dienstneustart abgebrochenen Auftrags sind nicht beantwortbar.
func (s *Service) CopyJobView(j store.Job, userID int64, detail bool) json.RawMessage {
	if j.UserID != userID || userID == 0 {
		return nil
	}
	var result copyResult
	if json.Unmarshal(j.Result, &result) != nil {
		return nil
	}
	if j.State == store.JobFailed || j.State == store.JobDone {
		result.Copy.Phase = "finished"
		result.Copy.Question = nil
	} else if s != nil {
		// Beim Aufräumen ist der letzte gespeicherte Fortschritt noch sichtbar.
		// Keine veraltete Frage mehr anbieten, auch nach erneutem Anmelden.
		s.copies.mu.Lock()
		t := s.copies.active[userID]
		if t != nil && t.id == j.ID && t.stopping {
			result.Copy.Phase = "stopping"
			result.Copy.Question = nil
		}
		s.copies.mu.Unlock()
	}
	if !detail {
		result.Copy.Outcome = nil
	} else if out := result.Copy.Outcome; out != nil {
		// In der Datenbank den (ggf. langen) Zielordner nur einmal speichern.
		for i, name := range out.Made {
			out.Made[i] = path.Join(out.Dest, name)
		}
	}
	return result.json()
}

type copyTask struct {
	s      *Service
	actor  plans.Actor
	id     string
	cancel context.CancelFunc
	notify func(string)
	// pending und stopping sind durch copies.mu geschützt.
	stopping bool
	pending  *copyQuestion
	answers  chan CopyAnswer

	status  copyStatus
	outcome copyOutcome
	rules   map[string]string
	last    time.Time
}

// StartCopy übernimmt die gesamte Auswahl vor der HTTP-Antwort. Die Sitzung
// darf danach enden. Der Dienst kann den Auftrag beim Herunterfahren stoppen.
func (s *Service) StartCopy(ctx context.Context, a plans.Actor, paths []string, dest string, notify func(string)) (store.Job, error) {
	if a.UserID == 0 || !a.Admin || s.Store == nil {
		return store.Job{}, svc.Bad("bad_copy", "Kopieren im Hintergrund ist nicht verfügbar.")
	}
	if len(paths) == 0 || len(paths) > 10000 || !validPath(dest) || path.Clean(dest) != dest {
		return store.Job{}, svc.Bad("bad_copy", "Wähle Einträge und einen gültigen Zielordner.")
	}
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		if !validPath(p) || path.Clean(p) != p || seen[p] {
			return store.Job{}, svc.Bad("bad_copy", "Prüfe die ausgewählten Pfade.")
		}
		seen[p] = true
	}
	jobs := &s.copies
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if jobs.closed || jobs.active[a.UserID] != nil {
		return store.Job{}, svc.Conflict("copy_busy", "Es läuft bereits ein Kopierauftrag oder der Dienst wird beendet.")
	}
	t := &copyTask{s: s, actor: a, notify: notify, answers: make(chan CopyAnswer, 1), rules: make(map[string]string),
		status:  copyStatus{Phase: "scanning", Dest: dest, Total: len(paths)},
		outcome: copyOutcome{Dest: dest, Made: []string{}, Renamed: []string{}, Replaced: []string{}, Skipped: []string{}, Stopped: []string{}, Left: []string{}, Failed: []copyFailure{}}}
	j, err := s.Store.CreateJobWithResult(ctx, JobCopy, "", a.UserID, copyResult{Copy: t.status}.json())
	if err != nil {
		return store.Job{}, err
	}
	worker, cancel := context.WithCancel(WithUSB(context.Background()))
	t.id, t.cancel = j.ID, cancel
	if jobs.active == nil {
		jobs.active = make(map[int64]*copyTask)
	}
	jobs.active[a.UserID] = t
	s.uploads.Add(1)
	go t.run(worker, paths)
	return j, nil
}

func (s *Service) StopCopies() {
	s.copies.mu.Lock()
	defer s.copies.mu.Unlock()
	s.copies.closed = true
	for _, t := range s.copies.active {
		t.cancel()
	}
}

// CancelCopy beendet nur den bezeichneten eigenen Auftrag. Der Worker bleibt
// bis zum Aufräumen registriert, auch wenn der Browser die Anfrage wiederholt.
func (s *Service) CancelCopy(userID int64, id string) error {
	s.copies.mu.Lock()
	defer s.copies.mu.Unlock()
	t := s.copies.active[userID]
	if t == nil || t.id != id || s.copies.closed {
		return svc.Conflict("copy_expired", "Dieser Kopierauftrag ist nicht mehr aktiv.")
	}
	t.stopping = true
	t.pending = nil
	t.cancel()
	return nil
}

func (s *Service) AnswerCopy(userID int64, id string, a CopyAnswer) error {
	s.copies.mu.Lock()
	defer s.copies.mu.Unlock()
	t := s.copies.active[userID]
	if t == nil || t.id != id || t.pending == nil || t.pending.ID != a.ID || s.copies.closed {
		return svc.Conflict("copy_expired", "Diese Frage ist nicht mehr aktuell.")
	}
	switch a.Choice {
	case "replace":
		if t.pending.Conflict.ReplaceToken == "" {
			return svc.Conflict("copy_protected", "Dieser Eintrag lässt sich nicht ersetzen.")
		}
	case "skip", "keep", "stop":
	default:
		return svc.Bad("bad_copy_answer", "Unbekannte Auswahl bei einem Namenskonflikt.")
	}
	t.pending = nil
	t.answers <- a
	return nil
}

func (t *copyTask) run(ctx context.Context, paths []string) {
	defer t.s.uploads.Add(-1)
	defer t.cancel()
	message := ""
	if err := t.s.Store.StartJob(ctx, t.id); err != nil {
		message = "Der Kopierauftrag konnte nicht starten."
		t.outcome.Left = paths
	} else {
		message = t.process(ctx, paths)
	}
	t.status.Phase, t.status.Path, t.status.Question = "finished", "", nil
	t.status.Outcome = &t.outcome
	// Eine erneute Auswahl ist sofort möglich, sobald der Abschluss sichtbar ist.
	jobs := &t.s.copies
	jobs.mu.Lock()
	// Ein Dienststopp bleibt ein Fehler. Bereits veröffentlichte Einträge
	// zählen auch dann, wenn der Abbruch erst unmittelbar danach ankommt.
	if t.stopping && len(t.outcome.Left) > 0 {
		t.outcome.Stopped, t.outcome.Left = t.outcome.Left, []string{}
		message = ""
	}
	result := copyResult{Copy: t.status, Cancelled: len(t.outcome.Stopped) > 0}
	err := t.s.Store.FinishJob(context.Background(), t.id, message == "", result.json(), message)
	delete(jobs.active, t.actor.UserID)
	jobs.mu.Unlock()
	if result.Cancelled {
		_ = svc.Audit(context.WithoutCancel(ctx), t.s.Store, t.s.log(), t.actor, JobCopy, "cancelled",
			map[string]any{"jobId": t.id, "copied": t.status.Copied, "stopped": len(t.outcome.Stopped)})
	}
	if err != nil {
		t.s.log().Error("Kopierauftrag abschließen", "id", t.id, "err", err)
	}
	if t.notify != nil {
		t.notify(t.id)
	}
}

func (t *copyTask) report(ctx context.Context, force bool) error {
	if !force && time.Since(t.last) < 500*time.Millisecond {
		return nil
	}
	t.last = time.Now()
	c := t.status
	p := 0.0
	msg := "Kopieren wird vorbereitet."
	if c.Phase != "scanning" {
		msg = "Einträge werden kopiert."
		if c.Phase == "waiting" {
			msg = "Namenskonflikt beim Kopieren."
		}
		if c.TotalBytes > 0 {
			p = float64(c.Bytes) / float64(c.TotalBytes)
		} else {
			p = float64(c.Done) / float64(c.Total)
		}
	}
	err := t.s.Store.CopyProgress(ctx, t.id, min(p, 0.99), msg, copyResult{Copy: c}.json())
	if err == nil && t.notify != nil {
		t.notify(t.id)
	}
	return err
}

func (t *copyTask) ask(ctx context.Context, c *CopyConflict, changed bool) string {
	if !changed {
		if rule := t.rules[c.Kind]; rule != "" && (rule != "replace" || c.ReplaceToken != "") {
			return rule
		}
	}
	q := &copyQuestion{ID: store.NewID(), Path: t.status.Path, Dest: t.status.Dest, Conflict: c, Changed: changed, More: t.status.Total - t.status.Done - 1}
	jobs := &t.s.copies
	jobs.mu.Lock()
	if t.stopping || jobs.closed {
		jobs.mu.Unlock()
		return "interrupted"
	}
	t.status.Phase, t.status.Question = "waiting", q
	t.pending = q
	jobs.mu.Unlock()
	defer func() {
		jobs.mu.Lock()
		t.pending = nil
		jobs.mu.Unlock()
		t.status.Phase, t.status.Question = "copying", nil
	}()
	if t.report(ctx, true) != nil {
		return "interrupted"
	}
	timer := time.NewTimer(answerTimeout)
	defer timer.Stop()
	select {
	case <-timer.C:
		return "timeout"
	case <-ctx.Done():
		return "interrupted"
	case a := <-t.answers:
		delete(t.rules, c.Kind)
		if a.All {
			t.rules[c.Kind] = a.Choice
		}
		// Nur eine echte Rückfrage erfordert eine sofortige Aktualisierung.
		// Weitere Einträge mit derselben Regel bleiben gedrosselt.
		t.last = time.Time{}
		return a.Choice
	}
}

func failure(p string, err error) copyFailure {
	msg := "Dieser Eintrag konnte nicht kopiert werden."
	var e *svc.Error
	if errors.As(err, &e) && e.Message != "" {
		msg = e.Message
	}
	return copyFailure{Path: p, Error: msg}
}

func (t *copyTask) process(ctx context.Context, paths []string) string {
	c, o := &t.status, &t.outcome
	scans := make([]copyMeasure, len(paths))
	invalid := make(map[int]error)
	for i, p := range paths {
		c.Path = p
		if ctx.Err() != nil || t.report(ctx, false) != nil {
			o.Left = paths
			return "Die Vorbereitung wurde unterbrochen."
		}
		m := &scans[i]
		_, err := t.s.copyOne(ctx, t.actor, p, c.Dest, CopyOptions{}, m)
		if err != nil {
			invalid[i] = err
			m.size = 0
			continue
		}
		if m.size > math.MaxInt64-c.TotalBytes {
			o.Left = paths
			return "Die Datenmenge ist zu groß."
		}
		c.TotalBytes += m.size
	}
	c.Phase = "copying"
	var buffer copyBuffer
	for i, p := range paths {
		c.Path = p
		if ctx.Err() != nil || t.report(ctx, i == 0) != nil {
			o.Left = paths[i:]
			return "Das Kopieren wurde unterbrochen."
		}
		m := &scans[i]
		before := c.Bytes
		err := invalid[i]
		if err == nil {
			m.buffer = &buffer
			var choice string
			choice, err = t.copyEntry(ctx, m)
			switch choice {
			case "stop":
				o.Stopped = paths[i:]
				return ""
			case "timeout", "interrupted":
				o.Left = paths[i:]
				if choice == "interrupted" {
					return "Das Kopieren wurde unterbrochen."
				}
				return "Die Rückfrage zu einem Namen blieb 30 Minuten unbeantwortet."
			case "skip":
				o.Skipped = append(o.Skipped, p)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				o.Left = paths[i:]
				return "Das Kopieren wurde unterbrochen."
			}
			o.Failed = append(o.Failed, failure(p, err))
		}
		c.TotalBytes += c.Bytes - before - m.size
		c.Done, c.Copied, c.FailedCount = i+1, len(o.Made), len(o.Failed)
	}
	if c.FailedCount != 0 {
		return "Einige Einträge konnten nicht kopiert werden."
	}
	return ""
}

func (t *copyTask) copyEntry(ctx context.Context, m *copyMeasure) (string, error) {
	c, o := &t.status, &t.outcome
	start := c.Bytes
	m.written = func(n int) {
		c.Bytes += int64(n)
		_ = t.report(ctx, false)
	}
	opts := CopyOptions{OnConflict: "ask"}
	for {
		result, err := t.s.copyOne(ctx, t.actor, c.Path, c.Dest, opts, m)
		if err != nil {
			c.Bytes = start
			return "", err
		}
		if result.Conflict == nil {
			name := path.Base(result.Path)
			o.Made = append(o.Made, name)
			if opts.OnConflict == "replace" {
				o.Replaced = append(o.Replaced, name)
			} else if name != path.Base(c.Path) {
				o.Renamed = append(o.Renamed, name)
			}
			return "", nil
		}
		// Ein später Konflikt verwirft den temporären Eintrag. Den neuen
		// Versuch erst nach Antwort und ohne offene Dateien beginnen.
		c.Bytes = start
		choice := t.ask(ctx, result.Conflict, opts.OnConflict != "ask")
		switch choice {
		case "timeout", "interrupted", "skip", "stop":
			return choice, nil
		case "replace":
			opts = CopyOptions{OnConflict: choice, ReplaceToken: result.Conflict.ReplaceToken}
		case "keep":
			opts = CopyOptions{OnConflict: choice}
		}
		if err := t.report(ctx, false); err != nil {
			return "interrupted", err
		}
	}
}
