package apps

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// crashRunner beantwortet „docker ps“ je nach Zahl der bisherigen Starts.
type crashRunner struct {
	*protectionRunner
	mu    sync.Mutex
	state func(ups int) string
}

func (r *crashRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a := c.Args(); c.Program() == sysexec.Docker && a[0] == "ps" {
		return sysexec.Result{Stdout: []byte(r.state(len(r.overrides)))}, nil
	}
	return r.protectionRunner.Run(ctx, c)
}

func TestSettle(t *testing.T) {
	line := func(state, status string) listedContainer {
		return listedContainer{Names: "c", State: state, Status: status}
	}
	for _, tc := range []struct {
		c    listedContainer
		want bool
	}{
		{line("running", "Up 3 seconds (health: starting)"), false},
		{line("running", "Up 3 minutes (unhealthy)"), false},
		{line("exited", "Exited (0) 2 seconds ago"), false},
		{line("exited", "Exited (1) 2 seconds ago"), true},
		{line("restarting", "Restarting (1) 2 seconds ago"), true},
		{line("dead", "Dead"), true},
	} {
		if got := len(failingContainers([]listedContainer{tc.c})) > 0; got != tc.want {
			t.Errorf("%s %s: %v", tc.c.State, tc.c.Status, got)
		}
	}
}

func revertEnv(t *testing.T) (*env, *protectionRunner, string) {
	t.Helper()
	e := newEnv(t)
	ctx := t.Context()
	const id = "nextcloud"
	e.mustDone(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: id, Pool: "tank", Settings: settingsFor[id]}))
	ds, err := e.stor.Dataset(ctx, "tank/appdata/"+id)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := e.s.composeConfig(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	images, _, err := composeImages(raw, id)
	if err != nil {
		t.Fatal(err)
	}
	r := &protectionRunner{next: e.s.Run, digests: map[string]string{}}
	for name, ref := range images {
		cid := fmt.Sprintf("%064x", len(r.entries)+1)
		r.entries = append(r.entries, psEntry{ID: cid, Service: name, State: "running", Image: ref})
		repo, _, _ := strings.Cut(ref, ":")
		r.digests["sha256:"+cid] = repo + "@sha256:" + cid
	}
	e.s.Run = r
	if err := e.s.SetAutoUpdate(ctx, admin, id, true); err != nil {
		t.Fatal(err)
	}
	return e, r, e.s.hostPath(ds.Mountpoint)
}

// Ohne Update-Schutz kehrt nur die Version zurück, Daten bleiben, wie sie sind.
func TestUpdateRevertsVersion(t *testing.T) {
	e, r, data := revertEnv(t)
	putLive(t, data, "neu geschrieben")
	e.run.set("up", true)
	job := e.finish(t)(e.s.Action(t.Context(), SystemActor, "nextcloud", "update"))
	if job.State != store.JobFailed || !strings.Contains(job.Error, "vorherige Version läuft wieder") || len(r.overrides) == 0 {
		t.Fatalf("Update: %+v, %v", job, r.overrides)
	}
	for _, ref := range r.overrides[len(r.overrides)-1] {
		if !strings.Contains(ref, "@sha256:") {
			t.Errorf("nicht das vorige Image: %s", ref)
		}
	}
	if d := e.s.lastIssue(t.Context(), "nextcloud"); d == nil || d.Code != "version_reverted" {
		t.Fatalf("Diagnose %+v", d)
	}
	wantFiles(t, data, "neu geschrieben", liveFiles...)
	if app := e.app(t, "nextcloud"); app.AutoUpdate || app.State != StateRunning {
		t.Fatalf("Status: %s auto=%v", app.State, app.AutoUpdate)
	}
}

// „up“ gelingt, aber die neue Version stürzt danach immer wieder ab.
func TestUpdateRevertsCrashLoop(t *testing.T) {
	ps := func(state, status string) string {
		return `{"ID":"1","Names":"oraos-nextcloud-app-1","State":"` + state + `","Status":"` + status + `","Project":"oraos-nextcloud","Service":"app"}` + "\n"
	}
	for _, tc := range []struct {
		name  string
		state func(ups int) string
		job   string
		auto  bool
	}{
		{"stürzt ab", func(ups int) string {
			if ups == 0 {
				return ps("restarting", "Restarting (1) 1 second ago")
			}
			return ps("running", "Up 5 seconds")
		}, store.JobFailed, false},
		{"braucht lange", func(int) string { return ps("running", "Up 5 seconds (health: starting)") }, store.JobDone, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r, _ := revertEnv(t)
			c := &crashRunner{protectionRunner: r}
			// Vor dem Update läuft die App.
			first := true
			c.state = func(ups int) string {
				if first {
					first = false
					return ps("running", "Up 2 days")
				}
				return tc.state(ups)
			}
			e.s.Run, e.s.SettleStep = c, time.Millisecond
			e.s.order.wait = func(ctx context.Context, _ time.Duration) bool { return ctx.Err() == nil }
			job := e.finish(t)(e.s.Action(t.Context(), SystemActor, "nextcloud", "update"))
			if app := e.app(t, "nextcloud"); job.State != tc.job || app.State != StateRunning || app.AutoUpdate != tc.auto {
				t.Fatalf("%+v, Status %s auto=%v, %v", job, app.State, app.AutoUpdate, r.overrides)
			}
			if tc.job == store.JobDone && slices.Contains(r.commands, "--file") {
				t.Fatal("unnötig zurückgekehrt")
			}
		})
	}
}

func codeOf(err error) string {
	var se *svc.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}
