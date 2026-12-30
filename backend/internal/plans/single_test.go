package plans

import (
	"context"
	"testing"

	"oraos/internal/single"
	"oraos/internal/store"
	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

func TestSingleSignatureAfterConfirmation(t *testing.T) {
	e := newEnv(t)
	e.svc.Single = &single.Manager{Dir: t.TempDir()}
	pv, err := e.svc.PreviewDiskCreate(context.Background(), e.admin, DiskCreateParams{"SSD", linkB})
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
	for _, bad := range []DiskCreateParams{{"SSD", linkSys}, {"SSD", linkD}, {"SSD", linkE}, {"SSD", "/dev/sdb"}, {"../bad", linkB}} {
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
