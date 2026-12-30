package system

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Die Oberfläche muss auch nach einem Neustart ohne Textvergleich entscheiden können.
func updateFields(t *testing.T, st UpdateStatus) map[string]any {
	t.Helper()
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func TestUpdateCheckBackoff(t *testing.T) {
	a, clock, _, _ := newAuto(t, nil)
	u := a.U
	u.S.nowFn = clock.now
	ctx := t.Context()
	if err := u.Check(ctx); err != nil {
		t.Fatal(err)
	}
	before := u.Status()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(clock.now().Unix()+120, 10))
			http.Error(w, "nicht für die Oberfläche", http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(release{Tag: "v0.1.0"})
	}))
	defer srv.Close()
	u.API = srv.URL
	if _, err := u.StartCheck(SystemActor); err != nil {
		t.Fatal(err)
	}
	waitState(t, u, UpdateFailed)
	st := u.Status()
	f := updateFields(t, st)
	if f["failurePhase"] != "check" || f["checkError"] != "rate_limit" || f["repairAvailable"] == true || f["retryAt"] != clock.now().Add(2*time.Minute).Format(time.RFC3339) || strings.Contains(st.Message, "Internetverbindung") {
		t.Fatalf("Suchfehler: %+v", f)
	}
	if st.CheckedAt != before.CheckedAt || st.Latest != before.Latest || !st.Available || st.Notes != before.Notes {
		t.Fatalf("letzter Stand verloren: %+v", st)
	}
	if _, err := u.autoCheck(ctx); err == nil || u.Status() != st {
		t.Fatalf("stille Suche änderte den Stand: %+v", u.Status())
	}
	if err := u.Check(ctx); err == nil || calls.Load() != 1 {
		t.Fatalf("Pause übersprungen, Aufrufe: %d", calls.Load())
	}
	clock.set(clock.now().Add(2 * time.Minute))
	if err := u.Check(ctx); err != nil {
		t.Fatal(err)
	}
	f = updateFields(t, u.Status())
	if calls.Load() != 2 || f["state"] != "idle" || f["failurePhase"] != nil || f["checkError"] != nil || f["retryAt"] != nil || f["repairAvailable"] == true || f["available"] != false {
		t.Fatalf("nach der Erholung: %+v", f)
	}
}

func TestUpdateCheckPauseFromSchedule(t *testing.T) {
	a, clock, _, _ := newAuto(t, nil)
	u := a.U
	u.S.nowFn = clock.now
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "You have exceeded a secondary rate limit.", http.StatusForbidden)
	}))
	defer srv.Close()
	u.API = srv.URL
	before := u.Status()
	a.Tick(t.Context())
	if u.Status() != before || a.status(t.Context()).Result != AutoError {
		t.Fatal("Automatische Suche muss Fehler im Zeitplan und nicht als Installation zeigen")
	}
	if err := u.Check(t.Context()); err == nil || calls.Load() != 1 {
		t.Fatalf("manuelle Suche hat die Pause übersprungen: %v, %d Aufrufe", err, calls.Load())
	}
	if st := u.Status(); st.CheckError != "rate_limit" || st.RetryAt == nil || !st.RetryAt.Equal(clock.now().Add(time.Minute)) {
		t.Fatalf("keine Wartezeit für sekundäres Limit: %+v", st)
	}
}

func TestUpdateCheckCancelled(t *testing.T) {
	a, _, _, _ := newAuto(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls atomic.Int32
	a.U.Client = &http.Client{Transport: checkTransport(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		cancel()
		return nil, ctx.Err()
	})}
	if err := a.U.Check(ctx); !errors.Is(err, context.Canceled) || calls.Load() != 1 {
		t.Fatalf("abgebrochene Suche: %v, %d Aufrufe", err, calls.Load())
	}
}

func TestUpdateCheckTransient(t *testing.T) {
	a, _, _, _ := newAuto(t, nil)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "gateway", 502)
			return
		}
		_ = json.NewEncoder(w).Encode(release{Tag: "v0.1.0"})
	}))
	defer srv.Close()
	a.U.API = srv.URL
	if err := a.U.Check(t.Context()); err != nil || calls.Load() != 2 || a.U.Status().State != UpdateIdle {
		t.Fatalf("kurze Störung: %v, %d Aufrufe, %+v", err, calls.Load(), a.U.Status())
	}
}

type checkTransport func(*http.Request) (*http.Response, error)

