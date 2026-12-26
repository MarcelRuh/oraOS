package store

import "testing"

func TestRecentJobsIncludeOlderWork(t *testing.T) {
	ctx := t.Context()
	s := newStore(t)
	for i := 0; i < 5; i++ {
		j, err := s.CreateJob(ctx, "test", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			continue
		}
		if err = s.StartJob(ctx, j.ID); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			continue
		}
		if err = s.FinishJob(ctx, j.ID, true, nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.RecentJobs(ctx, 1, true)
	if err != nil || len(jobs) != 3 || jobs[0].State != JobDone || jobs[1].State != JobRunning || jobs[2].State != JobQueued {
		t.Fatalf("Aufträge %+v, %v", jobs, err)
	}
	jobs, err = s.ListJobs(ctx, 1)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("Limit: %+v, %v", jobs, err)
	}
}
