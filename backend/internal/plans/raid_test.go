package plans

import (
	"context"
	"oraos/internal/mdraid"
	"oraos/internal/store"
	"oraos/internal/sysexec"
	"testing"
)

func TestRaidCreate(t *testing.T) {
	e := newEnv(t)
	e.svc.RAID = &mdraid.Manager{Dir: t.TempDir()}
	ctx := context.Background()
	in := mdraid.Params{Name: "Archiv", Level: "raid1", ByIDs: []string{linkB, linkC}}
	_, err := e.svc.PreviewRaidCreate(ctx, Actor{}, in)
	wantCode(t, err, CodeForbidden)
	for _, bad := range []string{linkB, linkD, linkE, linkSys, "/dev/sda"} {
		p := in
		p.ByIDs = []string{linkB, bad}
		if _, err := e.svc.PreviewRaidCreate(ctx, e.admin, p); err == nil {
			t.Fatal(bad)
		}
	}
	bad := in
	bad.Name = "../root"
	if _, err := e.svc.PreviewRaidCreate(ctx, e.admin, bad); err == nil {
		t.Fatal("invalid name")
	}
	pv, err := e.svc.PreviewRaidCreate(ctx, e.admin, in)
	if err != nil {
		t.Fatal(err)
	}
	cmds := e.planCmds(pv.ID)
	if pv.ConfirmKind != "name" || pv.ConfirmText != in.Name || len(cmds) != 4 || cmds[0].Program() != sysexec.Mdadm || cmds[2].Program() != sysexec.Mke2fs {
		t.Fatal(pv)
	}
	_, err = e.execute(e.admin, pv.ID, "wrong")
	wantCode(t, err, CodeConfirmMismatch)
	e.w.swapAt(1)
	_, err = e.execute(e.admin, pv.ID, in.Name)
	wantCode(t, err, CodeDiskChanged)
}
func TestRaidCannotFormatUnverified(t *testing.T) {
	e := newEnv(t)
	e.svc.RAID = &mdraid.Manager{Dir: t.TempDir()}
	pv, err := e.svc.PreviewRaidCreate(context.Background(), e.admin, mdraid.Params{Name: "Archiv", Level: "raid1", ByIDs: []string{linkB, linkC}})
	if err != nil {
		t.Fatal(err)
	}
	j, err := e.execute(e.admin, pv.ID, pv.ConfirmText)
	if err != nil {
		t.Fatal(err)
	}
	if job := e.waitJob(j.ID); job.State != store.JobFailed || len(e.w.Destructive()) != 1 || e.w.Destructive()[0] != e.planCmds(pv.ID)[0].String() {
		t.Fatal(job, e.w.Destructive())
	}
}
