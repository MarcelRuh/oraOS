package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"oraos/internal/files"
	"oraos/internal/store"
)

const copyJobsURL = "/api/v1/files/copy-jobs"

type copyReport struct {
	ID, State string
	Progress  float64
	Result    struct {
		Cancelled bool
		Copy      struct {
			Phase, Path                                         string
			Done, Total, Copied, FailedCount, Bytes, TotalBytes int
			Question                                            *struct {
				ID      string
				Changed bool
			}
			Outcome *struct {
				Made, Renamed, Replaced, Skipped, Stopped, Left []string
				Failed                                          []struct{ Path, Error string }
			}
		}
	}
}

func waitCopy(t *testing.T, e *env, id string, phase string, previous string) copyReport {
	t.Helper()
	var cur copyReport
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		cur = copyReport{}
		e.call("GET", "/api/v1/jobs/"+id, nil, 200, &cur)
		c := cur.Result.Copy
		if c.Phase == phase && (phase != "waiting" || c.Question != nil && c.Question.ID != previous) {
			return cur
		}
		if cur.State == "failed" || cur.State == "done" {
			break
		}
	}
	t.Fatalf("Auftrag statt %s: %+v", phase, cur)
	return cur
}

func TestCopyJobSurvivesLogout(t *testing.T) {
	e, dir := toolsEnv(t)
	put(t, dir, map[string]string{"Fotos/Tag/a": "123", "Fotos/b": "xyz", "Notiz": "neu", "Ziel/Notiz": "alt", "Ende": "!"})
	req := map[string]any{"paths": []string{"/DATA/Fotos", "/DATA/Notiz", "/DATA/Ende"}, "destination": "/DATA/Ziel"}
	e.call("POST", copyJobsURL, req, 401, nil)
	e.setup()
	e.call("POST", copyJobsURL, req, 403, nil, noCSRF)
	var start executeResponse
	e.call("POST", copyJobsURL, req, 202, &start)
	if start.Job.Kind != "files.copy" || start.JobID == "" {
		t.Fatal(start)
	}
	e.call("POST", "/api/v1/auth/logout", nil, 204, nil)
	e.csrf = ""
	var sess sessionDTO
	e.call("POST", "/api/v1/auth/login", map[string]string{"name": "admin", "password": testPassword}, 200, &sess, hdr("X-CSRF-Token", e.preToken()))
	e.csrf = sess.CSRFToken
	id := start.JobID
	report := waitCopy(t, e, id, "waiting", "")
	c := report.Result.Copy
	if c.Bytes != 6 || c.TotalBytes != 10 || c.Done != 1 || c.Total != 3 || report.Progress != 0.6 || c.Path != "/DATA/Notiz" {
		t.Fatal(report)
	}
	e.call("POST", copyJobsURL, req, 409, nil)
	answer := copyJobsURL + "/" + id + "/answer"
	e.call("POST", answer, map[string]string{"id": "stale", "choice": "replace"}, 409, nil)
	put(t, dir, map[string]string{"Ziel/Notiz": "zwischenzeitlich geändert"})
	body := map[string]string{"id": c.Question.ID, "choice": "replace"}
	e.call("POST", answer, body, 204, nil)
	changed := waitCopy(t, e, id, "waiting", c.Question.ID).Result.Copy.Question
	if !changed.Changed {
		t.Fatal("erneute Rückfrage fehlt")
	}
	e.call("POST", answer, body, 409, nil)
	e.call("POST", answer, map[string]string{"id": changed.ID, "choice": "keep"}, 204, nil)
	report = waitCopy(t, e, id, "finished", "")
	c = report.Result.Copy
	if report.State != "done" || report.Progress != 1 || c.Done != 3 || c.Copied != 3 || c.Bytes != 10 || c.Outcome == nil || len(c.Outcome.Renamed) != 1 || len(c.Outcome.Made) != 3 || c.Outcome.Made[1] != "/DATA/Ziel/Notiz (2)" {
		t.Fatal(report)
	}
	for name, want := range map[string]string{"Ziel/Fotos/Tag/a": "123", "Ziel/Notiz": "zwischenzeitlich geändert", "Ziel/Notiz (2)": "neu", "Ziel/Ende": "!"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Fatalf("%s: %q, %v", name, got, err)
		}
	}
	var list struct{ Jobs []copyReport }
	e.call("GET", "/api/v1/jobs?includeActive=true&limit=20", nil, 200, &list)
	if len(list.Jobs) == 0 || list.Jobs[0].ID != id || list.Jobs[0].Result.Copy.Copied != 3 || list.Jobs[0].Result.Copy.Outcome != nil {
		t.Fatal(list)
	}
}

