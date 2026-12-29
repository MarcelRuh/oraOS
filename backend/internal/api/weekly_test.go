package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"oraos/internal/backupdest"
	"oraos/internal/files"
	"oraos/internal/notify"
)

func TestSyncState(t *testing.T) {
	const now = int64(100 * daySeconds)
	ago := func(d int64) int64 { return now - d*daySeconds }
	for name, c := range map[string]struct {
		d     files.Destination
		p     files.SyncPlan
		known bool
		want  string
	}{
		"ohne Plan":              {files.Destination{Success: now}, files.SyncPlan{}, false, "missing"},
		"pausiert":               {files.Destination{Success: now}, files.SyncPlan{Held: true, Daily: true}, true, "missing"},
		"täglich aktuell":        {files.Destination{Success: now - 3600, Since: 1}, files.SyncPlan{Daily: true}, true, "done"},
		"täglich zu alt":         {files.Destination{Success: ago(2), Since: 1}, files.SyncPlan{Daily: true}, true, "late"},
		"wöchentlich":            {files.Destination{Success: ago(6), Since: 1}, files.SyncPlan{Daily: true, Frequency: "weekly"}, true, "done"},
		"monatlich zu alt":       {files.Destination{Success: ago(33), Since: 1}, files.SyncPlan{Daily: true, Frequency: "monthly"}, true, "late"},
		"Wechselplatte":          {files.Destination{Success: ago(10), Since: 1, Missing: true}, files.SyncPlan{Daily: true, Rotate: true}, true, "done"},
		"Wechselplatte, Frist":   {files.Destination{Success: ago(10), Since: 1}, files.SyncPlan{Daily: true, Rotate: true, WarnDays: 7}, true, "late"},
		"Frist überschritten":    {files.Destination{Success: now, Since: 1, Overdue: true}, files.SyncPlan{Daily: true}, true, "late"},
		"neu":                    {files.Destination{Since: now - 60}, files.SyncPlan{Daily: true}, true, "pending"},
		"nie gelaufen":           {files.Destination{Since: ago(3)}, files.SyncPlan{Daily: true}, true, "late"},
		"ohne jeden Nachweis":    {files.Destination{}, files.SyncPlan{Daily: true}, true, "unknown"},
		"Zeitstempel in Zukunft": {files.Destination{Success: now + 60, Since: 1}, files.SyncPlan{Daily: true}, true, "unknown"},
	} {
		if got := syncState(c.d, c.p, c.known, now); got != c.want {
			t.Errorf("%s: %s statt %s", name, got, c.want)
		}
	}
}

