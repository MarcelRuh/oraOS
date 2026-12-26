package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"oraos/internal/store"
	"oraos/internal/sysexec"
)

// Check the JSON contract of both the list and the detail view.
func checkIssue(t *testing.T, app App, code string) {
	t.Helper()
	b, err := json.Marshal(app)
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Issue *struct{ Code string } }
	if err = json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if code == "" && out.Issue == nil {
		return
	}
	if out.Issue == nil || out.Issue.Code != code {
		t.Fatalf("expected issue %q in %s", code, b)
	}
}

func TestIssueOnList(t *testing.T) {
	for _, tt := range []struct{ state, status, stored, code string }{
		{"running", "Up 1h (unhealthy)", StateRunning, "unhealthy"},
		{"restarting", "Restarting (1) 3 seconds ago", StateRunning, "restarting"},
		{"dead", "Dead", StateRunning, "dead"},
		{"exited", "Exited (2) 12 seconds ago", StateRunning, "exit"},
		{"exited", "Exited (0) 12 seconds ago", StateRunning, ""},
		{"exited", "Exited (137) 12 seconds ago", StateStopped, ""},
		{"running", "Up 1h (healthy)", StateRunning, ""},
		{"running", "Up 1h (health: starting)", StateRunning, ""},
		{"restarting", "Restarting (1)", StateInstalling, ""},
	} {
		t.Run(tt.status+tt.stored, func(t *testing.T) {
			d := &listDocker{list: []listContainer{{"oraos-demo", "demo-web", "web", tt.state, tt.status, "demo-web", ""}}}
			e := newListEnv(t, d, store.App{ID: "demo", State: tt.stored})
			list, err := e.s.List(t.Context(), "")
			if err != nil || len(list) != 1 || len(d.calls) != 1 {
				t.Fatalf("list %v %v", d.calls, err)
			}
			checkIssue(t, list[0], tt.code)
		})
	}
}

type failingCompose struct {
	sysexec.Runner
	verb, reason string
}

func (r failingCompose) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	args := c.Args()
	if c.Program() == sysexec.Docker && len(args) > 7 && args[0] == "compose" && args[7] == r.verb {
		if err := sysexec.Authorize(ctx, c); err != nil {
			return sysexec.Result{}, err
		}
		return sysexec.Result{ExitCode: 1, Stderr: []byte(r.reason)}, &sysexec.ExitError{Cmd: "docker", Code: 1, Stderr: r.reason}
	}
	return r.Runner.Run(ctx, c)
}

func TestFailedActionIssue(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "jellyfin", Pool: "tank"}))
	e.s.Run = failingCompose{e.run, "pull", "manifest unknown: private-password"}
	job := e.finish(t)(e.s.Action(ctx, admin, "jellyfin", "update"))
	if job.State != store.JobFailed || !strings.Contains(job.Error, "Image") || strings.Contains(job.Error, "private-password") {
		t.Fatalf("job: %q", job.Error)
	}
	a := e.app(t, "jellyfin")
	if a.State != StateRunning {
		t.Fatal("failed download must keep running version")
	}
	checkIssue(t, a, "image_missing")
	if !strings.Contains(a.Issue.Detail, "Update") || !strings.Contains(a.Issue.DetailEn, "update") {
		t.Errorf("last update context missing: %+v", a.Issue)
	}
	fresh := &Service{Store: e.st, Run: e.run, Storage: e.stor, Dir: e.s.Dir, Registry: offlineRegistry("amd64")}
	d, err := fresh.Diagnosis(ctx, "jellyfin")
	if err != nil || d.Code != "image_missing" {
		t.Fatalf("failure after reopen: %+v %v", d, err)
	}
	e.s.Run = e.run
	e.mustDone(t)(e.s.Action(ctx, admin, "jellyfin", "update"))
	checkIssue(t, e.app(t, "jellyfin"), "")
	e.mustDone(t)(e.s.Action(ctx, admin, "jellyfin", "stop"))
	port := a.Ports["http"]
	if port == 0 {
		for _, p := range a.Ports {
			port = p
			break
		}
	}
	if port == 0 {
		t.Fatal("no port in test app")
	}
	e.s.Run = failingCompose{e.run, "start", fmt.Sprintf("Bind for 0.0.0.0:%d failed: port is already allocated user:private-password", port)}
	job = e.finish(t)(e.s.Action(ctx, admin, "jellyfin", "start"))
	if job.State != store.JobFailed || !strings.Contains(job.Error, "Port") || strings.Contains(job.Error, "private-password") {
		t.Fatalf("job: %q", job.Error)
	}
	checkIssue(t, e.app(t, "jellyfin"), "port_busy")
	d, err = e.s.Diagnosis(ctx, "jellyfin")
	if err != nil || d == nil || !strings.Contains(d.Title, fmt.Sprint(port)) || strings.Contains(d.Detail, "private-password") {
		t.Errorf("no safe port diagnosis: %+v %v", d, err)
	}
	e.s.Run = e.run
	e.mustDone(t)(e.s.Action(ctx, admin, "jellyfin", "start"))
	checkIssue(t, e.app(t, "jellyfin"), "")
}

