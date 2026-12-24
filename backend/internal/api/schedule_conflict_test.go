package api

import (
	"oraos/internal/apps"
	"oraos/internal/backup"
	"oraos/internal/files"
	"oraos/internal/vmbackup"
	"oraos/internal/vms"
	"testing"
)

func TestBackupScheduleRevision(t *testing.T) {
	for _, kind := range []string{"app", "vm", "folder"} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t)
			e.srv.Apps = &apps.Service{Store: e.st, Run: e.fs, Dir: t.TempDir()}
			e.srv.AppBackups = &backup.Scheduler{Store: e.st, Apps: e.srv.Apps}
			e.srv.VMs = vms.New(e.fs, e.st, &files.Service{SystemRoot: t.TempDir()}, true)
			e.srv.VMBackups = &vmbackup.Scheduler{Store: e.st, VMs: e.srv.VMs}
			e.srv.Folders = &files.FolderJobs{Files: &files.Service{Store: e.st}}
			e.setup()
			path := "/api/v1/" + kind + "-backups/settings"
			read := func(method string, body any) map[string]any {
				t.Helper()
				var v map[string]any
				e.call(method, path, body, 200, &v)
				if kind == "folder" {
					return v["plan"].(map[string]any)
				}
				return v
			}
			input := func(rev any, tm string) map[string]any {
				body := map[string]any{"enabled": false, "time": tm, "folder": ""}
				if rev != nil {
					body["revision"] = rev
				}
				if kind != "folder" {
					body["keep"] = 7
				}
				return body
			}
			first := read("GET", nil)
			saved := read("PUT", input(first["revision"], "10:20"))
			e.fail("PUT", path, input(first["revision"], "11:30"), 409, "backup_plan_changed")
			now := read("GET", nil)
			if now["time"] != "10:20" || now["revision"] != saved["revision"] || now["revision"] == first["revision"] {
				t.Fatal("Plan oder Stand nach Konflikt falsch", now)
			}
			next := read("PUT", input(now["revision"], "12:00"))
			legacy := read("PUT", input(nil, "13:00"))
			if legacy["time"] != "13:00" || legacy["revision"] == next["revision"] {
				t.Fatal("Änderung aus älterem Client nicht erfasst")
			}
			e.fail("PUT", path, input(next["revision"], "14:00"), 409, "backup_plan_changed")
		})
	}
}
