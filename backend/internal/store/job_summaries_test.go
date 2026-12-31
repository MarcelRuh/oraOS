package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestJobSummaries(t *testing.T) {
	s := newStore(t)
	u := mkUser(t, s, "anna", RoleAdmin)
	ctx := t.Context()
	j, err := s.CreateJob(ctx, "files.copy", "", u.ID)
	if err != nil {
		t.Fatal(err)
	}
	result := json.RawMessage(`{"copy":{"done":1,"outcome":{"made":["private.txt"]}},"cancelled":true}`)
	if err = s.FinishJob(ctx, j.ID, false, result, ""); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.JobSummaries(ctx, 1, true, u.ID)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err, jobs)
	}
	got := string(jobs[0].Result)
	if strings.Contains(got, "outcome") || !strings.Contains(got, `"done":1`) || !strings.Contains(got, `"cancelled":true`) {
		t.Errorf("Übersicht: %s", got)
	}
	detail, err := s.VisibleJob(ctx, j.ID, u.ID)
	if err != nil || string(detail.Result) != string(result) {
		t.Fatal(detail, err)
	}
	for _, id := range []int64{0, u.ID + 1} {
		list, err := s.JobSummaries(ctx, 1, false, id)
		if err != nil || len(list) != 1 || len(list[0].Result) != 0 {
			t.Fatal("fremde Kopie in Übersicht", list, err)
		}
		detail, err := s.VisibleJob(ctx, j.ID, id)
		if err != nil || len(detail.Result) != 0 {
			t.Fatal("fremde Details", detail, err)
		}
	}
}

func TestJobSummariesKeepActive(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	u := mkUser(t, s, "ben", RoleAdmin)
	q := json.RawMessage(`{"copy":{"question":{"id":"a"}}}`)
	active, err := s.CreateJobWithResult(ctx, "files.copy", "", u.ID, q)
	if err != nil {
		t.Fatal(err)
	}
	other := json.RawMessage(`{"ok":true}`)
	j, err := s.CreateJobWithResult(ctx, "other", "", 0, other)
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.JobSummaries(ctx, 1, true, u.ID)
	if err != nil || len(list) != 2 || list[0].ID != j.ID || string(list[0].Result) != string(other) || list[1].ID != active.ID || string(list[1].Result) != string(q) {
		t.Fatal(list, err)
	}
}

func BenchmarkJobSummaries(b *testing.B) {
	ctx := b.Context()
	s, err := Open(ctx, b.TempDir(), nil)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	u, err := s.CreateUser(ctx, "anna", "$argon2id$dummy", RoleAdmin)
	if err != nil {
		b.Fatal(err)
	}
	j, err := s.CreateJob(ctx, "files.copy", "", u.ID)
	if err != nil {
		b.Fatal(err)
	}
	result := json.RawMessage(`{"copy":{"done":10000,"outcome":{"made":[` + strings.Repeat(`"Urlaub-2026-001.jpg",`, 9999) + `"Ende.jpg"]}}}`)
	if err = s.FinishJob(ctx, j.ID, true, result, ""); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		jobs, err := s.JobSummaries(ctx, 20, true, u.ID)
		if err != nil || len(jobs) != 1 {
			b.Fatal(err)
		}
	}
}
