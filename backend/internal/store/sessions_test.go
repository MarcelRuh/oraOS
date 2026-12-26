package store

import (
	"context"
	"errors"
	"testing"
)

func TestSessionBackgroundRead(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	u := mkUser(t, s, "anna", RoleAdmin)
	sess := mkSession(t, s, u, "idle")
	exec(t, s, "UPDATE sessions SET last_seen=unixepoch()-600 WHERE id=?", sess.ID)
	read := func() int64 {
		t.Helper()
		var seen int64
		if err := s.db.QueryRow("SELECT last_seen FROM sessions WHERE id=?", sess.ID).Scan(&seen); err != nil {
			t.Fatal(err)
		}
		return seen
	}
	before := read()
	if _, err := s.LookupSession(ctx, hash("idle")); err != nil {
		t.Fatal(err)
	}
	if read() != before {
		t.Fatal("Hintergrundabfrage hat Sitzung verlängert")
	}
	if _, err := s.SessionByToken(ctx, hash("idle")); err != nil {
		t.Fatal(err)
	}
	if read() <= before {
		t.Fatal("Aktivität hat Sitzung nicht verlängert")
	}
	exec(t, s, "UPDATE sessions SET last_seen=unixepoch()-idle_secs WHERE id=?", sess.ID)
	if _, err := s.LookupSession(ctx, hash("idle")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("abgelaufene Sitzung: %v", err)
	}
}