func TestBackupOverview(t *testing.T) {
	const now = int64(100 * daySeconds)
	plan := files.SyncPlan{Source: "/DATA/family", Targets: []string{"@backup:a", "@backup:b"}, Daily: true}
	five := 5
	r := systemReport{At: now, Preferences: reportPreferences{Backups: backupsWeekly}, absent: map[string]bool{"lxc": true}, Missing: []string{"vms", "lxc"},
		plans: []files.SyncPlan{plan}, syncs: 2,
		Destinations: []files.Destination{{Source: plan.Source, Target: "@backup:a", Success: now - 60, Since: 1}, {Source: plan.Source, Target: "@backup:b", Success: now - 3*daySeconds, Since: 1, Missing: true},
			{Source: "app", Target: "@backup:b", Missing: true}},
		Coverage: []coverageItem{{Kind: "app", Name: "family-app", State: "done", Last: now - 60}, {Kind: "app", State: "failed", Last: now}, {Kind: "app", State: "pending"},
			{Kind: "app", State: "neuer Zustand"}, {Kind: "folder", Name: "/DATA/family", State: "missing"}, {Kind: "folder", Name: "/DATA/other", State: "missing"}, {Kind: "folder", State: "partial"}},
		BackupDisks: []backupForecast{{At: now, poolForecast: poolForecast{TotalBytes: 100, FreeBytes: 50, Days: &five}}, {poolForecast: poolForecast{}}, {At: now, poolForecast: poolForecast{TotalBytes: 100, FreeBytes: 50}}},
	}
	h := reportHistory{}
	r.overview(&h)
	kinds := map[string]overviewKind{}
	for _, k := range r.Overview.Kinds {
		kinds[k.Kind] = k
	}
	if _, ok := kinds["lxc"]; ok || len(kinds) != 4 {
		t.Fatal(kinds)
	}
	if k := kinds["app"]; k.Total != 4 || k.Current != 1 || k.Problems != 1 || k.Pending != 1 || k.Unknown != 1 || k.Last != now-60 {
		t.Fatal(k)
	}
	if k := kinds["folder"]; k.Total != 2 || k.Unplanned != 2 || k.Current != 0 {
		t.Fatal(k)
	}
	if k := kinds["sync"]; k.Total != 2 || k.Current != 1 || k.Problems != 1 {
		t.Fatal(k)
	}
	if k := kinds["vm"]; !k.Unavailable || k.Current != 0 {
		t.Fatal(k)
	}
	want := map[string]int{"failed app": 1, "unknown app": 1, "unavailable vm": 1, "missing folder": 1, "partial folder": 1, "late sync": 1, "target target": 1, "space target": 1}
	for _, i := range r.Overview.Issues {
		if want[i.Code+" "+i.Kind] != i.Count {
			t.Error(i)
		}
	}
	if len(r.Overview.Issues) != len(want) || r.Overview.Open != 8 {
		t.Fatal(r.Overview)
	}
	var sent [][3]string
	send := func(level, title, msg, source string) { sent = append(sent, [3]string{level, source, msg}) }
	r.weekly(&h, send)
	if len(sent) != 1 || sent[0][0] != notify.Warning || sent[0][1] != "backup" || strings.Contains(sent[0][2], "family") || strings.Contains(sent[0][2], "/DATA") {
		t.Fatal(sent)
	}
	for _, part := range []string{"Apps 1/4", "VMs 0/0 (nicht prüfbar)", "Sync-Ziele 1/2", "1 fehlgeschlagen", "1 Sicherungsplatte fast voll"} {
		if !strings.Contains(sent[0][2], part) {
			t.Error(part, sent[0][2])
		}
	}
	if h.BackupSent != now || h.BackupWeekly != now {
		t.Fatal(h)
	}
	r.At += 6 * daySeconds
	r.weekly(&h, send)
	r.At += daySeconds
	r.Preferences.Backups = backupsOff
	r.weekly(&h, send)
	if len(sent) != 1 {
		t.Fatal("zu früh oder trotz Aus verschickt", sent)
	}
	r.Preferences.Backups, r.Overview.Open = backupsProblems, 0
	r.weekly(&h, send)
	if len(sent) != 1 || h.BackupWeekly != r.At || h.BackupSent != now {
		t.Fatal("ohne Problem verschickt", sent, h)
	}
	r.At += 7 * daySeconds
	r.Overview.Open = 1
	r.weekly(&h, send)
	r.weekly(&h, send)
	if len(sent) != 2 {
		t.Fatal(sent)
	}
	r.Overview = backupOverview{Kinds: []overviewKind{{Kind: "app", Total: 1, Current: 1}}}
	r.At, r.Preferences.Backups = r.At+7*daySeconds, backupsWeekly
	r.weekly(&h, send)
	if len(sent) != 3 || sent[2][0] != notify.Info || !strings.Contains(sent[2][2], "Keine offenen Probleme") {
		t.Fatal(sent)
	}
}

