package accounts

import (
	"context"
	"encoding/json"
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
		OnChange: func(ctx context.Context) {
			if err := ctx.Err(); err != nil {
				t.Errorf("OnChange mit abgebrochenem Kontext: %v", err)
			}
			changes++
		},
	}
	t.Cleanup(func() {
		if _, err := st.VerifyAudit(context.Background()); err != nil {
			t.Errorf("Audit-Kette: %v", err)
		}
	})
	return s, fs, plans.Actor{UserID: u.ID, UserName: u.Name, IP: "127.0.0.1", Admin: true}, &changes
}

func checkChanges(t *testing.T, got, want int) {
	t.Helper()
	if got != want {
		t.Fatalf("OnChange: %d Aufrufe, erwartet %d", got, want)
	}
}

func TestProvisionSystemError(t *testing.T) {
	s, _, admin, changes := newService(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Passwd = func(ctx context.Context) (map[string]string, error) {
		cancel()
		return nil, ctx.Err()
	}
	s.Provision(ctx, admin.UserName, "geheim-geheim-1")
	checkChanges(t, *changes, 1)
}

func TestCreateUpdateDelete(t *testing.T) {
	s, fs, admin, changes := newService(t)
	ctx := context.Background()

	s.Provision(ctx, "anna", "geheim-geheim-1")
	checkChanges(t, *changes, 1)
	if !fs.Accounts()["anna"] {
		t.Fatal("Setup-Admin hat kein Samba-Konto")
	}

	g, err := s.CreateGroup(ctx, admin, GroupInput{Name: "familie"})
	if err != nil {
		t.Fatal(err)
	}
	checkChanges(t, *changes, 2)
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
	checkChanges(t, *changes, 2)
	ben, err := s.Create(ctx, admin, CreateInput{Name: "ben", Password: "lang-genug-123", Role: "user", Groups: []int64{g.ID}})
	if err != nil {
		t.Fatal(err)
	}
	checkChanges(t, *changes, 3)
	if !fs.Accounts()["ben"] || len(ben.Groups) != 1 || ben.Role != "user" {
		t.Fatalf("ben: %+v accounts=%v", ben, fs.Accounts())
	}
	if _, err := s.Create(ctx, admin, CreateInput{Name: "ben", Password: "lang-genug-123", Role: "user"}); status(err) != http.StatusConflict {
		t.Fatalf("doppelt: %v", err)
	}

	checkChanges(t, *changes, 3)
	// Sperren schaltet das Samba-Konto ab.
	if _, err := s.Update(ctx, admin, ben.ID, UpdateInput{Disabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if fs.Accounts()["ben"] {
		t.Fatal("Samba-Konto noch aktiv")
	}
	checkChanges(t, *changes, 4)
	if _, err := s.Update(ctx, admin, ben.ID, UpdateInput{Disabled: ptr(false), Password: ptr("neues-passwort-9")}); err != nil {
		t.Fatal(err)
	}
	if !fs.Accounts()["ben"] {
		t.Fatal("Samba-Konto nicht wieder aktiv")
	}
	checkChanges(t, *changes, 5)
	// Sich selbst sperren oder herabstufen geht nicht.
	if _, err := s.Update(ctx, admin, admin.UserID, UpdateInput{Role: ptr("user")}); status(err) != http.StatusForbidden {
		t.Fatalf("selbst herabstufen: %v", err)
	}
	if err := s.Delete(ctx, admin, admin.UserID); status(err) != http.StatusForbidden {
		t.Fatalf("selbst löschen: %v", err)
	}
	if _, err := s.Update(ctx, admin, ben.ID, UpdateInput{Disabled: ptr(true), Groups: ptr([]int64{12345})}); status(err) != http.StatusBadRequest {
		t.Fatalf("unbekannte Gruppe: %v", err)
	}

	u, err := s.Store.UserByID(ctx, ben.ID)
	if err != nil || u.Disabled || !fs.Accounts()["ben"] {
		t.Fatalf("Sperre trotz unbekannter Gruppe: gesperrt=%t, Fehler=%v", u.Disabled, err)
	}

	groups, err := s.Groups(ctx)
	if err != nil || len(groups) != 1 || len(groups[0].Members) != 1 {
		t.Fatalf("Gruppen: %+v %v", groups, err)
	}
	checkChanges(t, *changes, 5)
	if err := s.Delete(ctx, admin, ben.ID); err != nil {
		t.Fatal(err)
	}
	checkChanges(t, *changes, 6)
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
	checkChanges(t, *changes, 6)
}

type afterRun struct {
	sysexec.Runner
	after func()
}

func (r afterRun) Run(ctx context.Context, cmd sysexec.Cmd) (sysexec.Result, error) {
	res, err := r.Runner.Run(ctx, cmd)
	r.after()
	return res, err
}

func TestUpdateGroupDisappearsAfterLock(t *testing.T) {
	s, fs, admin, changes := newService(t)
	ctx := context.Background()
	ben, err := s.Create(ctx, admin, CreateInput{Name: "ben", Password: "lang-genug-123", Role: "user"})
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.Store.CreateGroup(ctx, "familie", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Die Gruppe verschwindet nach der Samba-Sperre, vor SetUserGroups.
	s.Run = afterRun{fs, func() {
		if err := s.Store.DeleteGroup(ctx, g.ID); err != nil {
			t.Fatal(err)
		}
	}}
	_, err = s.Update(ctx, admin, ben.ID, UpdateInput{Disabled: ptr(true), Groups: ptr([]int64{g.ID})})
	if status(err) != http.StatusBadRequest {
		t.Fatalf("unbekannte Gruppe: %v", err)
	}
	u, err := s.Store.UserByID(ctx, ben.ID)
	if err != nil || !u.Disabled || fs.Accounts()["ben"] {
		t.Fatalf("Sperre fehlt: gesperrt=%t, Fehler=%v", u.Disabled, err)
	}
	checkChanges(t, *changes, 2)
	entries, err := s.Store.AuditList(ctx, 0, 1)
	if err != nil || len(entries) != 1 || entries[0].Action != "user.update" || entries[0].Event != "failed" {
		t.Fatalf("Audit zum Teilfehler fehlt: %v %v", entries, err)
	}
	var detail map[string]any
	if err := json.Unmarshal(entries[0].Detail, &detail); err != nil || detail["user"] != "ben" ||
		detail["disabled"] != true || detail["partial"] != true || detail["groups"] != nil {
		t.Fatalf("Audit zum Teilfehler: %s", entries[0].Detail)
	}
}

func TestGroupsAndPassword(t *testing.T) {
	s, _, admin, changes := newService(t)
	ctx := context.Background()

	if _, err := s.CreateGroup(ctx, admin, GroupInput{Name: "Familie!"}); status(err) != http.StatusBadRequest {
		t.Fatalf("Gruppenname: %v", err)
	}
	g, err := s.CreateGroup(ctx, admin, GroupInput{Name: "familie", Members: []int64{admin.UserID}})
	if err != nil {
		t.Fatal(err)
	}
	checkChanges(t, *changes, 1)
	if _, err := s.CreateGroup(ctx, admin, GroupInput{Name: "familie"}); status(err) != http.StatusConflict {
		t.Fatalf("doppelt: %v", err)
	}
	if _, err := s.UpdateGroup(ctx, admin, g.ID, GroupInput{Name: "familie", Members: []int64{999}}); status(err) != http.StatusBadRequest {
		t.Fatalf("unbekanntes Mitglied: %v", err)
	}
	checkChanges(t, *changes, 1)
	g2, err := s.UpdateGroup(ctx, admin, g.ID, GroupInput{Name: "eltern"})
	if err != nil || g2.Name != "eltern" || g2.Members == nil || len(g2.Members) != 0 {
		t.Fatalf("umbenennen: %+v %v", g2, err)
	}
	checkChanges(t, *changes, 2)
	if err := s.DeleteGroup(ctx, admin, g.ID); err != nil {
		t.Fatal(err)
	}
	checkChanges(t, *changes, 3)
	if err := s.DeleteGroup(ctx, admin, g.ID); status(err) != http.StatusNotFound {
		t.Fatalf("zweimal löschen: %v", err)
	}
	checkChanges(t, *changes, 3)

	m := auth.New(s.Store, nil, 1)
	if err := s.ChangeOwnPassword(ctx, admin, "falsch-falsch", "neues-passwort-9", m); status(err) != http.StatusForbidden {
		t.Fatalf("falsches Passwort: %v", err)
	}
	if err := s.ChangeOwnPassword(ctx, admin, "geheim-geheim-1", "kurz", m); status(err) != http.StatusBadRequest {
		t.Fatalf("schwaches Passwort: %v", err)
	}
	if err := s.ChangeOwnPassword(ctx, admin, "geheim-geheim-1", "neues-passwort-9", m); err != nil {
		t.Fatal(err)
	}
	u, _ := s.Store.UserByID(ctx, admin.UserID)
	if ok, _, _ := auth.VerifyPassword(u.PasswordHash, "neues-passwort-9"); !ok {
		t.Fatal("neues Passwort nicht gespeichert")
	}
}

func TestPasswordChangeLimit(t *testing.T) {
	s, _, admin, _ := newService(t)
	m := auth.New(s.Store, nil, 1)
	check := func(pw string) error {
		return s.ChangeOwnPassword(t.Context(), admin, pw, "kurz", m)
	}
	for _, attempts := range []int{4, 5} {
		for range attempts {
			if err := check("falsch"); status(err) != http.StatusForbidden {
				t.Fatalf("Fehlversuch: %v", err)
			}
		}
		err := check("geheim-geheim-1")
		if attempts == 4 {
			// Richtige Bestätigung setzt die Fehlversuche zurück.
			if status(err) != http.StatusBadRequest {
				t.Fatalf("schwaches neues Passwort: %v", err)
			}
		} else if ae := new(auth.Error); !errors.As(err, &ae) || ae.Status != http.StatusTooManyRequests {
			t.Fatalf("Sperre fehlt: %v", err)
		}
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

func TestISOAccountLifecycle(t *testing.T) {
	s, fs, admin, _ := newService(t)
	ctx := t.Context()
	// Die ISO hat das sudo-Konto schon auf dem Ziel angelegt.
	s.Provision(ctx, admin.UserName, "geheim-geheim-1")
	s.Passwd = func(context.Context) (map[string]string, error) {
		return map[string]string{"anna": sysexec.AdminComment}, nil
	}
	m := auth.New(s.Store, nil, 1)
	if err := s.ChangeOwnPassword(ctx, admin, "geheim-geheim-1", "neues-passwort-9", m); status(err) != http.StatusConflict {
		t.Fatal("Konsolenkonto ohne Zuordnung übernommen")
	}
	if err := s.Store.SetSettings(ctx, map[string]string{"accounts.isoConsole": "anna", SettingResync: `["anna"]`}); err != nil {
		t.Fatal(err)
	}
	s.AfterLogin(ctx, "anna", "geheim-geheim-1")
	if v, _, _ := s.Store.Setting(ctx, SettingResync); v != "[]" {
		t.Fatal("Samba nicht abgeglichen")
	}
	if err := s.ChangeOwnPassword(ctx, admin, "geheim-geheim-1", "neues-passwort-9", m); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Login(ctx, "anna", "neues-passwort-9", false, auth.Client{IP: admin.IP}); err != nil {
		t.Fatal(err)
	}
	u, err := s.Store.CreateUser(ctx, "zwei", "hash", store.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	other := plans.Actor{UserID: u.ID, UserName: u.Name, Admin: true}
	if err := s.Delete(ctx, other, admin.UserID); err != nil {
		t.Fatal(err)
	}
	if smb, ok := fs.Accounts()["anna"]; !ok || smb {
		t.Fatal("Samba-Zugang muss weg, sudo-Konto muss bleiben")
	}
	if _, err := s.Create(ctx, other, CreateInput{Name: "anna", Password: "ein-langes-passwort", Role: "user"}); status(err) != http.StatusConflict {
		t.Fatal("Konsolenkonto durch neues Konto übernommen")
	}
}
