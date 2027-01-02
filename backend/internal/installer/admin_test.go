package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/auth"
	"oraos/internal/config"
	"oraos/internal/store"
)

func TestISOAdminLogin(t *testing.T) {
	in, ds := newDev(t)
	ctx := t.Context()
	s := validSettings(t, in)
	s.User, s.Password = "nas_42", "Ein Test: Äpfel & Birnen!"
	if err := in.Start(ctx, s); err != nil {
		t.Fatal(err)
	}
	if status := waitPhase(t, in); status.Phase != PhaseDone {
		t.Fatal(status.Error)
	}
	dir := filepath.Join(ds.Root(), config.Default().DataDir)
	file := filepath.Join(dir, store.FileName)
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatalf("Zieldatenbank fehlt oder falsche Rechte: %v, %v", fi, err)
	}
	if strings.Contains(readFile(t, file), s.Password) {
		t.Fatal("Klartextpasswort in der Datenbank")
	}
	st, err := store.Open(ctx, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	users, err := st.ListUsers(ctx)
	if err != nil || len(users) != 1 || users[0].Name != s.User || !users[0].IsAdmin() {
		t.Fatalf("Erster Web-Admin fehlt: %v", err)
	}
	if n, err := st.VerifyAudit(ctx); err != nil || n != 1 {
		t.Fatalf("Audit: %d, %v", n, err)
	}
	var sessions int
	if err := st.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions").Scan(&sessions); err != nil || sessions != 0 {
		t.Fatal("Die Installation darf keine Sitzung eröffnen")
	}
	if names, _, err := st.Setting(ctx, "accounts.resync"); err != nil || names != `["nas_42"]` {
		t.Fatal("Samba-Abgleich fehlt")
	}
	m := auth.New(st, nil, 1)
	if err := m.EnsureSetupCode(ctx, true); err != nil {
		t.Fatal(err)
	}
	if needed, err := m.NeedsSetup(ctx); err != nil || needed {
		t.Fatal("Weboberfläche verlangt noch eine Einrichtung")
	}
	if valid, err := st.SetupCodeValid(ctx); err != nil || valid {
		t.Fatal("Unerwarteter Einrichtungscode")
	}
	client := auth.Client{IP: "127.0.0.1"}
	if _, err := m.Login(ctx, s.User, "falsch", false, client); err == nil {
		t.Fatal("Falsches Passwort akzeptiert")
	}
	login, err := m.Login(ctx, s.User, s.Password, false, client)
	if err != nil || !login.Session.User.IsAdmin() || login.Session.User.Name != s.User {
		t.Fatalf("Web-Anmeldung: %v", err)
	}
}

func TestISOAdminPreservesExistingDatabase(t *testing.T) {
	in, _ := newDev(t)
	ctx := t.Context()
	dir := in.path(config.Default().DataDir)
	st, err := store.Open(ctx, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateUser(ctx, "vorhanden", "original", store.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if err := in.installWebAdmin(ctx, "neu", testPassword); err == nil {
		t.Fatal("Vorhandene Datenbank angenommen")
	}
	users, err := st.ListUsers(ctx)
	if err != nil || len(users) != 1 || users[0].Name != "vorhanden" || users[0].PasswordHash != "original" {
		t.Fatal("Vorhandenes Konto verändert")
	}
}