func TestBackupReportSetting(t *testing.T) {
	e := newEnv(t)
	e.setup()
	const url = "/api/v1/system/reports"
	var v systemReport
	e.call("GET", url, nil, 200, &v)
	if v.Preferences.Backups != backupsOff || v.BackupDisks == nil || v.Overview.Kinds == nil || v.Overview.Issues == nil {
		t.Fatal(v)
	}
	p := v.Preferences
	p.Backups = backupsProblems
	e.call("PUT", url, p, 200, &p)
	p.Backups = "" // ältere Oberfläche
	e.call("PUT", url, p, 200, &p)
	if p.Backups != backupsProblems {
		t.Fatal(p)
	}
	p.Backups = "hourly"
	e.call("PUT", url, p, 400, nil)
	e.call("GET", url, nil, 200, &v)
	if v.Preferences.Backups != backupsProblems {
		t.Fatal(v.Preferences)
	}
}

func TestBackupSpace(t *testing.T) {
	e := newEnv(t)
	s := e.srv
	usb, nas, cloud := "@backup:usb", "@backup:nas", "@backup:cloud"
	targets := []backupdest.Target{{ID: usb, Name: "/media/usb", Kind: "disk"}, {ID: nas, Name: "/media/nas", Kind: "nas"}, {ID: cloud, Name: "/media/cloud", Kind: "cloud"}, {ID: "@backup:other", Name: "/media/other", Kind: "disk"}}
	free := uint64(900)
	var calls, stuck atomic.Int64
	block := make(chan struct{})
	defer close(block)
	s.reports.probe.stat = func(d backupdest.Target) (uint64, uint64, error) {
		switch d.ID {
		case usb:
			calls.Add(1)
			return 1000, free, nil
		case nas:
			stuck.Add(1)
			<-block
			return 0, 0, errors.New("getrennt")
		}
		t.Error("nicht verwendetes Ziel gemessen", d.ID)
		return 0, 0, errors.New("unerwartet")
	}
	h := reportHistory{Points: map[string][]reportPoint{}}
	tracked := map[string]bool{usb: true, nas: true, cloud: true}
	at := int64(1000 * daySeconds)
	find := func(r systemReport, id string) backupForecast {
		for _, f := range r.BackupDisks {
			if f.ID == id {
				return f
			}
		}
		t.Fatal("fehlt:", id, r.BackupDisks)
		return backupForecast{}
	}
	run := func(targets []backupdest.Target) systemReport {
		r := systemReport{At: at}
		s.backupSpace(t.Context(), &r, &h, tracked, targets)
		return r
	}
	r := run(targets)
	if len(r.BackupDisks) != 2 {
		t.Fatal(r.BackupDisks)
	}
	if f := find(r, nas); f.State != "unknown" || !f.Online || f.At != 0 || f.tight() {
		t.Fatal(f)
	}
	for range 2 {
		at += daySeconds
		free -= 100
		r = run(targets)
	}
	if stuck.Load() != 1 || calls.Load() != 3 {
		t.Fatal("hängendes Ziel mehrfach abgefragt", stuck.Load(), calls.Load())
	}
	f := find(r, usb)
	if f.State != "growing" || f.Days == nil || *f.Days != 7 || f.Reliable || !f.Online || f.At != at || !f.tight() {
		t.Fatal(f)
	}
	last := at
	at += 60 * daySeconds
	f = find(run(nil), usb)
	if f.Online || f.At != last || f.Days == nil || *f.Days != 7 || f.FreeBytes != 700 {
		t.Fatal("getrennte Platte muss den alten Stand zeigen", f)
	}
	if f := find(run(nil), nas); f.State != "unknown" || f.Online {
		t.Fatal(f)
	}
	delete(tracked, usb)
	run(nil)
	if _, ok := h.Backups[usb]; ok || h.Points[usb] != nil {
		t.Fatal("alte Messreihe nicht aufgeräumt")
	}
}

func TestStatTargetRequiresMount(t *testing.T) {
	if _, _, err := statTarget(backupdest.Target{ID: "@backup:x", Name: t.TempDir(), Kind: "disk"}); err == nil {
		t.Fatal("ungeprüfter Ordner gemessen")
	}
}

