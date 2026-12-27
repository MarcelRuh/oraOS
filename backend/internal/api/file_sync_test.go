package api

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"oraos/internal/files"
)

func TestFileSyncAPI(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	for _, p := range []string{"src", "dst"} {
		if err := os.Mkdir(filepath.Join(dir, p), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "hello"), []byte("sync"), 0600); err != nil {
		t.Fatal(err)
	}
	e.srv.FileSync = &files.SyncJobs{Folders: &files.FolderJobs{Files: &files.Service{SystemRoot: dir, Store: e.st}, Context: t.Context()}}
	e.setup()
	const base = "/api/v1/file-sync"
	var v files.SyncView
	e.call("GET", base, nil, 200, &v)
	p := v.Plan
	p.Source = "/DATA/src"
	p.Targets = []string{"/DATA/dst"}
	e.call("PUT", base, p, 200, &v)
	e.call("PUT", base, p, 409, nil)
	req := map[string]string{"revision": v.Plan.Revision}
	e.call("POST", base+"/run", req, 409, nil)
	for _, phase := range []string{"preview", "run"} {
		e.call("POST", base+"/"+phase, req, 200, nil)
		deadline := time.Now().Add(10 * time.Second)
		for e.srv.FileSync.Running() && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		e.call("GET", base, nil, 200, &v)
		if phase == "preview" {
			if v.Status.Token == "" || v.Status.Phase != "ready" {
				t.Fatal(v)
			}
			req["token"] = v.Status.Token
		} else if v.Status.Phase != "done" || v.Status.Transferred != 4 {
			t.Fatal(v)
		}
	}
}