func TestCommandFailureMessage(t *testing.T) {
	for _, tt := range []struct{ msg, want string }{
		{"Bind failed: address already in use", "Port"},
		{"no space left on device", "Speicherplatz"},
		{"permission denied", "Zugriff"},
		{"exec format error", "Architektur"},
		{"lookup registry: no such host", "Namensauflösung"},
		{"connection refused", "Verbindung"},
		{"unknown error", "gestartet"},
	} {
		err := &upError{&sysexec.ExitError{Cmd: "docker", Code: 1, Stderr: tt.msg + " token=secret"}}
		msg := message(err, "Fehler")
		if !strings.Contains(msg, tt.want) || strings.Contains(msg, "secret") || strings.Contains(msg, "Protokoll") || (tt.msg == "unknown error" && strings.Contains(msg, "Port")) {
			t.Errorf("%s: %q", tt.msg, msg)
		}
	}
}

func TestComposeFailureDoesNotExposeContent(t *testing.T) {
	e := newEnv(t)
	e.s.Run = failingCompose{e.run, "config", "invalid reference: password=private-password"}
	addUsageApp(t, e, store.App{ID: "demo", State: StateStopped})
	_, err := e.s.composeConfig(t.Context(), "demo")
	if err == nil || strings.Contains(message(err, "unknown"), "private-password") {
		t.Errorf("compose parser output exposed in message")
	}
}

// Docker supplies only the chosen project's container ID. Container output
// must never be copied into an HTTP response, even on an unknown failure.
type diagnosisRunner struct {
	t                      *testing.T
	status, stdout, stderr string
	oom, fail, logs        bool
}

func (r *diagnosisRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if err := sysexec.Authorize(ctx, c); err != nil {
		return sysexec.Result{}, err
	}
	args := c.Args()
	id := strings.Repeat("a", 64)
	if args[0] == "ps" {
		if r.fail {
			return sysexec.Result{}, errors.New("secret container output")
		}
		output := "{\"project\":\"oraos-demo-old\",\"name\":\"foreign\",\"state\":\"dead\",\"id\":\"" + strings.Repeat("b", 64) + "\"}\n"
		if r.status != "" {
			output += `{"project":"oraos-demo","name":"worker-1","state":"exited","status":"` + r.status + `","id":"` + id + `"}`
		}
		return sysexec.Result{Stdout: []byte(output)}, nil
	}
	if args[len(args)-1] != id {
		r.t.Fatalf("unexpected container %q", args)
	}
	switch args[1] {
	case "inspect":
		if !strings.Contains(args[3], ".State.OOMKilled") || !strings.Contains(args[3], ".State.StartedAt") {
			r.t.Fatal("inspect lacks OOM/start evidence")
		}
		b, _ := json.Marshal(map[string]any{"id": id, "oomKilled": r.oom, "exitCode": 137, "startedAt": "2026-03-01T10:30:00Z"})
		return sysexec.Result{Stdout: b}, nil
	case "logs":
		r.logs = true
		return sysexec.Result{Stdout: []byte(r.stdout), Stderr: []byte(r.stderr)}, nil
	}
	r.t.Fatalf("unexpected command %v", args)
	return sysexec.Result{}, nil
}

func TestDiagnosisTransitions(t *testing.T) {
	e := newEnv(t)
	addUsageApp(t, e, store.App{ID: "demo", Name: "Demo", State: StateRunning})
	r := &diagnosisRunner{t: t}
	e.s.Run = r
	ctx := t.Context()
	for _, tt := range []struct{ state, message, want string }{
		{StateUpdating, "", "busy"},
		{StateError, "Die App konnte nicht gestartet werden. Oft ist ein Port doch belegt – die Protokolle der App zeigen mehr.", "start"},
		{StateError, "Die App konnte nicht heruntergeladen werden. Bitte die Internetverbindung prüfen und es erneut versuchen.", "download"},
		{StateError, "private-password", "unknown"},
	} {
		if err := e.st.SetAppState(ctx, "demo", tt.state, tt.message); err != nil {
			t.Fatal(err)
		}
		d, err := e.s.Diagnosis(ctx, "demo")
		b, _ := json.Marshal(d)
		if err != nil || d == nil || d.Code != tt.want || strings.Contains(string(b), "private-password") || strings.Contains(string(b), "Port") {
			t.Errorf("expected %s, got %s (%v)", tt.want, b, err)
		}
	}
}

func TestDiagnosisCurrent(t *testing.T) {
	e := newEnv(t)
	addUsageApp(t, e, store.App{ID: "demo", Name: "Demo", State: StateRunning})
	r := &diagnosisRunner{t: t, status: "Exited (137) 2 seconds ago", oom: true}
	e.s.Run = r
	check := func(code string, logs bool) {
		t.Helper()
		r.logs = false
		d, err := e.s.Diagnosis(t.Context(), "demo")
		b, _ := json.Marshal(d)
		if err != nil || d == nil || d.Code != code || r.logs != logs || strings.Contains(string(b), "secret") || strings.Contains(string(b), "foreign") {
			t.Fatalf("expected %s (logs %v), got %s (%v) err=%v", code, logs, b, r.logs, err)
		}
		if code == "oom" || code == "exit" || code == "permission" {
			if d.Container != "worker-1" || d.ExitCode == nil || *d.ExitCode != 137 {
				t.Errorf("missing container data: %s", b)
			}
		}
	}
	check("oom", false)
	r.oom = false
	r.stdout = "2026-03-01T10:20:00Z no space left on device secret\n"
	r.stderr = "2026-03-01T10:31:00Z unknown secret\n"
	check("exit", true)
	r.stderr += "2026-03-01T10:31:03Z Permission denied /secret\n"
	check("permission", true)
	r.status = "Exited (0) 1 hour ago"
	check("ok", false)
	r.fail = true
	check("unavailable", false)
}
