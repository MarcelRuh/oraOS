package store

import (
	"errors"
	"testing"
)

func TestPasskeyLifecycle(t *testing.T) {
	ctx := t.Context()
	s := newStore(t)
	u := mkUser(t, s, "anna", RoleAdmin)
	other := mkUser(t, s, "berta", RoleAdmin)
	sess := mkSession(t, s, u, "anmeldung")
	k := Passkey{ID: "ausweis", UserID: u.ID, Name: "Handy", RPID: "nas.local", Origin: "https://nas.local", Handle: []byte("anna"), Data: []byte("eins")}
	if err := s.AddPasskey(ctx, k, sess.ID, u.PasswordHash); err != nil {
		t.Fatal(err)
	}
	if err := s.RemovePasskey(ctx, other.ID, k.ID, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("fremder Schlüssel: %v", err)
	}
	if _, err := s.Passkey(ctx, k.ID, "anderer.host", k.Origin); !errors.Is(err, ErrNotFound) {
		t.Fatalf("fremder Host: %v", err)
	}
	if _, err := s.Passkey(ctx, k.ID, k.RPID, "https://nas.local:444"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("fremder Port: %v", err)
	}
	use := PasskeyUse{ID: k.ID, Before: k.Data, After: []byte("zwei")}
	login := func(token string) error {
		_, err := s.CreateSession(ctx, hash(token), u, "token", "127.0.0.1", "Test", 60, 120, use)
		return err
	}
	if err := login("passkey"); err != nil {
		t.Fatal(err)
	}
	if err := login("erneut"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("alter Zähler: %v", err)
	}
	if err := s.RehashPassword(ctx, u.ID, u.PasswordHash, "neuer-hash"); err != nil {
		t.Fatal(err)
	}
	if keys, err := s.Passkeys(ctx, u.ID); err != nil || len(keys) != 1 || string(keys[0].Data) != "zwei" {
		t.Fatalf("nach Rehash: %+v, %v", keys, err)
	}
	u.PasswordHash = "neuer-hash"
	use.Before = use.After
	if err := s.SetUserDisabled(ctx, u.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := login("gesperrt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("gesperrt: %v", err)
	}
	if err := s.SetUserDisabled(ctx, u.ID, false); err != nil {
		t.Fatal(err)
	}
	sess = mkSession(t, s, u, "aktiv")
	if err := login("vorwechsel"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPasswordHash(ctx, u.ID, "passwortwechsel", sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionByToken(ctx, hash("vorwechsel")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Sitzung nach Passwortwechsel: %v", err)
	}
	if _, err := s.CreateSession(ctx, hash("alt"), u, "token", "127.0.0.1", "Test", 60, 120); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Anmeldung mit veraltetem Passwort: %v", err)
	}
	u.PasswordHash = "passwortwechsel"
	if err := login("widerrufen"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Passwortwechsel: %v", err)
	}
	if err := s.AddPasskey(ctx, k, sess.ID, "neuer-hash"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("veraltete Bestätigung: %v", err)
	}
	if err := s.AddPasskey(ctx, k, sess.ID, "passwortwechsel"); err != nil {
		t.Fatal(err)
	}
	use.Before = k.Data
	if err := login("geraet"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemovePasskey(ctx, u.ID, k.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionByToken(ctx, hash("geraet")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Sitzung nach Widerruf: %v", err)
	}
	if _, err := s.SessionByToken(ctx, hash("aktiv")); err != nil {
		t.Fatalf("Passwortsitzung beendet: %v", err)
	}
	use.Before = use.After
	if err := login("entfernt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Schlüssel entfernt: %v", err)
	}
}