func TestCopyJobPartialAndShutdown(t *testing.T) {
	e, dir := toolsEnv(t)
	e.setup()
	put(t, dir, map[string]string{"a": "1", "b": "23", "Ziel/b": "alt", "c": "45"})
	start := func(paths ...string) string {
		var r executeResponse
		e.call("POST", copyJobsURL, map[string]any{"paths": paths, "destination": "/DATA/Ziel"}, 202, &r)
		return r.JobID
	}
	for _, paths := range [][]string{{}, {"relative"}, {"/DATA/a", "/DATA/a"}} {
		e.call("POST", copyJobsURL, map[string]any{"paths": paths, "destination": "/DATA/Ziel"}, 400, nil)
	}
	id := start("/DATA/fehlt", "/DATA/a")
	j := waitCopy(t, e, id, "finished", "")
	c := j.Result.Copy
	if j.State != "failed" || c.FailedCount != 1 || c.Outcome == nil || len(c.Outcome.Failed) != 1 || c.Copied != 1 || c.Bytes != 1 {
		t.Fatal(j)
	}
	id = start("/DATA/b", "/DATA/c")
	waitCopy(t, e, id, "waiting", "")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := e.srv.DrainFiles(ctx); err != nil {
		t.Fatal(err)
	}
	j = waitCopy(t, e, id, "finished", "")
	c = j.Result.Copy
	if j.State != "failed" || c.Question != nil || c.Outcome == nil || len(c.Outcome.Left) != 2 {
		t.Fatal(j)
	}
	if _, err := os.Stat(filepath.Join(dir, "Ziel/c")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestCopyJobPrivate(t *testing.T) {
	e, _ := toolsEnv(t)
	r := httptest.NewRequest("GET", "/api/v1/jobs/id", nil)
	r.SetPathValue("id", "id")
	j := store.Job{Kind: "files.copy", UserID: 10, State: "running", Result: json.RawMessage(`{"copy":{"phase":"waiting","path":"privat","question":{"id":"frage"}}}`)}
	if len(e.srv.jobFor(r, j).Result) > 0 {
		t.Fatal("fremde Kopierdaten sichtbar")
	}
	r = r.WithContext(context.WithValue(r.Context(), sessionKey, store.Session{UserID: 10}))
	j.State = "failed"
	var out copyReport
	b, _ := json.Marshal(e.srv.jobFor(r, j))
	if err := json.Unmarshal(b, &out); err != nil || out.Result.Copy.Question != nil || out.Result.Copy.Phase == "waiting" {
		t.Fatal(string(b))
	}
}

func TestCopyJobDecisions(t *testing.T) {
	for _, choice := range []string{"skip", "stop", "replace", "keep"} {
		t.Run(choice, func(t *testing.T) {
			e, dir := toolsEnv(t)
			e.setup()
			put(t, dir, map[string]string{"a": "a", "b": "bb", "Ziel/a": "alt", "Ziel/b": "alt", "c": ""})
			var start executeResponse
			e.call("POST", copyJobsURL, map[string]any{"paths": []string{"/DATA/a", "/DATA/b", "/DATA/c"}, "destination": "/DATA/Ziel"}, 202, &start)
			id := start.JobID
			q := waitCopy(t, e, id, "waiting", "").Result.Copy.Question
			if err := e.srv.Files.AnswerCopy(999, id, files.CopyAnswer{ID: q.ID, Choice: choice}); err == nil {
				t.Fatal("fremde Antwort")
			}
			answer := copyJobsURL + "/" + id + "/answer"
			e.call("POST", answer, map[string]any{"id": q.ID, "choice": choice, "all": true}, 204, nil)
			j := waitCopy(t, e, id, "finished", "")
			c := j.Result.Copy
			o := c.Outcome
			if j.State != "done" || o == nil || c.Question != nil || j.Result.Cancelled != (choice == "stop") || c.TotalBytes != c.Bytes && choice != "stop" {
				t.Fatal(j)
			}
			switch choice {
			case "stop":
				if len(o.Stopped) != 3 || c.Copied != 0 {
					t.Fatal(c)
				}
			case "skip":
				if len(o.Skipped) != 2 || c.Copied != 1 || c.Bytes != 0 {
					t.Fatal(c)
				}
			case "replace":
				if len(o.Replaced) != 2 || c.Copied != 3 || c.Bytes != 3 {
					t.Fatal(c)
				}
			case "keep":
				if len(o.Renamed) != 2 || c.Copied != 3 || c.Bytes != 3 {
					t.Fatal(c)
				}
			}
			expected := "alt"
			if choice == "replace" {
				expected = "bb"
			}
			if got, err := os.ReadFile(filepath.Join(dir, "Ziel/b")); err != nil || string(got) != expected {
				t.Fatal(string(got), err)
			}
		})
	}
}

func TestCopyJobCancel(t *testing.T) {
	e, dir := toolsEnv(t)
	e.call("POST", copyJobsURL+"/unknown/cancel", nil, 401, nil)
	e.setup()
	put(t, dir, map[string]string{"Fotos/a": "123", "b": "neu", "Ziel/b": "alt", "c": "456"})
	start := func(paths ...string) string {
		var j executeResponse
		e.call("POST", copyJobsURL, map[string]any{"paths": paths, "destination": "/DATA/Ziel"}, 202, &j)
		return j.JobID
	}
	id := start("/DATA/Fotos", "/DATA/b", "/DATA/c")
	q := waitCopy(t, e, id, "waiting", "").Result.Copy.Question
	cancel := copyJobsURL + "/" + id + "/cancel"
	e.call("POST", cancel, nil, 403, nil, noCSRF)
	e.call("POST", copyJobsURL+"/unknown/cancel", nil, 409, nil)
	e.call("POST", cancel, nil, 204, nil)
	j := waitCopy(t, e, id, "finished", "")
	c := j.Result.Copy
	o := c.Outcome
	if j.State != "done" || !j.Result.Cancelled || c.Question != nil || c.Done != 1 || c.Bytes != 3 ||
		o == nil || len(o.Made) != 1 || o.Made[0] != "/DATA/Ziel/Fotos" || len(o.Left) != 0 ||
		len(o.Stopped) != 2 || o.Stopped[0] != "/DATA/b" || o.Stopped[1] != "/DATA/c" {
		t.Fatalf("Abbruch: %+v, %+v", j, o)
	}
	for name, want := range map[string]string{"Fotos/a": "123", "Ziel/Fotos/a": "123", "b": "neu", "Ziel/b": "alt", "c": "456"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Fatalf("%s: %q, %v", name, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "Ziel/c")); !os.IsNotExist(err) {
		t.Fatalf("Rest der Auswahl wurde kopiert: %v", err)
	}
	// Ein verspäteter Klick aus einem anderen Tab darf nicht den nächsten Auftrag abbrechen.
	next := start("/DATA/b")
	waitCopy(t, e, next, "waiting", "")
	e.call("POST", cancel, nil, 409, nil)
	e.call("POST", copyJobsURL+"/"+id+"/answer", map[string]string{"id": q.ID, "choice": "replace"}, 409, nil)
	e.call("POST", copyJobsURL+"/"+next+"/cancel", nil, 204, nil)
	waitCopy(t, e, next, "finished", "")
}
