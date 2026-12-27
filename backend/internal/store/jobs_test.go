package store

import (
	"encoding/json"
	"testing"
)

func TestCreateJobWithResult(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	if _, err := s.CreateJobWithResult(ctx, "app.install", "", 0, json.RawMessage("{")); err == nil {
		t.Fatal("ungültiges JSON angenommen")
	}
	const target = `{"appId":"radarr"}`
	j, err := s.CreateJobWithResult(ctx, "app.install", "", 0, json.RawMessage(target))
	if err != nil || j.State != JobQueued || string(j.Result) != target {
		t.Fatalf("queued: %+v, %v", j, err)
	}
	if err = s.StartJob(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.JobProgress(ctx, j.ID, 0.25, "Download"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateJob(ctx, "other", "", 0); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.RecentJobs(ctx, 1, true)
	if err != nil || len(jobs) != 2 || jobs[1].ID != j.ID || jobs[1].Progress != 0.25 || string(jobs[1].Result) != target || len(jobs[0].Result) != 0 {
		t.Fatalf("laufende Aufträge: %+v, %v", jobs, err)
	}
}
