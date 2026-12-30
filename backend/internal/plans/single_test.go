package plans

import (
	"context"
	"encoding/json"
	"testing"

	"oraos/internal/single"
	"oraos/internal/store"
	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

func TestSingleSignatureAfterConfirmation(t *testing.T) {
	e := newEnv(t)
	e.svc.Single = &single.Manager{Dir: t.TempDir()}
	pv, err := e.svc.PreviewDiskCreate(context.Background(), e.admin, DiskCreateParams{Name: "SSD", ByID: linkB})
	if err != nil {
		t.Fatal(err)
	}
	// The second scan stays clean, the last check before mke2fs finds ext4.
	scan, _ := sysexec.WipefsScan(sysexec.ByID(linkB))
	e.w.On(scan, sysexectest.Response{Stdout: []byte(`{"signatures":[{"device":"/dev/sdb","offset":"0x438","type":"ext4","uuid":null,"label":null}]}`)})
	job, err := e.execute(e.admin, pv.ID, pv.ConfirmText)
	if err != nil {
		t.Fatal(err)
	}
	if j := e.waitJob(job.ID); j.State != store.JobFailed || len(e.w.Destructive()) != 0 || len(e.w.Denied()) != 1 {
		t.Fatal(j, e.w.Destructive(), e.w.Denied())
	}
}

func TestSinglePlan(t *testing.T) {
	e := newEnv(t)
	e.svc.Single = &single.Manager{Dir: t.TempDir()}
	ctx := context.Background()
	params := DiskCreateParams{Name: "SSD 1 TB", ByID: linkB}
	_, err := e.svc.PreviewDiskCreate(ctx, Actor{}, params)
	wantCode(t, err, CodeForbidden)
	for _, bad := range []DiskCreateParams{
		{Name: "SSD", ByID: linkSys}, {Name: "SSD", ByID: linkD}, {Name: "SSD", ByID: linkE},
		{Name: "SSD", ByID: "/dev/sdb"}, {Name: "../bad", ByID: linkB},
		{Name: "SSD", ByID: linkSys, Wipe: true}, {Name: "SSD", ByID: linkE, Wipe: true},
		{Name: "SSD", ByID: linkB, Wipe: true},
	} {
		if _, err := e.svc.PreviewDiskCreate(ctx, e.admin, bad); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	pv, err := e.svc.PreviewDiskCreate(ctx, e.admin, params)
	if err != nil {
		t.Fatal(err)
	}
	cmds := e.planCmds(pv.ID)
	if pv.ConfirmKind != "serial" || pv.ConfirmText != "WD-BBB222" || len(cmds) != 1 || cmds[0].Program() != sysexec.Mke2fs || cmds[0].Class() != sysexec.Destroy || string(cmds[0].Devices()[0]) != linkB {
		t.Fatalf("bad preview: %+v", pv)
	}
	_, err = e.execute(e.admin, pv.ID, params.Name)
	wantCode(t, err, CodeConfirmMismatch)
	e.w.swapAt(1)
	_, err = e.execute(e.admin, pv.ID, pv.ConfirmText)
	wantCode(t, err, CodeDiskChanged)
}

func TestSingleWipePlan(t *testing.T) {
	e := newEnv(t)
	e.svc.Single = &single.Manager{Dir: t.TempDir()}
	ctx := context.Background()
	in := DiskCreateParams{Name: "SSD", ByID: linkD, Wipe: true}
	_, err := e.svc.PreviewDiskCreate(ctx, Actor{}, in)
	wantCode(t, err, CodeForbidden)
	pv, err := e.svc.PreviewDiskCreate(ctx, e.admin, in)
	if err != nil {
		t.Fatal(err)
	}
	var summary OpSummary
	if err := json.Unmarshal(pv.Summary, &summary); err != nil {
		t.Fatal(err)
	}
	if len(summary.Wipe) != 1 || len(summary.Disks) != 1 || !summary.Disks[0].HasData || len(summary.Disks[0].DataHints) == 0 || pv.ConfirmKind != "serial" || pv.ConfirmText != "WD-DDD444" {
		t.Fatal(summary, pv.ConfirmText)
	}
	cmds := e.planCmds(pv.ID)
	wipe, _ := sysexec.WipefsAll(sysexec.ByID(linkD))
	if len(cmds) != 3 || !cmds[0].Equal(wipe) || !cmds[1].Equal(sysexec.UdevSettle()) || cmds[2].Program() != sysexec.Mke2fs || string(cmds[2].Devices()[0]) != linkD {
		t.Fatal(cmds)
	}
	if len(e.w.Destructive()) != 0 {
		t.Fatal("preview modified a disk")
	}
	_, err = e.execute(e.session(e.admin), pv.ID, pv.ConfirmText)
	wantCode(t, err, CodePlanNotFound)
	_, err = e.execute(e.admin, pv.ID, "WD-BBB222")
	wantCode(t, err, CodeConfirmMismatch)
	scan, _ := sysexec.WipefsScan(sysexec.ByID(linkD))
	e.w.On(scan, sysexectest.Response{Stdout: []byte(`{"signatures":[{"device":"/dev/sdd","offset":"0x1fe","type":"dos","uuid":"changed"}]}`)})
	// Consume the queued unchanged scan. The next one reports a different UUID.
	if _, err := e.svc.Disks.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = e.execute(e.admin, pv.ID, pv.ConfirmText)
	wantCode(t, err, CodeDiskChanged)
	if len(e.w.Destructive()) != 0 {
		t.Fatal(e.w.Destructive())
	}
}

func TestSingleWipeProbeFailure(t *testing.T) {
	e := newEnv(t)
	e.svc.Single = &single.Manager{Dir: t.TempDir()}
	scan, _ := sysexec.WipefsScan(sysexec.ByID(linkD))
	e.w.On(scan, sysexectest.Response{ExitCode: 1})
	in := DiskCreateParams{Name: "SSD", ByID: linkD, Wipe: true}
	if _, err := e.svc.Disks.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.PreviewDiskCreate(context.Background(), e.admin, in)
	wantCode(t, err, CodeScanFailed)
}

func TestSingleWipeStopsBeforeFormat(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failAt int
	}{{"wipefs error", 0}, {"udev error", 1}, {"signatures remain", -1}} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.svc.Single = &single.Manager{Dir: t.TempDir()}
			pv, err := e.svc.PreviewDiskCreate(context.Background(), e.admin, DiskCreateParams{Name: "SSD", ByID: linkD, Wipe: true})
			if err != nil {
				t.Fatal(err)
			}
			cmds := e.planCmds(pv.ID)
			for i, c := range cmds[:2] {
				var response sysexectest.Response
				if i == tc.failAt {
					response.ExitCode = 1
				}
				e.w.On(c, response)
			}
			job, err := e.execute(e.admin, pv.ID, pv.ConfirmText)
			if err != nil {
				t.Fatal(err)
			}
			j := e.waitJob(job.ID)
			calls := e.w.Destructive()
			if j.State != store.JobFailed || len(calls) != 1 || calls[0] != cmds[0].String() {
				t.Fatal(j, calls)
			}
			if tc.failAt == -1 && !contains(e.w.Denied(), cmds[2].String()) {
				t.Fatal(e.w.Denied())
			}
		})
	}
}

