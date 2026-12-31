package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"oraos/internal/files"
	"oraos/internal/store"
)

func BenchmarkCopyJobList(b *testing.B) {
	ctx := b.Context()
	db, err := store.Open(ctx, b.TempDir(), nil)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	u, err := db.CreateUser(ctx, "anna", "$argon2id$dummy", store.RoleAdmin)
	if err != nil {
		b.Fatal(err)
	}
	j, err := db.CreateJob(ctx, files.JobCopy, "", u.ID)
	if err != nil {
		b.Fatal(err)
	}
	paths := make([]string, 10000)
	for i := range paths {
		paths[i] = fmt.Sprintf("Urlaub-2026-%05d.jpg", i)
	}
	result, err := json.Marshal(map[string]any{"copy": map[string]any{"done": len(paths), "outcome": map[string]any{"made": paths}}})
	if err != nil {
		b.Fatal(err)
	}
	if err = db.FinishJob(ctx, j.ID, true, result, ""); err != nil {
		b.Fatal(err)
	}
	srv := Server{Deps: Deps{Store: db, Files: &files.Service{}}}
	req := httptest.NewRequestWithContext(context.WithValue(ctx, sessionKey, store.Session{UserID: u.ID}), "GET", "/api/v1/jobs?includeActive=true&limit=20", nil)
	for b.Loop() {
		w := httptest.NewRecorder()
		srv.handleJobs(w, req)
		if w.Code != 200 || w.Body.Len() > 2048 {
			b.Fatal(w.Code, w.Body.Len())
		}
	}
}