func (fn checkTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestUpdateCheckDiagnosis(t *testing.T) {
	for i, tc := range []struct {
		reason string
		err    error
		status int
		retry  string
		body   string
	}{
		{"rate_limit", nil, 429, "90", ""},
		{"server", nil, 503, "90", ""},
		{"server", nil, 403, "", ""},
		{"invalid", nil, 200, "", "{}"},
		{"invalid", nil, 200, "", "<html>private</html>"},
		{"unavailable", nil, 200, "", `{"tag_name":"v99.1.0","assets":[]}`},
		{"dns", &net.DNSError{Err: "private", Name: "private", IsNotFound: true}, 0, "", ""},
		{"timeout", context.DeadlineExceeded, 0, "", ""},
		{"tls", &tls.CertificateVerificationError{Err: errors.New("private")}, 0, "", ""},
		{"network", errors.New("private"), 0, "", ""},
	} {
		t.Run(tc.reason+strconv.Itoa(i), func(t *testing.T) {
			a, clock, _, _ := newAuto(t, nil)
			u := a.U
			u.S.nowFn = clock.now
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				if tc.retry != "" {
					w.Header().Set("Retry-After", tc.retry)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			u.API = srv.URL
			if tc.err != nil {
				u.Client = &http.Client{Transport: checkTransport(func(*http.Request) (*http.Response, error) { calls.Add(1); return nil, tc.err })}
			}
			err := u.Check(t.Context())
			st := u.Status()
			f := updateFields(t, st)
			if f["checkError"] != tc.reason || f["repairAvailable"] == true || strings.Contains(st.Message, "private") || st.Available {
				t.Fatalf("Diagnose: %+v", f)
			}
			if tc.reason == "unavailable" {
				if err != nil || st.State != UpdateIdle || f["failurePhase"] != nil {
					t.Fatalf("fehlendes Paket: %+v", f)
				}
			} else if err == nil || st.State != UpdateFailed || f["failurePhase"] != "check" {
				t.Fatalf("keine Suchdiagnose: %+v", f)
			}
			if tc.retry != "" && f["retryAt"] != clock.now().Add(90*time.Second).Format(time.RFC3339) {
				t.Fatalf("Wartezeit: %+v", f)
			}
			want := int32(1)
			if tc.reason == "timeout" || tc.reason == "network" {
				want = 2
			}
			if calls.Load() != want {
				t.Errorf("%d statt %d Abrufe", calls.Load(), want)
			}
		})
	}
}

func TestUpdateCheckAutomatic(t *testing.T) {
	a, clock, _, _ := newAuto(t, nil)
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(release{Tag: "v99.1.0"})
	}))
	defer srv.Close()
	a.U.API = srv.URL
	a.Tick(ctx)
	if got := a.status(ctx); got.Result != AutoError || !strings.Contains(got.Message, "Paket") {
		t.Fatalf("fehlendes Paket: %+v", got)
	}
	last := AutoStatus{LastRun: clock.now().Unix(), Result: AutoInstalling, Version: "0.2.0"}
	a.saveStatus(ctx, last)
	a.U.Client = &http.Client{Transport: checkTransport(func(*http.Request) (*http.Response, error) {
		return nil, &net.DNSError{IsNotFound: true}
	})}
	if err := a.U.Check(ctx); err == nil {
		t.Fatal("Suchfehler fehlt")
	}
	a.reconcile(ctx, last)
	if got := a.status(ctx); got.Result != AutoInstalling {
		t.Fatalf("Suchfehler wurde zum Installationsfehler: %+v", got)
	}
}

func TestUpdateRepairHint(t *testing.T) {
	a, _, _, _ := newAuto(t, nil)
	u := a.U
	if err := os.MkdirAll(u.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{PendingDeb, "pending.sums", "pending.sig"} {
		write(t, u.Dir, name, strings.Repeat("x", 64))
		got := updateFields(t, NewUpdater(u.S, u.Dir).Status())
		if got["failurePhase"] != "install" || (got["repairAvailable"] == true) != (i == 2) {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	if err := os.Remove(filepath.Join(u.Dir, "pending.sig")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(u.Dir, PendingDeb), filepath.Join(u.Dir, "pending.sig")); err != nil {
		t.Fatal(err)
	}
	if updateFields(t, NewUpdater(u.S, u.Dir).Status())["repairAvailable"] == true {
		t.Fatal("Symlink als Prüfnachweis akzeptiert")
	}
}
