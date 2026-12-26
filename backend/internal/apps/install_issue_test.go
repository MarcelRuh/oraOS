package apps

import (
	"encoding/json"
	"errors"
	"os"
	osuser "os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

func checkJobIssue(t *testing.T, j store.Job, id, code string) *AppIssue {
	t.Helper()
	var result struct {
		AppID string    `json:"appId"`
		Issue *AppIssue `json:"issue"`
	}
	if j.State != store.JobFailed || json.Unmarshal(j.Result, &result) != nil || result.AppID != id || result.Issue == nil || result.Issue.Code != code {
		t.Fatalf("want %s/%s on failed job, got %s %q %s", id, code, j.State, j.Error, j.Result)
	}
	d := result.Issue
	if d.Title == "" || d.TitleEn == "" || d.Detail == "" || d.DetailEn == "" || d.Hint == "" || d.HintEn == "" || strings.Contains(j.Error+string(j.Result), "private-value") {
		t.Fatalf("incomplete or unsafe diagnosis %q %s", j.Error, j.Result)
	}
	return d
}

func TestInstallIssueAfterRollback(t *testing.T) {
	e := newEnv(t)
	e.s.Registry = offlineRegistry("arm64")
	e.s.SystemDir = filepath.Join(t.TempDir(), "private-value")
	ctx := t.Context()
	movies := filepath.Join(e.s.SystemDir, "radarr", "movies")
	if err := os.MkdirAll(filepath.Dir(movies), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(movies, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	in := InstallInput{CatalogID: "radarr", Pool: SystemDisk}
	j := e.finish(t)(e.s.Install(ctx, admin, in))
	d := checkJobIssue(t, j, "radarr", "not_directory")
	if !strings.Contains(j.Error, "Ordner") || !strings.Contains(d.Detail, "movies") || !strings.Contains(d.DetailEn, "movies") {
		t.Fatalf("missing folder: %s %s", j.Error, j.Result)
	}
	if _, err := e.st.AppByID(ctx, "radarr"); !errors.Is(err, store.ErrNotFound) || e.s.lastIssue(ctx, "radarr") != nil {
		t.Fatalf("stale app after rollback: %v", err)
	}
	if err := os.Remove(movies); err != nil {
		t.Fatal(err)
	}
	e.mustDone(t)(e.s.Install(ctx, admin, in))
	saved, err := e.st.JobByID(ctx, j.ID)
	if err != nil || string(saved.Result) != string(j.Result) || e.s.lastIssue(ctx, "radarr") != nil {
		t.Fatal("retry lost the original diagnosis or inherited its failure")
	}
}

func TestInstallIssueDocker(t *testing.T) {
	for _, tc := range []struct{ verb, reason, code string }{
		{"config", "docker: 'compose' is not a docker command.", "compose_missing"},
		{"config", "open .env: permission denied", "permission"},
		{"up", "Bind for 0.0.0.0:7878 failed: port is already allocated", "port_busy"},
		{"pull", "tls: failed to verify certificate: x509: certificate has expired", "tls"},
		{"pull", "dial tcp: network is unreachable", "network"},
		{"pull", "unclassified", "download"},
		{"pull", "no matching manifest for linux/arm64/v8", "architecture"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			e := newEnv(t)
			e.s.SystemDir = t.TempDir()
			e.s.Run = failingCompose{e.run, tc.verb, tc.reason + " token=private-value"}
			j := e.finish(t)(e.s.Install(t.Context(), admin, InstallInput{CatalogID: "radarr", Pool: SystemDisk}))
			d := checkJobIssue(t, j, "radarr", tc.code)
			if tc.code == "port_busy" && !strings.Contains(d.Title, "7878") {
				t.Fatalf("missing port: %q", d.Title)
			}
			if !strings.Contains(d.Detail, "Exit-Code 1") || d.ExitCode != nil {
				t.Fatalf("compose exit code: %+v", d)
			}
		})
	}
}

func TestInstallIssueCustom(t *testing.T) {
	e := newEnv(t)
	e.s.SystemDir = t.TempDir()
	e.s.Run = failingCompose{e.run, "config", "invalid password private-value"}
	j := e.finish(t)(e.s.InstallCustom(t.Context(), admin, CustomInput{Name: "demo", Pool: SystemDisk, Compose: "services:\n  web:\n    image: nginx:latest\n"}))
	checkJobIssue(t, j, "demo", "config")
}

func TestInstallIssueCustomPortAfterRollback(t *testing.T) {
	e := newEnv(t)
	e.s.SystemDir = t.TempDir()
	j := e.finish(t)(e.s.InstallCustom(t.Context(), admin, CustomInput{Name: "demo", Pool: SystemDisk, Compose: "services:\n  web:\n    image: nginx:latest\n    ports: [\"443:80\"]\n"}))
	d := checkJobIssue(t, j, "demo", "port_busy")
	if !strings.Contains(d.Title, "443") || !strings.Contains(d.TitleEn, "443") {
		t.Fatalf("missing port: %s", j.Result)
	}
}

func TestInstallIssueChosenFolder(t *testing.T) {
	e := newEnv(t)
	e.s.SystemDir = t.TempDir()
	dir := filepath.Join(e.s.SystemDir, "radarr")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "media"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	j := e.finish(t)(e.s.Install(t.Context(), admin, InstallInput{CatalogID: "radarr", Pool: SystemDisk, Settings: map[string]string{FolderKey("movies"): DefaultFolder("radarr", "media")}}))
	d := checkJobIssue(t, j, "radarr", "not_directory")
	if !strings.Contains(d.Detail, "movies") {
		t.Fatalf("missing volume: %s", j.Result)
	}
}

func TestInstallIssueStorage(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{sysexec.ErrZFSUnavailable, "zfs"},
		{sysexec.ErrTimeout, "timeout"},
		{syscall.EIO, "io"},
		{syscall.ENOMEM, "memory"},
		{syscall.EPERM, "permission"},
		{osuser.UnknownUserError("oraos-share"), "share_user"},
		{errArch(Localized{De: "Test", En: "Test"}), "architecture"},
		{svc.Conflict("restore_pending", "private-value"), "restore_pending"},
	} {
		if got := failureCode(tc.err); got != tc.code || issue(got) == nil {
			t.Errorf("want %s, got %s", tc.code, got)
		}
	}
}

func TestInstallIssueUnknown(t *testing.T) {
	e := newEnv(t)
	e.s.SystemDir = t.TempDir()
	e.s.Prepare = func(string) error { return errors.New("private-value") }
	j := e.finish(t)(e.s.Install(t.Context(), admin, InstallInput{CatalogID: "radarr", Pool: SystemDisk}))
	d := checkJobIssue(t, j, "radarr", "unknown")
	if !strings.Contains(d.Detail, "movies") || j.Error == "Die Installation hat nicht geklappt." {
		t.Fatalf("missing step: %s %s", j.Error, j.Result)
	}
}
