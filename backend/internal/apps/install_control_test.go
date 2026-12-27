package apps

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oraos/internal/store"
	"oraos/internal/sysexec"
)

type pausePull struct {
	sysexec.Runner
	atPull  chan struct{}
	started bool
}

func (p *pausePull) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if a := c.Args(); c.Program() == sysexec.Docker && len(a) > 7 {
		switch a[7] {
		case "up":
			p.started = true
		case "pull":
			close(p.atPull)
			select {
			case <-ctx.Done():
				return sysexec.Result{}, ctx.Err()
			case <-time.After(15 * time.Second):
				return sysexec.Result{}, context.DeadlineExceeded
			}
		}
	}
	return p.Runner.Run(ctx, c)
}

func TestCancelInstallation(t *testing.T) {
	for _, custom := range []bool{false, true} {
		e := newEnv(t)
		e.s.SystemDir = t.TempDir()
		runner := &pausePull{Runner: e.run, atPull: make(chan struct{})}
		e.s.Run = runner
		ctx := t.Context()
		id := "radarr"
		var j store.Job
		var err error
		if custom {
			id = "demo"
			j, err = e.s.InstallCustom(ctx, admin, CustomInput{Name: id, Pool: SystemDisk, Compose: "services:\n  web:\n    image: nginx:latest\n"})
		} else {
			j, err = e.s.Install(ctx, admin, InstallInput{CatalogID: id, Pool: SystemDisk})
		}
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-runner.atPull:
		case <-time.After(8 * time.Second):
			t.Fatal("kein Download")
		}
		other := admin
		other.UserID++
		if e.s.CancelInstall(other, j.ID) == nil {
			t.Fatal("fremder Auftrag")
		}
		if err = e.s.CancelInstall(admin, j.ID); err != nil {
			t.Fatal(err)
		}
		j = e.finishJob(t, j, nil)
		if runner.started || j.State != store.JobFailed || !strings.Contains(string(j.Result), `"cancelled":true`) || e.s.CancelInstall(admin, j.ID) == nil {
			t.Fatal(j)
		}
		if _, err = e.st.AppByID(ctx, id); !errors.Is(err, store.ErrNotFound) {
			t.Fatal(err)
		}
		if _, err = os.Stat(filepath.Join(e.s.SystemDir, id)); err != nil {
			t.Fatal("Nutzdaten", err)
		}
	}
}

func TestInstallRetry(t *testing.T) {
	for _, step := range []string{"config", "pull", "up"} {
		t.Run(step, func(t *testing.T) {
			e := newEnv(t)
			ctx := t.Context()
			e.s.SystemDir = t.TempDir()
			e.run.set(step, true)
			j := e.finish(t)(e.s.Install(ctx, admin, InstallInput{CatalogID: "radarr", Pool: SystemDisk}))
			other := admin
			other.UserID++
			if j.State != store.JobFailed || e.s.RetryUntil(j.ID, admin.UserID) == 0 || e.s.RetryUntil(j.ID, other.UserID) != 0 {
				t.Fatal(j)
			}
			if _, err := e.s.RetryInstall(ctx, other, j.ID); err == nil {
				t.Fatal("fremder Auftrag")
			}
			e.run.set(step, false)
			e.mustDone(t)(e.s.RetryInstall(ctx, admin, j.ID))
			if _, err := e.s.RetryInstall(ctx, admin, j.ID); err == nil {
				t.Fatal("doppelt")
			}
		})
	}
}

func TestCustomInstallRetry(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t)
	e.s.SystemDir = t.TempDir()
	in := CustomInput{Name: "demo", Pool: SystemDisk, Compose: "services:\n  web:\n    image: nginx:latest\n", Env: "TOKEN=private-value"}
	e.run.set("config", true)
	j := e.finish(t)(e.s.InstallCustom(ctx, admin, in))
	if j.State != store.JobFailed || strings.Contains(string(j.Result)+j.Error, "private-value") {
		t.Fatal("Auftrag")
	}
	e.s.Now = func() time.Time { return time.Now().Add(time.Hour) }
	if _, err := e.s.RetryInstall(ctx, admin, j.ID); err == nil {
		t.Fatal("abgelaufen")
	}
	e.s.Now = nil
	j = e.finish(t)(e.s.InstallCustom(ctx, admin, in))
	e.run.set("config", false)
	e.mustDone(t)(e.s.RetryInstall(ctx, admin, j.ID))
}

// Der Download ist gerade fertig, die Startmeldung aber noch nicht beim
// Browser. Auch ein Abbruch in genau diesem Fenster muss gültig bleiben.
func TestCancelAfterPull(t *testing.T) {
	for _, early := range []bool{true, false} {
		e := newEnv(t)
		if err := e.s.acquire("demo", "install"); err != nil {
			t.Fatal(err)
		}
		wait, resume := make(chan struct{}), make(chan struct{})
		j, err := e.s.startJob(t.Context(), admin, JobInstall, "demo", func(ctx context.Context, progress progressFn) (any, error) {
			if early {
				close(wait)
				<-resume
			}
			progress(.85, "start")
			if !early {
				close(wait)
				<-resume
			}
			return nil, ctx.Err()
		}, "Fehler")
		if err != nil {
			t.Fatal(err)
		}
		<-wait
		cancelled := e.s.CancelInstall(admin, j.ID) == nil
		close(resume)
		done := e.finishJob(t, j, nil)
		if early != cancelled || early != strings.Contains(string(done.Result), `"cancelled":true`) {
			t.Fatalf("early=%t accepted=%t %s", early, cancelled, done.Result)
		}
	}
}