func TestCountProtection(t *testing.T) {
	row := func(name string, required, independent int, unknown bool) files.FileProtection {
		return files.FileProtection{Path: name, Bytes: 10, Required: required, Independent: independent, Unknown: unknown}
	}
	pages := map[string]files.ProtectionPage{
		"":  {Stamp: 5, More: true, Rows: []files.FileProtection{row("a", 2, 1, false), row("b", 3, 1, false), row("c", 2, 0, true)}},
		"c": {Stamp: 5, Rows: []files.FileProtection{row("d", 2, 0, false), row("e", 1, 0, false), row("f", 2, 1, true)}},
	}
	read := func(after string) (files.ProtectionPage, error) { return pages[after], nil }
	q, err := countProtection(t.Context(), read)
	if err != nil || q.State != "ready" || q.Files != 6 || q.Protected != 2 || q.Short != 1 || q.Unknown != 1 || q.Unprotected != 2 || q.Bytes != 60 || q.ProtectedBytes != 20 || q.Percent == nil || *q.Percent != 33 {
		t.Fatal(q, err)
	}
	// Laufende oder unterbrochene Pläne: unklar, nicht ungeschützt.
	q, _ = countProtection(t.Context(), func(string) (files.ProtectionPage, error) {
		return files.ProtectionPage{Stamp: 1, Unverified: true, Rows: []files.FileProtection{row("a", 2, 0, false)}}, nil
	})
	if q.Unknown != 1 || q.Protected != 0 || *q.Percent != 0 {
		t.Fatal(q)
	}
	if q, _ = countProtection(t.Context(), func(string) (files.ProtectionPage, error) { return files.ProtectionPage{}, nil }); q.State != "unscanned" || q.Percent != nil {
		t.Fatal(q)
	}
	if q, _ = countProtection(t.Context(), func(string) (files.ProtectionPage, error) { return files.ProtectionPage{Stamp: 1}, nil }); q.State != "ready" || q.Percent != nil {
		t.Fatal(q)
	}
	// Neuer Suchlauf während der Zählung: von vorn, danach ohne Prozentwert.
	n := int64(0)
	q, err = countProtection(t.Context(), func(after string) (files.ProtectionPage, error) {
		n++
		p := pages[after]
		if n == 2 {
			p.Stamp = 6
		}
		return p, nil
	})
	if err != nil || q.State != "ready" || q.Files != 6 || n != 4 {
		t.Fatal(q, n, err)
	}
	q, err = countProtection(t.Context(), func(after string) (files.ProtectionPage, error) {
		n++
		p := pages[after]
		p.Stamp = n
		return p, nil
	})
	if err != nil || q.State != "partial" || q.Percent != nil {
		t.Fatal(q, err)
	}
	if q, err = countProtection(t.Context(), func(string) (files.ProtectionPage, error) { return pages[""], nil }); err == nil || q.State != "error" || q.Files != 0 {
		t.Fatal("Endlosschleife oder falscher Stand", q, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	q, err = countProtection(ctx, func(after string) (files.ProtectionPage, error) {
		if after != "" {
			cancel()
			return files.ProtectionPage{}, ctx.Err()
		}
		return pages[after], nil
	})
	if err != nil || q.State != "partial" || q.Files != 3 || q.Percent != nil {
		t.Fatal(q, err)
	}
}

func TestProtectionAPI(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	for _, p := range []string{"src", "dst"} {
		if err := os.Mkdir(filepath.Join(dir, p), 0700); err != nil {
			t.Fatal(err)
		}
	}
	const url = "/api/v1/system/protection"
	if err := os.WriteFile(filepath.Join(dir, "src", "hello"), []byte("sync"), 0600); err != nil {
		t.Fatal(err)
	}
	e.call("GET", url, nil, 401, nil)
	e.setup()
	var q protectionQuota
	e.srv.FileSync = nil
	e.call("GET", url, nil, 200, &q)
	if q.State != "none" {
		t.Fatal(q)
	}
	e.srv.FileSync = &files.SyncJobs{Events: e.hub, Folders: &files.FolderJobs{Files: &files.Service{SystemRoot: dir, Store: e.st}, Context: t.Context()}}
	e.call("GET", url, nil, 200, &q)
	if q.State != "none" {
		t.Fatal(q)
	}
	const base = "/api/v1/file-sync"
	var v files.SyncView
	e.call("GET", base, nil, 200, &v)
	p := v.Plan
	p.Catalog, p.Source, p.Targets = true, "/DATA/src", []string{"/DATA/dst"}
	e.call("PUT", base, p, 200, &v)
	e.call("GET", url, nil, 200, &q)
	if q.State != "unscanned" || q.Plan != "/DATA/src" || q.Percent != nil {
		t.Fatal(q)
	}
	changes, stop := e.hub.Subscribe(true)
	defer stop()
	req := map[string]string{"revision": v.Plan.Revision}
	for _, phase := range []string{"preview", "run"} {
		e.call("POST", base+"/"+phase, req, 200, nil)
		for end := time.Now().Add(10 * time.Second); e.srv.FileSync.Running() && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		e.call("GET", base, nil, 200, &v)
		req["token"] = v.Status.Token
		select {
		case event := <-changes:
			if phase != "run" || event.Type != "file-sync.changed" || len(event.Data) != 0 {
				t.Fatal(phase, event)
			}
		default:
			if phase == "run" {
				t.Fatal("Ereignis nach Abgleich fehlt")
			}
		}
	}
	cache := &e.srv.reports.quota
	expire := func() {
		cache.mu.Lock()
		cache.until = time.Time{}
		cache.mu.Unlock()
	}
	// Der Abgleich ändert die Dateiliste auch bei unveränderter Planrevision.
	q = protectionQuota{}
	e.call("GET", url, nil, 200, &q)
	// Quelle und Kopie liegen auf demselben Gerät: niemals geschützt.
	if q.State != "ready" || q.Files != 1 || q.Protected != 0 || q.Percent == nil || *q.Percent != 0 || q.Stamp == 0 {
		t.Fatal(q)
	}
	var n atomic.Int64
	release := make(chan struct{})
	cache.wait = 20 * time.Millisecond
	cache.page = func(ctx context.Context, revision, after string) (files.ProtectionPage, error) {
		n.Add(1)
		<-release
		return files.ProtectionPage{Stamp: 1, Rows: []files.FileProtection{{Path: "x", Required: 2, Independent: 1}}}, nil
	}
	e.call("GET", url, nil, 200, &q)
	if n.Load() != 0 {
		t.Fatal("Zwischenspeicher nicht benutzt")
	}
	expire()
	for range 3 {
		q = protectionQuota{}
		e.call("GET", url, nil, 200, &q)
		if q.State != "running" || q.Files != 1 || q.Protected != 0 {
			t.Fatal(q)
		}
	}
	close(release)
	cache.wait = 5 * time.Second
	q = protectionQuota{}
	e.call("GET", url, nil, 200, &q)
	if q.State != "ready" || q.Protected != 1 || *q.Percent != 100 || !q.Stale || n.Load() != 1 {
		t.Fatal(q, n.Load())
	}
	// Ein geänderter Plan darf nie den Wert des alten Plans zeigen.
	cache.page = func(context.Context, string, string) (files.ProtectionPage, error) {
		return files.ProtectionPage{}, errors.New("nicht lesbar")
	}
	e.call("GET", base, nil, 200, &v)
	v.Plan.Name = "Fotos"
	e.call("PUT", base, v.Plan, 200, &v)
	q = protectionQuota{}
	e.call("GET", url, nil, 200, &q)
	if q.State != "error" || q.Plan != "Fotos" || q.Files != 0 || q.Percent != nil {
		t.Fatal(q)
	}
}
