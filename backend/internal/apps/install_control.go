package apps

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

// Unter Service.mu. Die Eingaben können Passwörter enthalten. Nur bei
// verworfenen Installationen kurz im RAM halten, nie im Auftrag oder Audit.
type installControl struct {
	user      int64
	id        string
	cancel    context.CancelFunc
	cancelled bool
}
type retryInput struct {
	user     int64
	id       string
	expires  time.Time
	timer    *time.Timer
	retained bool
	custom   bool
	data     []byte
}

func (s *Service) forgetRetryLocked(job string) {
	r := s.retries[job]
	if r == nil {
		return
	}
	r.timer.Stop()
	clear(r.data)
	delete(s.retries, job)
}

func (s *Service) registerInstall(job, id string, user int64, cancel context.CancelFunc) *installControl {
	if s.installs == nil {
		s.installs = make(map[string]*installControl)
	}
	x := &installControl{user: user, id: id, cancel: cancel}
	s.installs[job] = x
	return x
}

// Schließt das Abbruchfenster atomar vor Compose Up. Ein angenommener
// Abbruch hat den Kontext dann schon beendet.
func (s *Service) sealInstall(job string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.installs, job)
}

func (s *Service) CancelInstall(a plans.Actor, job string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.installs[job]
	if !a.Admin || x == nil || x.user != a.UserID || x.cancelled {
		return svc.Conflict("cancel_unavailable", "Diese Installation lässt sich nicht mehr abbrechen.")
	}
	x.cancelled = true
	x.cancel()
	return nil
}

func (s *Service) rememberRetry(ctx context.Context, job string, x *installControl, input any) {
	app, err := s.Store.AppByID(ctx, x.id)
	r := &retryInput{user: x.user, id: x.id, retained: err == nil}
	if errors.Is(err, store.ErrNotFound) {
		_, r.custom = input.(CustomInput)
		r.data, err = json.Marshal(input)
		if err != nil || len(r.data) > 2<<20 {
			return
		}
	} else if err != nil || app.State != StateError {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retries == nil {
		s.retries = map[string]*retryInput{}
	}
	for {
		var oldest string
		size := len(r.data)
		for k, v := range s.retries {
			size += len(v.data)
			if oldest == "" || v.expires.Before(s.retries[oldest].expires) {
				oldest = k
			}
		}
		if len(s.retries) < 32 && size <= 8<<20 {
			break
		}
		s.forgetRetryLocked(oldest)
	}
	const ttl = 30 * time.Minute
	r.expires = s.now().Add(ttl)
	r.timer = time.AfterFunc(ttl, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.forgetRetryLocked(job)
	})
	s.retries[job] = r
}

func (s *Service) RetryUntil(job string, user int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.retries[job]; r != nil && r.user == user && s.now().Before(r.expires) {
		return r.expires.Unix()
	}
	return 0
}

func retryUnavailable() error {
	return svc.Conflict("retry_unavailable", "Dieser Versuch ist nicht mehr verfügbar. Bitte öffne die App erneut.")
}

func (s *Service) RetryInstall(ctx context.Context, a plans.Actor, job string) (store.Job, error) {
	s.mu.Lock()
	r := s.retries[job]
	var custom CustomInput
	var catalog InstallInput
	if !a.Admin || r == nil || r.user != a.UserID || !s.now().Before(r.expires) {
		s.mu.Unlock()
		return store.Job{}, retryUnavailable()
	}
	if s.busy[r.id] != "" {
		s.mu.Unlock()
		return store.Job{}, svc.Conflict("app_busy", "Die App ist gerade beschäftigt. Bitte kurz warten.")
	}
	var err error
	if !r.retained {
		if r.custom {
			err = json.Unmarshal(r.data, &custom)
		} else {
			err = json.Unmarshal(r.data, &catalog)
		}
	}
	s.forgetRetryLocked(job)
	s.mu.Unlock()
	if err != nil {
		return store.Job{}, retryUnavailable()
	}
	// Nach dem ersten Startversuch bleiben Projekt und Daten erhalten.
	// Wie über „Aktualisieren“ die aktuelle Konfiguration erneut prüfen.
	if r.retained {
		app, e := s.Store.AppByID(ctx, r.id)
		if e != nil || app.State != StateError {
			return store.Job{}, retryUnavailable()
		}
		return s.Action(ctx, a, r.id, "update")
	}
	if r.custom {
		return s.InstallCustom(ctx, a, custom)
	}
	return s.Install(ctx, a, catalog)
}
