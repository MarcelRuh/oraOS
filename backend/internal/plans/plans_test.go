package plans

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/layout"
	"oraos/internal/store"
	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

func TestPoolCreateOnlyRecommendedDisks(t *testing.T) {
	e := newEnv(t)
	// Die kleinere Platte enthält Daten. Nur der manuelle Dreifachspiegel darf sie einbeziehen.
	e.w.lsblk = func(int) []byte { return systemWithSizeD("WD-BBB222", 3_000_000_000_000) }
	pv, sum := e.mustPreview("daten", "", linkB, linkC, linkD)
	p := e.plan(pv.ID)
	var stored PoolCreateParams
	if err := json.Unmarshal(p.Params, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Layout != string(layout.Mirror) || !slices.Equal(stored.Disks, []string{linkB, linkC}) {
		t.Errorf("Gespeicherte Empfehlung: %+v", stored)
	}
	if len(sum.Unused) != 1 || sum.Unused[0].ByID != linkD || len(sum.Wipe) != 0 || len(pv.Disks) != 2 {
		t.Errorf("Falsche Platten in der Empfehlung: %+v", sum)
	}
	if len(pv.Commands) != 1 || slices.Contains(pv.Commands[0], linkD) || slices.Contains(p.Locks, diskLock(linkD)) {
		t.Errorf("Freie Platte in Befehlen oder Sperren: %v, %v", pv.Commands, p.Locks)
	}
	_, manual := e.mustPreview("daten", "mirror", linkB, linkC, linkD)
	if len(manual.Disks) != 3 || len(manual.Wipe) != 1 || manual.Wipe[0].ByID != linkD {
		t.Errorf("Warnung beim Dreifachspiegel fehlt: %+v", manual)
	}
}

func TestPoolCreateMirror(t *testing.T) {
	e := newEnv(t)
	pv, sum := e.mustPreview("daten", "", linkB, linkC)

	if pv.Action != ActionPoolCreate || pv.State != store.PlanReady {
		t.Fatalf("Vorschau: %+v", pv)
	}
	if pv.ConfirmText != "daten" || pv.ConfirmKind != "pool" {
		t.Errorf("Bestätigung %q/%q", pv.ConfirmText, pv.ConfirmKind)
	}
	if len(pv.Disks) != 2 || pv.Disks[0].Serial != "WD-BBB222" || pv.Disks[1].Serial != "WD-CCC333" {
		t.Errorf("Fingerabdrücke: %+v", pv.Disks)
	}
	if ttl := pv.ExpiresAt.Sub(pv.CreatedAt); ttl != DefaultTTL {
		t.Errorf("Gültigkeit %v", ttl)
	}
	if sum.Layout.Kind != layout.Mirror || sum.Force || len(sum.Wipe) != 0 || sum.Mountpoint != "/mnt/daten" {
		t.Errorf("Zusammenfassung: %+v", sum)
	}
	if !strings.Contains(sum.Text, "„daten“") || !strings.Contains(sum.Text, "/mnt/daten") || strings.Contains(sum.Text, "gelöscht") {
		t.Errorf("Text: %s", sum.Text)
	}

	create, err := sysexec.ZpoolCreate("daten", sum.Layout.Vdevs, sysexec.CreateOptions{Ashift: 12, Autotrim: sum.Layout.Autotrim})
	if err != nil {
		t.Fatal(err)
	}
	if len(pv.Commands) != 1 || !slices.Equal(pv.Commands[0], argv([]sysexec.Cmd{create})[0]) {
		t.Fatalf("Befehle %q, erwartet %q", pv.Commands, argv([]sysexec.Cmd{create})[0])
	}
	if ev := e.events(pv.ID); !slices.Equal(ev, []string{"planned"}) {
		t.Errorf("Audit nach Vorschau: %v", ev)
	}

	e.allow(pv.ID)
	job, err := e.execute(e.admin, pv.ID, "daten")
	if err != nil {
		t.Fatal(err)
	}
	if job.ID == "" || job.PlanID != pv.ID || job.Kind != ActionPoolCreate {
		t.Fatalf("Auftrag: %+v", job)
	}
	j := e.waitJob(job.ID)
	if j.State != store.JobDone || j.Error != "" {
		t.Fatalf("Auftrag: %+v", j)
	}
	var res map[string]string
	if err := json.Unmarshal(j.Result, &res); err != nil || res["pool"] != "daten" || res["mountpoint"] != "/mnt/daten" {
		t.Errorf("Ergebnis %s (%v)", j.Result, err)
	}
	if d := e.w.Destructive(); !slices.Equal(d, []string{create.String()}) {
		t.Errorf("Ausgeführt: %q", d)
	}
	if d := e.w.Denied(); len(d) != 0 {
		t.Errorf("Abgelehnt: %q", d)
	}
	if p := e.plan(pv.ID); p.State != store.PlanDone || p.JobID != job.ID {
		t.Errorf("Plan: %s/%s", p.State, p.JobID)
	}
	got, err := e.svc.Get(context.Background(), e.admin, pv.ID)
	if err != nil || got.JobID != job.ID || got.State != store.PlanDone {
		t.Errorf("Get: %+v %v", got, err)
	}
	if ev := e.events(pv.ID); !slices.Equal(ev, []string{"planned", "started", "command", "done"}) {
		t.Errorf("Audit: %v", ev)
	}
	cmdAudit := e.auditEntries(pv.ID, "command")
	if len(cmdAudit) != 1 || cmdAudit[0].UserName != "admin" || !strings.Contains(string(cmdAudit[0].Detail), `"exitCode":0`) {
		t.Errorf("Audit-Befehl: %+v", cmdAudit)
	}

	e.mu.Lock()
	var states []string
	for _, x := range e.jobs {
		states = append(states, x.State)
	}
	e.mu.Unlock()
	if !slices.Contains(states, store.JobRunning) || states[len(states)-1] != store.JobDone {
		t.Errorf("Meldungen: %v", states)
	}

	_, err = e.execute(e.admin, pv.ID, "daten")
	wantCode(t, err, CodePlanNotReady)
	if d := e.w.Destructive(); len(d) != 1 {
		t.Errorf("zweite Ausführung hat Befehle gestartet: %q", d)
	}
}

func TestPoolCreateWipesData(t *testing.T) {
	e := newEnv(t)
	pv, sum := e.mustPreview("daten", "mirror", linkB, linkD)
	if !sum.Force || len(sum.Wipe) != 1 || sum.Wipe[0].ByID != linkD || !sum.Wipe[0].HasData {
		t.Fatalf("Zusammenfassung: %+v", sum)
	}
	if !contains(sum.Warnings, "unwiderruflich") || !strings.Contains(sum.Text, "Vorher werden alle Daten auf 1 Platte gelöscht.") {
		t.Errorf("Warnungen %q, Text %q", sum.Warnings, sum.Text)
	}
	wipe, _ := sysexec.WipefsAll(sysexec.ByID(linkD))
	create, err := sysexec.ZpoolCreate("daten", sum.Layout.Vdevs, sysexec.CreateOptions{Ashift: 12, Autotrim: sum.Layout.Autotrim, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{wipe.String(), sysexec.UdevSettle().String(), create.String()}
	cmds := e.allow(pv.ID)
	if got := strs(cmds, false); !slices.Equal(got, want) {
		t.Fatalf("Befehle\n%q\nerwartet\n%q", got, want)
	}

	job, err := e.execute(e.admin, pv.ID, "daten")
	if err != nil {
		t.Fatal(err)
	}
	if j := e.waitJob(job.ID); j.State != store.JobDone {
		t.Fatalf("Auftrag: %+v", j)
	}
	if got, want := e.w.Destructive(), strs(cmds, true); !slices.Equal(got, want) {
		t.Errorf("Ausgeführt %q, erwartet %q", got, want)
	}
	if n := len(e.auditEntries(pv.ID, "command")); n != 3 {
		t.Errorf("%d Befehle im Audit, erwartet 3", n)
	}
}

func TestPoolCreateSingleDiskWarns(t *testing.T) {
	e := newEnv(t)
	_, sum := e.mustPreview("einzeln", "", linkB)
	if sum.Layout.Kind != layout.Single || len(sum.Warnings) == 0 {
		t.Fatalf("Layout %s, Warnungen %q", sum.Layout.Kind, sum.Warnings)
	}
	if !strings.Contains(sum.Text, "aus 1 Platte.") {
		t.Errorf("Text: %s", sum.Text)
	}
}

func TestDevModeWarning(t *testing.T) {
	e := newEnv(t)
	e.svc.DevMode = true
	_, sum := e.mustPreview("daten", "", linkB, linkC)
	if !sum.DevMode || !contains(sum.Warnings, "Entwicklungsmodus") {
		t.Errorf("Zusammenfassung: %+v", sum)
	}
}

func TestConfirmMismatch(t *testing.T) {
	e := newEnv(t)
	pv, _ := e.mustPreview("daten", "", linkB, linkC)
	e.allow(pv.ID)
	for _, in := range []string{"Daten", "daten ", "", "date"} {
		_, err := e.execute(e.admin, pv.ID, in)
		pe := wantCode(t, err, CodeConfirmMismatch)
		if pe.Status != 400 || !strings.Contains(pe.Message, "„daten“") {
			t.Errorf("%+v", pe)
		}
	}
	if p := e.plan(pv.ID); p.State != store.PlanReady {
		t.Fatalf("Plan nach falscher Eingabe: %s", p.State)
	}
	if n := len(e.auditEntries(pv.ID, "rejected")); n != 4 {
		t.Errorf("%d Ablehnungen im Audit", n)
	}
	if d := e.w.Destructive(); len(d) != 0 {
		t.Fatalf("ausgeführt: %q", d)
	}
	job, err := e.execute(e.admin, pv.ID, "daten")
	if err != nil {
		t.Fatal(err)
	}
	e.waitJob(job.ID)
}

func TestAccessControl(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	pv, _ := e.mustPreview("daten", "", linkB, linkC)
	e.allow(pv.ID)

	other := e.session(e.admin) // derselbe Nutzer, andere Sitzung
	if _, err := e.svc.Get(ctx, other, pv.ID); err != nil {
		t.Errorf("Get aus zweiter Sitzung: %v", err)
	}
	_, err := e.execute(other, pv.ID, "daten")
	wantCode(t, err, CodePlanNotFound)
	wantCode(t, e.svc.Cancel(ctx, other, pv.ID), CodePlanNotFound)

	admin2 := e.user("admin2", true)
	_, err = e.svc.Get(ctx, admin2, pv.ID)
	wantCode(t, err, CodePlanNotFound)
	_, err = e.execute(admin2, pv.ID, "daten")
	wantCode(t, err, CodePlanNotFound)
	wantCode(t, e.svc.Cancel(ctx, admin2, pv.ID), CodePlanNotFound)

	user := e.user("gast", false)
	_, err = e.preview(user, "zwei", "", linkB, linkC)
	wantCode(t, err, CodeForbidden)
	_, err = e.execute(user, pv.ID, "daten")
	wantCode(t, err, CodeForbidden)
	_, err = e.svc.Get(ctx, user, pv.ID)
	wantCode(t, err, CodeForbidden)
	wantCode(t, e.svc.Cancel(ctx, user, pv.ID), CodeForbidden)
	_, err = e.svc.PoolLayouts(ctx, user, []string{linkB})
	wantCode(t, err, CodeForbidden)

	for _, id := range []string{"nope", "", "../x"} {
		_, err = e.svc.Get(ctx, e.admin, id)
		wantCode(t, err, CodePlanNotFound)
	}

	if p := e.plan(pv.ID); p.State != store.PlanReady {
		t.Fatalf("Plan: %s", p.State)
	}
	if d := e.w.Destructive(); len(d) != 0 {
		t.Fatalf("ausgeführt: %q", d)
	}
}

func TestConcurrentExecute(t *testing.T) {
	e := newEnv(t)
	pv, _ := e.mustPreview("daten", "", linkB, linkC)
	e.allow(pv.ID)

	const n = 8
	var wg sync.WaitGroup
	jobs := make([]store.Job, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			jobs[i], errs[i] = e.execute(e.admin, pv.ID, "daten")
		}()
	}
	wg.Wait()
	var ok []string
	for i := range n {
		if errs[i] == nil {
			ok = append(ok, jobs[i].ID)
			continue
		}
		if c := AsError(errs[i]).Code; c != CodePlanNotReady {
			t.Errorf("Fehler %q (%v)", c, errs[i])
		}
	}
	if len(ok) != 1 {
		t.Fatalf("%d Aufträge gestartet", len(ok))
	}
	e.waitJob(ok[0])
	if d := e.w.Destructive(); len(d) != 1 {
		t.Errorf("ausgeführt: %q", d)
	}
}

func TestPreviewRejects(t *testing.T) {
	cases := []struct {
		name, pool, layout string
		disks              []string
		code               string
		setup              func(e *env)
	}{
		{"Systemplatte", "daten", "", []string{linkSys}, CodeDiskNotAvailable, nil},
		{"Systemplatte im Spiegel", "daten", "", []string{linkB, linkSys}, CodeDiskNotAvailable, nil},
		{"Pool-Platte", "daten", "", []string{linkE, linkB}, CodeDiskNotAvailable, nil},
		{"unbekannt", "daten", "", []string{by + "ata-GIBT_ES_NICHT"}, CodeDiskUnknown, nil},
		{"Partition", "daten", "", []string{linkB + "-part1"}, CodeInvalidDisk, nil},
		{"Kernelname", "daten", "", []string{"/dev/sdb"}, CodeInvalidDisk, nil},
		{"doppelt", "daten", "", []string{linkB, linkB}, CodeInvalidDisk, nil},
		{"keine Platten", "daten", "", nil, CodeNoDisks, nil},
		{"Großbuchstaben", "Tank", "", []string{linkB}, CodeInvalidPoolName, nil},
		{"reserviert", "mirror", "", []string{linkB}, CodeInvalidPoolName, nil},
		{"leer", "", "", []string{linkB}, CodeInvalidPoolName, nil},
		{"Pfad", "../etc", "", []string{linkB}, CodeInvalidPoolName, nil},
		{"Layout unbekannt", "daten", "raid5", []string{linkB, linkC}, CodeInvalidLayout, nil},
		{"RAID-Z2 mit 2 Platten", "daten", "raidz2", []string{linkB, linkC}, CodeInvalidLayout, nil},
		{"Name vergeben", "tank", "", []string{linkB}, CodePoolNameTaken, nil},
		{"Ordner belegt", "daten", "", []string{linkB}, CodeMountpointBusy, func(e *env) { e.busy["/mnt/daten"] = true }},
		{"ZFS fehlt", "daten", "", []string{linkB}, CodeZFSMissing, func(e *env) {
			e.w.Fake = sysexectest.New().
				On(sysexec.FindmntJSON(), sysexectest.Response{Stdout: findmnt()}).
				On(sysexec.ZpoolStatusJSON(), sysexectest.Response{Err: sysexec.ErrProgramMissing})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			if tc.setup != nil {
				tc.setup(e)
			}
			_, err := e.preview(e.admin, tc.pool, tc.layout, tc.disks...)
			wantCode(t, err, tc.code)
			if d := e.w.Destructive(); len(d) != 0 {
				t.Fatalf("ausgeführt: %q", d)
			}
			var n int
			if err := e.st.DB().QueryRow("SELECT count(*) FROM plans").Scan(&n); err != nil || n != 0 {
				t.Errorf("%d Pläne gespeichert (%v)", n, err)
			}
		})
	}
}

func TestDiskSwappedBeforeExecute(t *testing.T) {
	e := newEnv(t)
	pv, _ := e.mustPreview("daten", "", linkB, linkC)
	e.allow(pv.ID)
	e.w.swapAt(2) // 1 = Vorschau, 2 = Nachprüfung

	_, err := e.execute(e.admin, pv.ID, "daten")
	pe := wantCode(t, err, CodeDiskChanged)
	if !strings.Contains(pe.Message, "getauscht") {
		t.Errorf("Meldung: %s", pe.Message)
	}
	if p := e.plan(pv.ID); p.State != store.PlanFailed || p.Error == "" {
		t.Errorf("Plan: %s %q", p.State, p.Error)
	}
	if d := e.w.Destructive(); len(d) != 0 {
		t.Fatalf("ausgeführt: %q", d)
	}
	if n := e.svc.locks.size(); n != 0 {
		t.Errorf("%d Sperren hängen", n)
	}
	if ev := e.events(pv.ID); !slices.Equal(ev, []string{"planned", "failed"}) {
		t.Errorf("Audit: %v", ev)
	}
	// Die Platten sind wieder frei für eine neue Vorschau.
	e.w.swapAt(1 << 30)
	e.mustPreview("daten", "", linkB, linkC)
}

func TestDiskSwappedDuringRun(t *testing.T) {
	e := newEnv(t)
	pv, _ := e.mustPreview("daten", "", linkB, linkC)
	e.allow(pv.ID)
	e.w.swapAt(3) // 3 = Prüfung direkt vor zpool create

	job, err := e.execute(e.admin, pv.ID, "daten")
	if err != nil {
		t.Fatal(err)
	}
	j := e.waitJob(job.ID)
	if j.State != store.JobFailed || !strings.Contains(j.Error, "getauscht") {
		t.Fatalf("Auftrag: %+v", j)
	}
	if d := e.w.Destructive(); len(d) != 0 {
		t.Fatalf("ausgeführt: %q", d)
	}
	if d := e.w.Denied(); len(d) != 1 || !strings.HasPrefix(d[0], "zpool create") {
		t.Errorf("abgelehnt: %q", d)
	}
	if p := e.plan(pv.ID); p.State != store.PlanFailed {
		t.Errorf("Plan: %s", p.State)
	}
	if ev := e.events(pv.ID); !slices.Equal(ev, []string{"planned", "started", "command", "failed"}) {
		t.Errorf("Audit: %v", ev)
	}
}

func TestDataAppeared(t *testing.T) {
	e := newEnv(t)
	scan, _ := sysexec.WipefsScan(sysexec.ByID(linkB))
	e.w.On(scan, sysexectest.Response{Stdout: []byte(`{"signatures":[{"device":"/dev/sdb","offset":"0x1fe","type":"PMBR","uuid":null,"label":null}]}`)})

	pv, sum := e.mustPreview("daten", "", linkB, linkC)
	if len(sum.Wipe) != 0 {
		t.Fatalf("Vorschau sah schon Daten: %+v", sum.Wipe)
	}
	e.allow(pv.ID)
	_, err := e.execute(e.admin, pv.ID, "daten")
	wantCode(t, err, CodeDataAppeared)
	if d := e.w.Destructive(); len(d) != 0 {
		t.Fatalf("ausgeführt: %q", d)
	}
}

func TestPoolFreeRecheck(t *testing.T) {
	t.Run("Name inzwischen vergeben", func(t *testing.T) {
		e := newEnv(t)
		pv, _ := e.mustPreview("daten", "", linkB, linkC)
		e.allow(pv.ID)
		e.w.setPools("tank", "daten")
		_, err := e.execute(e.admin, pv.ID, "daten")
		wantCode(t, err, CodePoolNameTaken)
		if d := e.w.Destructive(); len(d) != 0 {
			t.Fatalf("ausgeführt: %q", d)
		}
	})
	t.Run("Ordner inzwischen belegt", func(t *testing.T) {
		e := newEnv(t)
		pv, _ := e.mustPreview("daten", "", linkB, linkC)
		e.allow(pv.ID)
		e.mu.Lock()
		e.busy["/mnt/daten"] = true
		e.mu.Unlock()
		_, err := e.execute(e.admin, pv.ID, "daten")
		wantCode(t, err, CodeMountpointBusy)
		if p := e.plan(pv.ID); p.State != store.PlanFailed {
			t.Errorf("Plan: %s", p.State)
		}
	})
}

func TestLocks(t *testing.T) {
	e := newEnv(t)
	pv, _ := e.mustPreview("daten", "", linkB, linkC)
	e.allow(pv.ID)

	held := []string{diskLock(linkB)}
	if !e.svc.locks.tryLock("fremd", held) {
		t.Fatal("Sperre nicht bekommen")
	}
	_, err := e.preview(e.admin, "zwei", "", linkB)
	wantCode(t, err, CodeBusy)
	_, err = e.execute(e.admin, pv.ID, "daten")
	wantCode(t, err, CodeBusy)
	if p := e.plan(pv.ID); p.State != store.PlanFailed {
		t.Errorf("Plan: %s", p.State)
	}
	e.svc.locks.unlock("fremd", held)
	if n := e.svc.locks.size(); n != 0 {
		t.Errorf("%d Sperren hängen", n)
	}
	// Andere Platten sind von der Sperre nicht betroffen.
	e.mustPreview("drei", "", linkC)
}

func TestLockTable(t *testing.T) {
	var l lockTable
	if !l.tryLock("a", []string{"disk:1", "pool:x"}) {
		t.Fatal("a")
	}
	if l.tryLock("b", []string{"disk:2", "pool:x"}) {
		t.Fatal("b trotz belegtem Pool")
	}
	if l.size() != 2 || l.anyLocked([]string{"disk:2"}) {
		t.Fatal("alles-oder-nichts verletzt")
	}
	l.unlock("b", []string{"disk:1"}) // fremde Sperre bleibt
	if !l.anyLocked([]string{"disk:1"}) {
		t.Fatal("fremde Sperre gelöst")
	}
	l.unlock("a", []string{"disk:1", "pool:x"})
	if l.size() != 0 {
		t.Fatal("nicht frei")
	}
}

func TestExpiredAndCancelled(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	pv, _ := e.mustPreview("daten", "", linkB, linkC)
	e.allow(pv.ID)
	if _, err := e.st.DB().Exec("UPDATE plans SET expires_at = unixepoch() - 1 WHERE id = ?", pv.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.Get(ctx, e.admin, pv.ID)
	if err != nil || got.State != "expired" {
		t.Fatalf("Get: %+v %v", got, err)
	}
	_, err = e.execute(e.admin, pv.ID, "daten")
	wantCode(t, err, CodePlanNotReady)

	pv2, _ := e.mustPreview("zwei", "", linkB, linkC)
	if err := e.svc.Cancel(ctx, e.admin, pv2.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.Get(ctx, e.admin, pv2.ID); got.State != store.PlanCancelled {
		t.Errorf("Zustand: %s", got.State)
	}
	_, err = e.execute(e.admin, pv2.ID, "zwei")
	wantCode(t, err, CodePlanNotReady)
	wantCode(t, e.svc.Cancel(ctx, e.admin, pv2.ID), CodePlanNotReady)
	if ev := e.events(pv2.ID); !slices.Equal(ev, []string{"planned", "cancelled"}) {
		t.Errorf("Audit: %v", ev)
	}
	if d := e.w.Destructive(); len(d) != 0 {
		t.Fatalf("ausgeführt: %q", d)
	}
}

func TestCommandFails(t *testing.T) {
	e := newEnv(t)
	pv, _ := e.mustPreview("daten", "", linkB, linkC)
	cmds := e.planCmds(pv.ID)
	e.w.On(cmds[0], sysexectest.Response{ExitCode: 1, Stderr: []byte("cannot create 'daten': one or more devices is currently unavailable\n")})

	job, err := e.execute(e.admin, pv.ID, "daten")
	if err != nil {
		t.Fatal(err)
	}
	j := e.waitJob(job.ID)
	if j.State != store.JobFailed || !strings.Contains(j.Error, "currently unavailable") || !strings.Contains(j.Error, "zpool") {
		t.Fatalf("Auftrag: %+v", j)
	}
	if p := e.plan(pv.ID); p.State != store.PlanFailed || p.Error != j.Error {
		t.Errorf("Plan: %s %q", p.State, p.Error)
	}
	ca := e.auditEntries(pv.ID, "command")
	if len(ca) != 1 || !strings.Contains(string(ca[0].Detail), `"exitCode":1`) || !strings.Contains(string(ca[0].Detail), "currently unavailable") {
		t.Errorf("Audit-Befehl: %+v", ca)
	}
	if ev := e.events(pv.ID); ev[len(ev)-1] != "failed" {
		t.Errorf("Audit: %v", ev)
	}
}

func TestTamperedPlanIsDenied(t *testing.T) {
	e := newEnv(t)
	pv, _ := e.mustPreview("daten", "", linkB, linkC)
	// Jemand ändert die gespeicherten Befehle: Platte D gehört nicht zum Plan.
	wipe, _ := sysexec.WipefsAll(sysexec.ByID(linkD))
	b, _ := json.Marshal([]sysexec.Cmd{wipe})
	if _, err := e.st.DB().Exec("UPDATE plans SET commands = ? WHERE id = ?", string(b), pv.ID); err != nil {
		t.Fatal(err)
	}
	e.w.On(wipe, sysexectest.Response{})

	job, err := e.execute(e.admin, pv.ID, "daten")
	if err != nil {
		t.Fatal(err)
	}
	j := e.waitJob(job.ID)
	if j.State != store.JobFailed {
		t.Fatalf("Auftrag: %+v", j)
	}
	if d := e.w.Destructive(); len(d) != 0 {
		t.Fatalf("ausgeführt: %q", d)
	}
	ca := e.auditEntries(pv.ID, "command")
	if len(ca) != 1 || !strings.Contains(string(ca[0].Detail), "gehört nicht zu diesem Plan") {
		t.Errorf("Audit: %+v", ca)
	}
}

func TestRecover(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	pv, _ := e.mustPreview("daten", "", linkB, linkC)
	if _, err := e.st.ClaimPlan(ctx, pv.ID, e.admin.SessionID); err != nil {
		t.Fatal(err)
	}
	job, err := e.st.CreateJob(ctx, ActionPoolCreate, pv.ID, e.admin.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetPlanJob(ctx, pv.ID, job.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.st.StartJob(ctx, job.ID); err != nil {
		t.Fatal(err)
	}

	if err := e.svc.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if p := e.plan(pv.ID); p.State != store.PlanFailed {
		t.Errorf("Plan: %s", p.State)
	}
	j, err := e.st.JobByID(ctx, job.ID)
	if err != nil || j.State != store.JobFailed {
		t.Errorf("Auftrag: %+v %v", j, err)
	}
	ia := e.auditEntries(pv.ID, "interrupted")
	if len(ia) != 1 || ia[0].UserName != "system" || ia[0].Action != ActionPoolCreate {
		t.Errorf("Audit: %+v", ia)
	}
	// Ein zweiter Start findet nichts mehr.
	if err := e.svc.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(e.auditEntries(pv.ID, "interrupted")); n != 1 {
		t.Errorf("%d Einträge", n)
	}
}

func TestShutdownRefusesExecute(t *testing.T) {
	e := newEnv(t)
	pv, _ := e.mustPreview("daten", "", linkB, linkC)
	e.allow(pv.ID)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := e.svc.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	_, err := e.execute(e.admin, pv.ID, "daten")
	pe := wantCode(t, err, CodeBusy)
	if pe.Status != 503 {
		t.Errorf("Status %d", pe.Status)
	}
	if p := e.plan(pv.ID); p.State != store.PlanReady {
		t.Errorf("Plan: %s", p.State)
	}
}

func TestPoolLayouts(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	lc, err := e.svc.PoolLayouts(ctx, e.admin, []string{linkB, linkC})
	if err != nil {
		t.Fatal(err)
	}
	if lc.Recommended == nil || lc.Recommended.Kind != layout.Mirror || len(lc.Options) == 0 {
		t.Fatalf("%+v", lc)
	}
	_, err = e.svc.PoolLayouts(ctx, e.admin, []string{linkSys})
	wantCode(t, err, CodeDiskNotAvailable)
	_, err = e.svc.PoolLayouts(ctx, e.admin, nil)
	wantCode(t, err, CodeNoDisks)
	if d := e.w.Destructive(); len(d) != 0 {
		t.Fatalf("ausgeführt: %q", d)
	}
}

func TestAsError(t *testing.T) {
	if pe := AsError(errors.New("x")); pe.Code != CodeInternal || pe.Status != 500 || strings.Contains(pe.Message, "x") {
		t.Errorf("%+v", pe)
	}
	orig := errNotFound()
	if AsError(orig) != orig {
		t.Error("eigener Fehler nicht durchgereicht")
	}
	if pe := AsError(nil); pe != nil {
		t.Errorf("nil → %+v", pe)
	}
}

func TestClip(t *testing.T) {
	if got := clip([]byte("kurz"), 10); got != "kurz" {
		t.Error(got)
	}
	got := clip([]byte("ääää"), 3) // ä = 2 Bytes, Schnitt mitten im Zeichen
	if got != "ä…" {
		t.Errorf("%q", got)
	}
	if got := clip([]byte{0xff, 'a'}, 10); got != "�a" {
		t.Errorf("%q", got)
	}
}

func TestDirBusy(t *testing.T) {
	dir := t.TempDir()
	if busy, err := dirBusy(filepath.Join(dir, "fehlt")); busy || err != nil {
		t.Errorf("fehlt: %v %v", busy, err)
	}
	empty := filepath.Join(dir, "leer")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if busy, err := dirBusy(empty); busy || err != nil {
		t.Errorf("leer: %v %v", busy, err)
	}
	if err := os.WriteFile(filepath.Join(empty, "x"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if busy, _ := dirBusy(empty); !busy {
		t.Error("voll nicht belegt")
	}
}
