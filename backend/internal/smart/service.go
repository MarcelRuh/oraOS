package smart

import (
	"context"
	"errors"
	"sync"
	"time"

	"oraos/internal/sysexec"
)

// Standardwerte des Dienstes.
const (
	DefaultTTL      = 10 * time.Minute
	DefaultParallel = 4
	maxCache        = 256
)

// Target ist eine Platte, deren Zustand gelesen werden soll.
type Target struct {
	ByID   string
	Serial string
}

// Service liest SMART-Werte und hält sie kurz vor. Ruht eine Platte, wird sie
// nicht geweckt: Es bleibt der letzte vollständige Bericht, als „ruht“ markiert.
type Service struct {
	run sysexec.Runner
	ttl time.Duration
	now func() time.Time
	sem chan struct{}

	mu    sync.Mutex
	cache map[Target]*entry
}

type entry struct {
	last *Report   // letztes Ergebnis (auch „ruht“ oder „unbekannt“)
	full *Report   // letzter Bericht mit echten Werten
	at   time.Time // Zeitpunkt von last
}

// NewService baut den Dienst. ttl ≤ 0 → DefaultTTL, parallel ≤ 0 → DefaultParallel.
func NewService(run sysexec.Runner, ttl time.Duration, parallel int) *Service {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if parallel <= 0 {
		parallel = DefaultParallel
	}
	return &Service{
		run:   run,
		ttl:   ttl,
		now:   time.Now,
		sem:   make(chan struct{}, parallel),
		cache: map[Target]*entry{},
	}
}

// Cached liefert den letzten Bericht ohne neue Abfrage.
func (s *Service) Cached(t Target) (*Report, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.cache[t]
	if !ok {
		return nil, false
	}
	return e.last.clone(), true
}

// Check liefert den Zustand einer Platte; innerhalb der TTL aus dem Speicher.
func (s *Service) Check(ctx context.Context, t Target) (*Report, error) {
	return s.check(ctx, t, false)
}

// Refresh fragt die Platte in jedem Fall neu ab.
func (s *Service) Refresh(ctx context.Context, t Target) (*Report, error) {
	return s.check(ctx, t, true)
}

// CheckMany prüft mehrere Platten parallel (höchstens „parallel“ gleichzeitig).
// Fehlgeschlagene Platten fehlen im Ergebnis; der erste Fehler wird gemeldet.
func (s *Service) CheckMany(ctx context.Context, ts []Target) (map[string]*Report, error) {
	out := make(map[string]*Report, len(ts))
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		firstErr error
	)
	for _, t := range ts {
		wg.Add(1)
		go func(t Target) {
			defer wg.Done()
			r, err := s.Check(ctx, t)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			out[t.ByID] = r
		}(t)
	}
	wg.Wait()
	return out, firstErr
}

func (s *Service) check(ctx context.Context, t Target, force bool) (*Report, error) {
	if !force {
		s.mu.Lock()
		e, ok := s.cache[t]
		if ok && s.now().Sub(e.at) < s.ttl {
			r := e.last.clone()
			s.mu.Unlock()
			return r, nil
		}
		s.mu.Unlock()
	}

	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	rep, err := s.read(ctx, t)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.cache[t]
	if e == nil {
		if len(s.cache) >= maxCache {
			s.evictOldest()
		}
		e = &entry{}
		s.cache[t] = e
	}
	if rep.Standby && e.full != nil {
		// Letzte echte Werte zeigen, aber ehrlich als „ruht“ markieren.
		prev := e.full.clone()
		prev.Standby = true
		prev.Notes = append(prev.Notes, "Die Platte ruht gerade. Die Werte stammen von der letzten Prüfung.")
		rep = prev
	} else if !rep.Standby && rep.Supported {
		e.full = rep.clone()
	}
	e.last = rep.clone()
	e.at = s.now()
	return rep, nil
}

// read führt smartctl aus. Exit-Codes ≠ 0 gehören zur Bewertung, nicht zum Fehler.
func (s *Service) read(ctx context.Context, t Target) (*Report, error) {
	now := s.now()
	d, err := sysexec.ParseByID(t.ByID)
	if err != nil {
		return nil, err
	}
	cmd, err := sysexec.SmartctlAll(d)
	if err != nil {
		return nil, err
	}
	res, err := s.run.Run(ctx, cmd)
	code := res.ExitCode
	var ee *sysexec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		code = ee.Code
	case errors.Is(err, sysexec.ErrProgramMissing):
		return unknown(now, "Das Programm smartmontools ist nicht installiert."), nil
	case errors.Is(err, sysexec.ErrTimeout):
		return unknown(now, "Die Platte hat nicht rechtzeitig geantwortet."), nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	default:
		return nil, err
	}
	rep, perr := Parse(res.Stdout, code, now)
	if perr != nil {
		return unknown(now, "smartctl lieferte keine lesbare Antwort."), nil
	}
	return rep, nil
}

func (s *Service) evictOldest() {
	var oldest Target
	var at time.Time
	first := true
	for k, e := range s.cache {
		if first || e.at.Before(at) {
			oldest, at, first = k, e.at, false
		}
	}
	delete(s.cache, oldest)
}

func unknown(now time.Time, reason string) *Report {
	return &Report{
		Health:    HealthUnknown,
		Summary:   HealthUnknown.Summary(),
		Reasons:   []string{reason},
		Notes:     []string{},
		CheckedAt: now.UTC(),
	}
}

// clone kopiert den Bericht, damit Aufrufer den Speicher nicht verändern.
func (r *Report) clone() *Report {
	if r == nil {
		return nil
	}
	c := *r
	c.Reasons = append([]string{}, r.Reasons...)
	c.Notes = append([]string{}, r.Notes...)
	if r.Attributes != nil {
		c.Attributes = append([]Attribute(nil), r.Attributes...)
	}
	c.RotationRPM = clonePtr(r.RotationRPM)
	c.TemperatureC = clonePtr(r.TemperatureC)
	c.PowerOnHours = clonePtr(r.PowerOnHours)
	c.PowerCycles = clonePtr(r.PowerCycles)
	c.PercentageUsed = clonePtr(r.PercentageUsed)
	return &c
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
