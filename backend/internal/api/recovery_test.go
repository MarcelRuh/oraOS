package api

import (
	"oraos/internal/backupdest"
	"oraos/internal/store"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRecoveryDiscovery(t *testing.T) {
	got := recoveryPools("pool: tank\n  id: 18446744073709551615\n state: ONLINE\nconfig: /dev/private\npool: other\n id: bad\nstate: ONLINE\n pool: old\nid: 19\nstate: DEGRADED\n")
	if len(got) != 2 || got[0].ID != "18446744073709551615" || got[1].Name != "old" || got[1].State != "DEGRADED" {
		t.Fatal(got)
	}
}

func TestArchiveProof(t *testing.T) {
	e := cryptEnv(t)
	ctx := t.Context()
	if _, err := e.st.CreateApp(ctx, store.App{ID: "radarr", Name: "Radarr", State: "running"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix() + 100
	set := func(key, raw string) {
		if err := e.st.SetSetting(ctx, key, strings.ReplaceAll(raw, "$time", strconv.FormatInt(now-1, 10))); err != nil {
			t.Fatal(err)
		}
	}
	set("backup.schedule", `{"revision":"r1","enabled":true,"folder":"/DATA/save"}`)
	set("backup.status", `{"planRevision":"r1","lastRun":$time,"items":[{"app":"radarr","ok":true,"file":"radarr/new.tar.gz"}]}`)
	for _, x := range []struct {
		file string
		want bool
	}{{"old", false}, {"new", true}} {
		set("backup.checks", `{"checks":[{"file":"radarr/`+x.file+`.tar.gz","kind":"app","folder":"/DATA/save","ok":true,"checkedAt":$time}]}`)
		r := systemReport{At: now}
		e.srv.coverage(ctx, &r, &reportHistory{Since: map[string]int64{}})
		if len(r.Coverage) == 0 || r.Coverage[0].Name != "Radarr" || (r.Coverage[0].Verified > 0) != x.want {
			t.Fatal(r.Coverage)
		}
	}
}
func TestMissingBackupDisk(t *testing.T) {
	r := systemReport{At: 100, Preferences: reportPreferences{Alerts: true}}
	h := reportHistory{}
	id := "@backup:a"
	live := []backupdest.Target{{ID: id, Name: "/mnt/usb"}}
	track := func(t []backupdest.Target) { r.trackExternal(&h, map[string]bool{id: true}, t) }
	n := 0
	check := func() { r.messages(&h, func(a, b, c, d string) { n++ }) }
	track(live)
	for i := 1; i <= 5; i++ {
		r.At += daySeconds
		track([]backupdest.Target{{ID: "@backup:b", Name: "/mnt/usb"}})
		r.At += 7*daySeconds - 1
		check()
		if n != i-1 {
			t.Fatal("too soon")
		}
		r.At++
		check()
		check()
		if n != i {
			t.Fatal("missing or duplicate", n)
		}
		track(live)
	}
}
func TestRecoveryAccess(t *testing.T) {
	e := newEnv(t)
	const path = "/api/v1/system/recovery"
	e.call("GET", path, nil, 401, nil)
	e.setup()
	e.call("GET", path, nil, 200, nil)
}

func TestManualBackupReceipt(t *testing.T) {
	e := cryptEnv(t)
	ctx := t.Context()
	e.st.RecordBackup(ctx, "vm", "/DATA/a", false)
	e.st.RecordBackup(ctx, "vm", "/DATA/a", true)
	e.st.RecordBackup(ctx, "app", "/DATA/b", false)
	r := systemReport{At: time.Now().Unix() + 1}
	e.srv.coverage(ctx, &r, &reportHistory{Since: map[string]int64{}})
	if len(r.Destinations) != 2 {
		t.Fatal(r.Destinations)
	}
	for _, d := range r.Destinations {
		if d.Copied == 0 || d.Verified != 0 || (d.Restored != 0) != (d.Source == "vm") {
			t.Fatal(d)
		}
	}
}

func TestRecoveryComparison(t *testing.T) {
	saved := map[string]string{"a": "1", "b": "2", "c": "3", "d": "4"}
	got := comparePools(saved, map[string]string{"a": "1", "b": "22", "new": "3"})
	for i, want := range []string{"same", "different", "renamed", "offline"} {
		if got[i].Match != want {
			t.Fatal(got)
		}
	}
	if comparePools(saved, nil)[0].Match != "unknown" {
		t.Fatal("no scan")
	}
}