func TestSingleWipeRechecksBeforeFirstWrite(t *testing.T) {
	e := newEnv(t)
	e.svc.Single = &single.Manager{Dir: t.TempDir()}
	ctx := context.Background()
	pv, err := e.svc.PreviewDiskCreate(ctx, e.admin, DiskCreateParams{Name: "SSD", ByID: linkD, Wipe: true})
	if err != nil {
		t.Fatal(err)
	}
	p := e.plan(pv.ID)
	cmds, fps, err := decodePlan(p)
	if err != nil {
		t.Fatal(err)
	}
	wrong, _ := sysexec.WipefsAll(sysexec.ByID(linkB))
	for _, bad := range [][]sysexec.Cmd{cmds[1:], {wrong, cmds[1], cmds[2]}, {cmds[2], cmds[1], cmds[0]}} {
		if e.svc.recheck(ctx, p, bad, fps) == nil {
			t.Fatal("accepted inconsistent commands", bad)
		}
	}
	// The Execute check sees the old signature, the permit sees the changed one.
	scan, _ := sysexec.WipefsScan(sysexec.ByID(linkD))
	e.w.On(scan, sysexectest.Response{Stdout: []byte(`{"signatures":[{"type":"gpt","offset":"0x200"}]}`)})
	job, err := e.execute(e.admin, pv.ID, pv.ConfirmText)
	if err != nil {
		t.Fatal(err)
	}
	if j := e.waitJob(job.ID); j.State != store.JobFailed || len(e.w.Destructive()) != 0 || !contains(e.w.Denied(), cmds[0].String()) {
		t.Fatal(j, e.w.Destructive(), e.w.Denied())
	}
}
