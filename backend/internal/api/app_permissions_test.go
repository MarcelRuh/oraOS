package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"oraos/internal/apps"
	"oraos/internal/dirperm"
	"oraos/internal/storage"
	"oraos/internal/store"
	"oraos/internal/sysexec"
)

func TestAppPermissionsAccess(t *testing.T) {
	e := newEnv(t)
	const path = "/api/v1/apps/example/permissions"
	e.call("GET", path, nil, 401, nil)
	e.setup()
	e.srv.Apps = &apps.Service{Store: e.st, Run: e.fs, Storage: &storage.Service{Store: e.st, Run: e.fs}, Dir: t.TempDir()}
	e.call("GET", path, nil, 404, nil)
	e.call("POST", path, map[string]any{"path": "/tmp", "uid": 12}, 400, nil)
}

type permissionConfig []byte

func (cfg permissionConfig) Run(context.Context, sysexec.Cmd) (sysexec.Result, error) {
	return sysexec.Result{Stdout: cfg}, nil
}

func TestAppPermissionsAPI(t *testing.T) {
	e := newEnv(t)
	e.setup()
	root := t.TempDir()
	path := root + "/plex"
	if err := os.MkdirAll(path+"/serien", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, path+"/link"); err != nil {
		t.Fatal(err)
	}
	e.srv.Apps = &apps.Service{
		Store:   e.st,
		Run:     permissionConfig(fmt.Appendf(nil, `{"services":{"app":{"user":"40987:40986","volumes":[%q]}}}`, path+":/media")),
		Storage: &storage.Service{Store: e.st, Run: e.fs},
		Dir:     t.TempDir() + "/apps", SystemDir: t.TempDir(),
		ShareIDs:    func() (string, string) { return "40987", "40986" },
		FolderRoots: func(context.Context) []string { return []string{root} },
		PermissionRoots: func(context.Context) func(string) (*os.File, string, error) {
			return func(p string) (*os.File, string, error) {
				if p != path {
					return nil, "", os.ErrPermission
				}
				fd, err := os.Open(p)
				return fd, "raid", err
			}
		},
	}
	var accepted struct {
		JobID string `json:"jobId"`
	}
	if _, err := e.st.CreateApp(t.Context(), store.App{ID: "shared", Name: "Shared", Custom: true, Pool: apps.SystemDisk, State: apps.StateStopped, Ports: map[string]int{}, Settings: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	const route = "/api/v1/apps/shared/permissions"
	var opts apps.AppPermissionOptions
	e.call("GET", route, nil, 200, &opts)
	if len(opts.PermissionFolders) != 1 || opts.PermissionFolders[0].Path != path {
		t.Fatal(opts)
	}
	ids := []string{opts.PermissionFolders[0].ID}
	e.call("POST", route, apps.PermissionInput{SetPermissions: ids, RecursivePermissions: ids}, 202, &accepted)
	j := e.waitJob(accepted.JobID)
	if err := e.srv.Apps.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	var counts struct{ PermissionsChanged, PermissionsSkipped int }
	if j.State != store.JobDone || json.Unmarshal(j.Result, &counts) != nil || counts.PermissionsChanged != 2 || counts.PermissionsSkipped != 1 {
		t.Fatalf("%s %s", j.Error, j.Result)
	}
	if bits, err := dirperm.AccessBits(path+"/serien", 40987, 40986); err != nil || bits != 7 {
		t.Fatal(bits, err)
	}
}
