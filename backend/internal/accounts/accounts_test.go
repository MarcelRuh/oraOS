package accounts

import (
	"context"
	"errors"
	"net/http"
	"os"
	"testing"

	"oraos/internal/auth"
	"oraos/internal/fakesys"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

func status(err error) int {
	var se *svc.Error
	if errors.As(err, &se) {
		return se.Status
	}
	return 0
}

func ptr[T any](v T) *T { return &v }

func newService(t *testing.T) (*Service, *fakesys.System, plans.Actor, *int) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	hash, err := auth.HashPassword("geheim-geheim-1")
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, "anna", hash, store.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	fs := fakesys.New()
	changes := 0
	s := &Service{Store: st, Run: fs,
		Passwd: func(context.Context) (map[string]string, error) {
			m := map[string]string{"root": "root", "carla": "Carla Fremd"}
			for n := range fs.Accounts() {
				m[n] = sysexec.AccountComment
			}
			return m, nil
		},
		OnChange: func(context.Context) { changes++ },
	}
	t.Cleanup(func() {
		if _, err := st.VerifyAudit(context.Background()); err != nil {
			t.Errorf("Audit-Kette: %v", err)
		}
	})
	return s, fs, plans.Actor{UserID: u.ID, UserName: u.Name, IP: "127.0.0.1", Admin: true}, &changes
}

