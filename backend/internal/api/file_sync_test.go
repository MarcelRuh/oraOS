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
	const base = "/api/v1/file-sync"
	e.call("GET", base+"/rescue", nil, 401, nil)
	e.call("GET", base+"/catalog", nil, 401, nil)
	e.call("POST", base+"/recover", nil, 401, nil)
	e.call("GET", base+"/rescue-log?id=bad", nil, 401, nil)
	e.call("GET", base+"/luks", nil, 401, nil)
	e.call("POST", base+"/luks", nil, 401, nil)
	e.setup()
	e.call("GET", base+"/rescue-log?id=bad", nil, 409, nil)
	e.call("GET", base+"/luks", nil, 200, nil)
	e.call("POST", base+"/luks", map[string]string{"action": "unlock"}, 403, nil, noCSRF)
	e.call("GET", base+"/rescue?token=wrong&offset=bad", nil, 409, nil)
	e.call("POST", base+"/recover", map[string]string{"mode": "salvage"}, 403, nil, noCSRF)
	e.call("POST", base+"/recover", map[string]string{"mode": "emergency"}, 403, nil, noCSRF)
	var v files.SyncView
	e.call("GET", base, nil, 200, &v)
	p := v.Plan
	p.Catalog = true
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

	var inventory files.Inventory
	e.call("GET", base+"/catalog?q=HELLO", nil, 200, &inventory)
	if len(inventory.Matches) != 1 || inventory.Matches[0].Path != "hello" {
		t.Fatal(inventory)
	}
	var protection files.ProtectionPage
	e.call("GET", base+"/protection?revision="+v.Plan.Revision, nil, 200, &protection)
	if len(protection.Rows) != 1 || protection.Rows[0].Copies != 1 {
		t.Fatal(protection)
	}
	e.call("POST", base+"/recover", req, 400, nil)
	m := inventory.Matches[0]
	q := files.Recovery{Mode: "heal", Revision: m.Revision, Target: m.Target, Stamp: m.Stamp, Prefix: ".", Path: "."}
	e.call("POST", base+"/recover", q, 400, nil)
	q.Confirm = true
	q.Stamp++
	e.call("POST", base+"/recover", q, 409, nil)
	q = files.Recovery{Mode: "emergency", Revision: m.Revision, Prefix: ".", Path: ".", Folder: "/DATA/src", Disks: []string{"/DATA/dst"}, Confirm: true}
	e.call("POST", base+"/recover", q, 409, nil)
	e.call("POST", base+"/enqueue", req, 409, nil)
	e.call("POST", base+"/dispatch", req, 409, nil)
	e.call("POST", base+"/adopt", req, 409, nil)
	e.call("POST", base+"/replace", req, 409, nil)
	var page files.SyncPage
	e.call("GET", base+"/history", nil, 200, &page)
	if len(page.Rows) != 3 || page.Rows[1].Path != "hello" || page.Rows[2].Action != "started" || page.Rows[0].Action != "run · done" {
		t.Fatal(page)
	}
	e.call("POST", base+"/new", req, 200, &v)
	if len(v.Plans) != 2 {
		t.Fatal(v)
	}
	e.call("POST", base+"/select", map[string]string{"revision": v.Plan.Revision, "token": req["revision"]}, 200, &v)
	if v.Plan.Source != p.Source {
		t.Fatal(v)
	}
}
