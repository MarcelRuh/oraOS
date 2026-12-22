package api

import (
	"testing"

	"oraos/internal/apps"
	"oraos/internal/backup"
	"oraos/internal/files"
	"oraos/internal/storage"
	"oraos/internal/vmbackup"
	"oraos/internal/vms"
)

func TestAppBackupOfflineTarget(t *testing.T) {
	e := newEnv(t)
	e.srv.Apps = &apps.Service{Store: e.st, Run: e.fs, Storage: &storage.Service{Store: e.st, Run: e.fs}, Dir: t.TempDir()}
	e.srv.AppBackups = &backup.Scheduler{Store: e.st, Apps: e.srv.Apps}
	e.setup()
	e.fail("GET", "/api/v1/app-backups?folder=%40backup%3Amissing", nil, 409, "target_offline")
}

func TestVMBackupAPI(t *testing.T) {
	e := newEnv(t)
	const (
		base     = "/api/v1/vm-backups"
		settings = base + "/settings"
		one      = "/api/v1/vms/0123456789abcdef/backup"
	)
	e.srv.VMs = vms.New(e.fs, e.st, &files.Service{SystemRoot: t.TempDir()}, true)
	e.srv.VMBackups = &vmbackup.Scheduler{Store: e.st, VMs: e.srv.VMs}
	routes := []struct{ method, path string }{
		{"GET", "/api/v1/backup-targets"}, {"POST", one}, {"GET", base}, {"DELETE", base}, {"POST", base + "/restore"},
		{"GET", settings}, {"PUT", settings}, {"POST", base + "/run"},
	}
	for _, r := range routes {
		e.call(r.method, r.path, nil, 401, nil)
	}
	e.setup()
	for _, r := range routes {
		if r.method != "GET" {
			e.call(r.method, r.path, map[string]any{}, 403, nil, noCSRF)
		}
	}

	var targets struct{ Items []struct{ ID string } }
	e.call("GET", "/api/v1/backup-targets", nil, 200, &targets)
	if targets.Items == nil {
		t.Fatal("Zielliste fehlt")
	}
	e.fail("GET", base+"?folder=@backup:missing", nil, 409, "target_offline")

	var list struct {
		Folder  string
		Backups []vms.BackupInfo
	}
	e.call("GET", base, nil, 200, &list)
	if list.Folder != "" || list.Backups == nil {
		t.Errorf("Ohne Ordner: %+v", list)
	}
	e.fail("POST", base+"/run", map[string]any{}, 400, "no_folder")
	e.fail("DELETE", base+"?file=x", nil, 400, "invalid_backup")

	var v vmbackup.View
	e.call("GET", settings, nil, 200, &v)
	if v.Enabled || v.Time != "04:00" || v.Keep != 7 || v.VMs == nil {
		t.Errorf("Voreinstellung: %+v", v)
	}
	in := map[string]any{"enabled": true, "folder": "/DATA/VMs", "time": "05:30", "keep": 2, "vms": []string{"0123456789abcdef"}}
	e.call("PUT", settings, in, 200, &v)
	if !v.Enabled || v.Folder != "/DATA/VMs" || v.Time != "05:30" || v.Keep != 2 || len(v.VMs) != 1 {
		t.Errorf("Gespeichert: %+v", v)
	}
	in["time"] = "5:30"
	e.fail("PUT", settings, in, 400, "invalid_time")

	// Ohne Ordner gilt der aus dem Zeitplan.
	e.call("GET", base, nil, 200, &list)
	if list.Folder != "/DATA/VMs" || list.Backups == nil {
		t.Errorf("Ordner des Zeitplans: %+v", list)
	}
	e.fail("GET", base+"?folder=x", nil, 400, "invalid_target")
	// Im Entwicklungsmodus gibt es keine VMs.
	e.fail("POST", one, map[string]any{"folder": "/DATA/VMs"}, 503, "vm_unavailable")
	e.fail("POST", base+"/restore", map[string]any{"file": "x", "name": "Neu"}, 503, "vm_unavailable")
	e.fail("POST", base+"/run", map[string]any{}, 503, "vm_unavailable")
}