func TestCreateUpdateDelete(t *testing.T) {
	s, fs, admin, changes := newService(t)
	ctx := context.Background()

	s.Provision(ctx, "anna", "geheim-geheim-1")
	if !fs.Accounts()["anna"] {
		t.Fatal("Setup-Admin hat kein Samba-Konto")
	}

	g, err := s.CreateGroup(ctx, admin, GroupInput{Name: "familie"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, admin, CreateInput{Name: "ben", Password: "kurz", Role: "user"}); status(err) != http.StatusBadRequest {
		t.Fatalf("schwaches Passwort: %v", err)
	}
	if _, err := s.Create(ctx, admin, CreateInput{Name: "carla", Password: "lang-genug-123", Role: "user"}); status(err) != http.StatusConflict {
		t.Fatalf("fremdes Systemkonto: %v", err)
	}
	if _, err := s.Create(ctx, admin, CreateInput{Name: "ben", Password: "lang-genug-123", Role: "chef"}); status(err) != http.StatusBadRequest {
		t.Fatalf("Rolle: %v", err)
	}
	if _, err := s.Create(ctx, admin, CreateInput{Name: "ben", Password: "lang-genug-123", Role: "user", Groups: []int64{999}}); status(err) != http.StatusBadRequest {
		t.Fatalf("unbekannte Gruppe: %v", err)
	}
	if fs.Accounts()["ben"] {
		t.Fatal("Systemkonto trotz Fehler angelegt")
	}
	ben, err := s.Create(ctx, admin, CreateInput{Name: "ben", Password: "lang-genug-123", Role: "user", Groups: []int64{g.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if !fs.Accounts()["ben"] || len(ben.Groups) != 1 || ben.Role != "user" {
		t.Fatalf("ben: %+v accounts=%v", ben, fs.Accounts())
	}
	if _, err := s.Create(ctx, admin, CreateInput{Name: "ben", Password: "lang-genug-123", Role: "user"}); status(err) != http.StatusConflict {
		t.Fatalf("doppelt: %v", err)
	}

	// Sperren schaltet das Samba-Konto ab.
	if _, err := s.Update(ctx, admin, ben.ID, UpdateInput{Disabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if fs.Accounts()["ben"] {
		t.Fatal("Samba-Konto noch aktiv")
	}
	if _, err := s.Update(ctx, admin, ben.ID, UpdateInput{Disabled: ptr(false), Password: ptr("neues-passwort-9")}); err != nil {
		t.Fatal(err)
	}
	if !fs.Accounts()["ben"] {
		t.Fatal("Samba-Konto nicht wieder aktiv")
	}
	// Sich selbst sperren oder herabstufen geht nicht.
	if _, err := s.Update(ctx, admin, admin.UserID, UpdateInput{Role: ptr("user")}); status(err) != http.StatusForbidden {
		t.Fatalf("selbst herabstufen: %v", err)
	}
	if err := s.Delete(ctx, admin, admin.UserID); status(err) != http.StatusForbidden {
		t.Fatalf("selbst löschen: %v", err)
	}
	if _, err := s.Update(ctx, admin, ben.ID, UpdateInput{Groups: ptr([]int64{12345})}); status(err) != http.StatusBadRequest {
		t.Fatalf("unbekannte Gruppe: %v", err)
	}

	groups, err := s.Groups(ctx)
	if err != nil || len(groups) != 1 || len(groups[0].Members) != 1 {
		t.Fatalf("Gruppen: %+v %v", groups, err)
	}
	if err := s.Delete(ctx, admin, ben.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := fs.Accounts()["ben"]; ok {
		t.Fatal("Systemkonto nicht entfernt")
	}
	if err := s.Delete(ctx, admin, ben.ID); status(err) != http.StatusNotFound {
		t.Fatalf("zweimal löschen: %v", err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "anna" {
		t.Fatalf("Liste: %+v %v", list, err)
	}
	if *changes == 0 {
		t.Fatal("OnChange nie aufgerufen")
	}
}

func TestGroupsAndPassword(t *testing.T) {
	s, _, admin, _ := newService(t)
	ctx := context.Background()

	if _, err := s.CreateGroup(ctx, admin, GroupInput{Name: "Familie!"}); status(err) != http.StatusBadRequest {
		t.Fatalf("Gruppenname: %v", err)
	}
	g, err := s.CreateGroup(ctx, admin, GroupInput{Name: "familie", Members: []int64{admin.UserID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateGroup(ctx, admin, GroupInput{Name: "familie"}); status(err) != http.StatusConflict {
		t.Fatalf("doppelt: %v", err)
	}
	if _, err := s.UpdateGroup(ctx, admin, g.ID, GroupInput{Name: "familie", Members: []int64{999}}); status(err) != http.StatusBadRequest {
		t.Fatalf("unbekanntes Mitglied: %v", err)
	}
	g2, err := s.UpdateGroup(ctx, admin, g.ID, GroupInput{Name: "eltern"})
	if err != nil || g2.Name != "eltern" || g2.Members == nil || len(g2.Members) != 0 {
		t.Fatalf("umbenennen: %+v %v", g2, err)
	}
	if err := s.DeleteGroup(ctx, admin, g.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteGroup(ctx, admin, g.ID); status(err) != http.StatusNotFound {
		t.Fatalf("zweimal löschen: %v", err)
	}

	if err := s.ChangeOwnPassword(ctx, admin, "falsch-falsch", "neues-passwort-9"); status(err) != http.StatusForbidden {
		t.Fatalf("falsches Passwort: %v", err)
	}
	if err := s.ChangeOwnPassword(ctx, admin, "geheim-geheim-1", "kurz"); status(err) != http.StatusBadRequest {
		t.Fatalf("schwaches Passwort: %v", err)
	}
	if err := s.ChangeOwnPassword(ctx, admin, "geheim-geheim-1", "neues-passwort-9"); err != nil {
		t.Fatal(err)
	}
	u, _ := s.Store.UserByID(ctx, admin.UserID)
	if ok, _, _ := auth.VerifyPassword(u.PasswordHash, "neues-passwort-9"); !ok {
		t.Fatal("neues Passwort nicht gespeichert")
	}
}

func TestReadPasswd(t *testing.T) {
	p := t.TempDir() + "/passwd"
	writeFile(t, p, "root:x:0:0:root:/root:/bin/false\nben:x:1001:1001:oraOS:/nonexistent:/usr/sbin/nologin\nkaputt\n")
	m, err := ReadPasswd(p)
	if err != nil {
		t.Fatal(err)
	}
	if m["root"] != "root" || m["ben"] != sysexec.AccountComment || len(m) != 2 {
		t.Fatalf("passwd: %v", m)
	}
}

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAfterLoginResync(t *testing.T) {
	s, fs, _, changes := newService(t)
	ctx := context.Background()
	if err := s.Store.SetSetting(ctx, SettingResync, `["anna","bert"]`); err != nil {
		t.Fatal(err)
	}
	s.AfterLogin(ctx, "zoe", "egal-egal-1")
	if *changes != 0 {
		t.Fatal("fremdes Konto abgeglichen")
	}
	s.AfterLogin(ctx, "anna", "geheim-geheim-1")
	if _, ok := fs.Accounts()["anna"]; !ok {
		t.Fatalf("Systemkonto fehlt: %v", fs.Accounts())
	}
	if v, _, _ := s.Store.Setting(ctx, SettingResync); v != `["bert"]` {
		t.Fatalf("resync = %q", v)
	}
	if *changes != 1 {
		t.Fatalf("changes = %d", *changes)
	}
}
