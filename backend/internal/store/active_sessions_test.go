package store

import (
	"context"
	"errors"
	"testing"
)

func TestActiveSessionsIsolation(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	a := mkUser(t, s, "anna", RoleAdmin)
	b := mkUser(t, s, "berta", RoleAdmin)
	me := mkSession(t, s, a, "one")
	other := mkSession(t, s, b, "two")
	idle := mkSession(t, s, a, "old")
	exec(t, s, "UPDATE sessions SET last_seen=unixepoch()-idle_secs WHERE id=?", idle.ID)
	mkSession(t, s, a, "three")
	list, err := s.ActiveSessions(ctx, me)
	if err != nil || len(list) != 2 || list[0].Current || !list[1].Current {
		t.Fatalf("Sitzungen: %v %v", list, err)
	}
	for _, id := range []string{sessionHandle(hash("two")), sessionHandle(hash("old")), list[1].ID, ""} {
		if err := s.RevokeSession(ctx, me, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unzulässiges Ziel %q: %v", id, err)
		}
	}
	if err := s.RevokeSession(ctx, other, list[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := s.RevokeSession(ctx, me, list[0].ID); err != nil {
		t.Fatal(err)
	}
	mkSession(t, s, a, "four")
	if err := s.RevokeSession(ctx, me, list[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	for _, token := range []string{"one", "two", "four"} {
		if _, err := s.SessionByToken(ctx, hash(token)); err != nil {
			t.Fatal(err)
		}
	}
}
