package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func exec(t *testing.T, s *Store, q string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func hash(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

func mkUser(t *testing.T, s *Store, name, role string) User {
	t.Helper()
	u, err := s.CreateUser(context.Background(), name, "$argon2id$dummy", role)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func mkSession(t *testing.T, s *Store, u User, token string) Session {
	t.Helper()
	sess, err := s.CreateSession(context.Background(), hash(token), u, "csrf-"+token, "192.0.2.1", "test", 3600, 86400)
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func TestOpenAndMigrate(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.SchemaVersion(ctx)
	if err != nil || v != 4 {
		t.Fatalf("Schemaversion = %d, %v", v, err)
	}
	var mode string
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v", mode, err)
	}
	mkUser(t, s, "anna", RoleAdmin)
	s.Close()

	fi, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("Rechte = %v, erwartet 0600", fi.Mode().Perm())
	}

	// Erneut öffnen: Migrationen nicht doppelt, Daten bleiben.
	s, err = Open(ctx, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.UserByName(ctx, "ANNA"); err != nil {
		t.Errorf("Konto nach erneutem Öffnen: %v", err)
	}
	var n int
	s.db.QueryRow("SELECT COUNT(*) FROM schema_migrations").Scan(&n)
	if n != 4 {
		t.Errorf("schema_migrations = %d Zeilen", n)
	}
}

func TestOpenErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := Open(ctx, "relativ/pfad", nil); err == nil {
		t.Error("relativer Pfad angenommen")
	}
	if _, err := OpenFile(ctx, "/tmp/x?mode=memory", nil); err == nil {
		t.Error("Pfad mit ? angenommen")
	}
	// Neuere Datenbank als dieses orad kennt → Abbruch.
	dir := t.TempDir()
	s, err := Open(ctx, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, s, "INSERT INTO schema_migrations(version, name, applied_at) VALUES (99, 'zukunft', 0)")
	s.Close()
	if _, err := Open(ctx, dir, nil); err == nil || !strings.Contains(err.Error(), "Schemaversion 99") {
		t.Errorf("Zukunftsschema: %v", err)
	}
}

func TestMigrationsWellFormed(t *testing.T) {
	ms, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) == 0 || ms[0].version != 1 {
		t.Fatalf("Migrationen: %+v", ms)
	}
}

func TestIDs(t *testing.T) {
	a, b := NewID(), NewID()
	if a == b || !ValidID(a) || !ValidID(b) {
		t.Fatalf("IDs: %q %q", a, b)
	}
	for _, bad := range []string{"", "abc", strings.Repeat("g", 32), strings.ToUpper(a), a + "0"} {
		if ValidID(bad) {
			t.Errorf("ValidID(%q) = true", bad)
		}
	}
}

func TestUsers(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if ok, _ := s.HasAdmin(ctx); ok {
		t.Fatal("leere DB hat Admin")
	}
	u := mkUser(t, s, "Anna", RoleAdmin)
	if !u.IsAdmin() || u.ID == 0 || u.Lang != "de" {
		t.Fatalf("Konto: %+v", u)
	}
	if _, err := s.CreateUser(ctx, "anna", "h", RoleUser); !errors.Is(err, ErrExists) {
		t.Errorf("doppelter Name (andere Schreibweise): %v", err)
	}
	if _, err := s.CreateUser(ctx, "bob", "h", "root"); err == nil {
		t.Error("unbekannte Rolle angenommen")
	}
	if _, err := s.CreateUser(ctx, "", "h", RoleUser); err == nil {
		t.Error("leerer Name angenommen")
	}
	if ok, _ := s.HasAdmin(ctx); !ok {
		t.Error("HasAdmin = false")
	}
	if err := s.SetPasswordHash(ctx, u.ID, "neu", 0); err != nil {
		t.Fatal(err)
	}
	got, err := s.UserByID(ctx, u.ID)
	if err != nil || got.PasswordHash != "neu" {
		t.Errorf("Hash nach Änderung: %+v %v", got, err)
	}
	if err := s.SetPasswordHash(ctx, 999, "x", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unbekanntes Konto: %v", err)
	}
	if _, err := s.UserByName(ctx, "niemand"); !errors.Is(err, ErrNotFound) {
		t.Errorf("UserByName: %v", err)
	}
	// Gesperrter Admin zählt nicht.
	exec(t, s, "UPDATE users SET disabled = 1 WHERE id = ?", u.ID)
	if ok, _ := s.HasAdmin(ctx); ok {
		t.Error("gesperrter Admin zählt")
	}
}

func TestSetupCode(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)

	if _, _, err := s.CreateFirstAdmin(ctx, "ABCD2345", "admin", "h"); !errors.Is(err, ErrSetupNoCode) {
		t.Fatalf("ohne Code: %v", err)
	}
	if err := s.SetSetupCode(ctx, "ABCD2345", 3600); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.SetupCodeValid(ctx); !ok {
		t.Fatal("Code ungültig")
	}
	if _, _, err := s.CreateFirstAdmin(ctx, "FALSCH22", "admin", "h"); !errors.Is(err, ErrSetupCode) {
		t.Fatalf("falscher Code: %v", err)
	}
	var failures int
	s.db.QueryRow("SELECT failures FROM setup_code").Scan(&failures)
	if failures != 1 {
		t.Errorf("Fehlversuche = %d", failures)
	}
	u, _, err := s.CreateFirstAdmin(ctx, "ABCD2345", "admin", "h")
	if err != nil || !u.IsAdmin() {
		t.Fatalf("richtiger Code: %+v %v", u, err)
	}
	if ok, _ := s.SetupCodeValid(ctx); ok {
		t.Error("Code nach Verbrauch noch gültig")
	}
	if err := s.SetSetupCode(ctx, "ABCD2345", 3600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateFirstAdmin(ctx, "ABCD2345", "zweiter", "h"); !errors.Is(err, ErrSetupDone) {
		t.Errorf("zweiter Admin: %v", err)
	}
	if err := s.ClearSetupCode(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSetupCodeExpiryAndRetire(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	s.SetSetupCode(ctx, "ABCD2345", 3600)
	exec(t, s, "UPDATE setup_code SET expires_at = unixepoch() - 1")
	if _, _, err := s.CreateFirstAdmin(ctx, "ABCD2345", "admin", "h"); !errors.Is(err, ErrSetupNoCode) {
		t.Errorf("abgelaufener Code: %v", err)
	}
	if ok, _ := s.SetupCodeValid(ctx); ok {
		t.Error("abgelaufener Code gültig")
	}

	s.SetSetupCode(ctx, "ABCD2345", 3600)
	var retired bool
	for i := 1; i <= SetupMaxFailures; i++ {
		var err error
		_, retired, err = s.CreateFirstAdmin(ctx, "FALSCH22", "admin", "h")
		if !errors.Is(err, ErrSetupCode) {
			t.Fatalf("Versuch %d: %v", i, err)
		}
		if retired != (i == SetupMaxFailures) {
			t.Fatalf("Versuch %d: retired=%v", i, retired)
		}
	}
	// Danach hilft auch der richtige Code nicht mehr.
	if _, _, err := s.CreateFirstAdmin(ctx, "ABCD2345", "admin", "h"); !errors.Is(err, ErrSetupNoCode) {
		t.Errorf("nach Verwerfen: %v", err)
	}
	if ok, _ := s.SetupCodeValid(ctx); ok {
		t.Error("verworfener Code gültig")
	}
}

func TestSetupCodeConcurrent(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	s.SetSetupCode(ctx, "ABCD2345", 3600)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, err := s.CreateFirstAdmin(ctx, "ABCD2345", "admin"+string(rune('a'+i)), "h")
			if err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			} else if !errors.Is(err, ErrSetupDone) && !errors.Is(err, ErrSetupNoCode) {
				t.Errorf("unerwarteter Fehler: %v", err)
			}
		}(i)
	}
	wg.Wait()
	var admins int
	s.db.QueryRow("SELECT COUNT(*) FROM users WHERE role='admin'").Scan(&admins)
	if ok != 1 || admins != 1 {
		t.Errorf("erfolgreich=%d, Admins=%d – erwartet genau 1", ok, admins)
	}
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, ok, err := s.Setting(ctx, "hostname"); ok || err != nil {
		t.Fatalf("leer: %v %v", ok, err)
	}
	s.SetSetting(ctx, "hostname", "oraos")
	s.SetSetting(ctx, "hostname", "nas")
	v, ok, err := s.Setting(ctx, "hostname")
	if v != "nas" || !ok || err != nil {
		t.Errorf("Setting = %q %v %v", v, ok, err)
	}
}

func TestSessions(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	u := mkUser(t, s, "anna", RoleAdmin)
	sess := mkSession(t, s, u, "tok1")
	if sess.ID == 0 || sess.ExpiresAt-sess.CreatedAt != 86400 || sess.User.Name != "anna" {
		t.Fatalf("Sitzung: %+v", sess)
	}
	got, err := s.SessionByToken(ctx, hash("tok1"))
	if err != nil || got.ID != sess.ID || got.CSRFToken != "csrf-tok1" || !got.User.IsAdmin() {
		t.Fatalf("SessionByToken: %+v %v", got, err)
	}
	if _, err := s.SessionByToken(ctx, hash("falsch")); !errors.Is(err, ErrNotFound) {
		t.Errorf("falsches Token: %v", err)
	}
	if _, err := s.CreateSession(ctx, hash("tok1"), u, "c", "ip", "ua", 1, 1); !errors.Is(err, ErrExists) {
		t.Errorf("doppeltes Token: %v", err)
	}
	if _, err := s.CreateSession(ctx, []byte("kurz"), u, "c", "ip", "ua", 1, 1); err == nil {
		t.Error("ungültiger Hash angenommen")
	}

	// last_seen wird aufgefrischt.
	exec(t, s, "UPDATE sessions SET last_seen = unixepoch() - 600 WHERE id = ?", sess.ID)
	s.SessionByToken(ctx, hash("tok1"))
	var lastSeen, now int64
	s.db.QueryRow("SELECT last_seen, unixepoch() FROM sessions WHERE id = ?", sess.ID).Scan(&lastSeen, &now)
	if now-lastSeen > 5 {
		t.Errorf("last_seen nicht aufgefrischt (%d s alt)", now-lastSeen)
	}

	// Inaktivität.
	exec(t, s, "UPDATE sessions SET last_seen = unixepoch() - 3601 WHERE id = ?", sess.ID)
	if _, err := s.SessionByToken(ctx, hash("tok1")); !errors.Is(err, ErrNotFound) {
		t.Errorf("inaktive Sitzung gültig: %v", err)
	}
	// Höchstdauer.
	s2 := mkSession(t, s, u, "tok2")
	exec(t, s, "UPDATE sessions SET expires_at = unixepoch() WHERE id = ?", s2.ID)
	if _, err := s.SessionByToken(ctx, hash("tok2")); !errors.Is(err, ErrNotFound) {
		t.Errorf("abgelaufene Sitzung gültig: %v", err)
	}
	// Gesperrtes Konto.
	s3 := mkSession(t, s, u, "tok3")
	exec(t, s, "UPDATE users SET disabled = 1 WHERE id = ?", u.ID)
	if _, err := s.SessionByToken(ctx, hash("tok3")); !errors.Is(err, ErrNotFound) {
		t.Errorf("gesperrtes Konto: %v", err)
	}
	exec(t, s, "UPDATE users SET disabled = 0 WHERE id = ?", u.ID)

	if err := s.Purge(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	s.db.QueryRow("SELECT COUNT(*) FROM sessions").Scan(&n)
	if n != 1 {
		t.Errorf("nach Purge %d Sitzungen, erwartet 1", n)
	}
	if err := s.DeleteSession(ctx, s3); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionByToken(ctx, hash("tok3")); !errors.Is(err, ErrNotFound) {
		t.Errorf("abgemeldete Sitzung gültig: %v", err)
	}
	mkSession(t, s, u, "tok4")
	mkSession(t, s, u, "tok5")
	s.DeleteUserSessions(ctx, u.ID)
	s.db.QueryRow("SELECT COUNT(*) FROM sessions").Scan(&n)
	if n != 0 {
		t.Errorf("nach DeleteUserSessions %d Sitzungen", n)
	}
}

func TestLoginRateLimit(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	policy := func(f int) int64 {
		if f < 3 {
			return 0
		}
		return int64(10 * (f - 2))
	}
	for i := 1; i <= 2; i++ {
		if b, err := s.LoginFailed(ctx, "user:anna", policy); err != nil || b != 0 {
			t.Fatalf("Versuch %d: %d %v", i, b, err)
		}
	}
	if b, _ := s.LoginBlockedFor(ctx, "user:anna", "ip:x"); b != 0 {
		t.Fatalf("zu früh gesperrt: %d", b)
	}
	b, _ := s.LoginFailed(ctx, "user:anna", policy)
	if b != 10 {
		t.Fatalf("Sperre nach 3 = %d", b)
	}
	if b, _ := s.LoginBlockedFor(ctx, "ip:x", "user:anna"); b < 9 || b > 10 {
		t.Errorf("LoginBlockedFor = %d", b)
	}
	if b, _ := s.LoginFailed(ctx, "user:anna", policy); b != 20 {
		t.Errorf("wachsende Sperre = %d", b)
	}
	// Alte Fehlversuche verfallen.
	exec(t, s, "UPDATE login_attempts SET last_failure = unixepoch() - 90000, blocked_until = 0")
	if b, _ := s.LoginFailed(ctx, "user:anna", policy); b != 0 {
		t.Errorf("nach 25 h noch gezählt: %d", b)
	}
	s.LoginSucceeded(ctx, "user:anna")
	var n int
	s.db.QueryRow("SELECT COUNT(*) FROM login_attempts").Scan(&n)
	if n != 0 {
		t.Errorf("nach Erfolg %d Einträge", n)
	}
}

func mkPlan(t *testing.T, s *Store, sess Session) Plan {
	t.Helper()
	p := Plan{
		Action:       "pool.create",
		Params:       json.RawMessage(`{"name":"tank"}`),
		Summary:      json.RawMessage(`{"title":"Pool anlegen"}`),
		Commands:     json.RawMessage(`[{"program":"zpool","args":["create"],"timeoutMs":1000}]`),
		Fingerprints: json.RawMessage(`[]`),
		Locks:        []string{"pool:tank", "disk:/dev/disk/by-id/ata-A"},
		ConfirmText:  "tank",
		SessionID:    sess.ID,
		UserID:       sess.UserID,
	}
	if err := s.CreatePlan(context.Background(), &p, 600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPlans(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	u := mkUser(t, s, "anna", RoleAdmin)
	sess := mkSession(t, s, u, "tok")
	other := mkSession(t, s, u, "tok2")

	p := mkPlan(t, s, sess)
	if !ValidID(p.ID) || p.State != PlanReady || p.ExpiresAt-p.CreatedAt != 600 {
		t.Fatalf("Plan: %+v", p)
	}
	got, err := s.PlanByID(ctx, p.ID)
	if err != nil || string(got.Commands) != string(p.Commands) || len(got.Locks) != 2 {
		t.Fatalf("PlanByID: %+v %v", got, err)
	}
	if _, err := s.PlanByID(ctx, NewID()); !errors.Is(err, ErrNotFound) {
		t.Errorf("unbekannter Plan: %v", err)
	}

	// Falsche Sitzung.
	if _, err := s.ClaimPlan(ctx, p.ID, other.ID); !errors.Is(err, ErrPlanNotReady) {
		t.Errorf("fremde Sitzung: %v", err)
	}
	claimed, err := s.ClaimPlan(ctx, p.ID, sess.ID)
	if err != nil || claimed.State != PlanRunning || claimed.StartedAt == 0 {
		t.Fatalf("Claim: %+v %v", claimed, err)
	}
	// Nur einmal.
	if _, err := s.ClaimPlan(ctx, p.ID, sess.ID); !errors.Is(err, ErrPlanNotReady) {
		t.Errorf("zweiter Claim: %v", err)
	}
	job, _ := s.CreateJob(ctx, "pool.create", p.ID, u.ID)
	if err := s.SetPlanJob(ctx, p.ID, job.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishPlan(ctx, p.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishPlan(ctx, p.ID, false, "x"); err == nil {
		t.Error("FinishPlan auf beendetem Plan")
	}
	got, _ = s.PlanByID(ctx, p.ID)
	if got.State != PlanDone || got.JobID != job.ID || got.FinishedAt == 0 {
		t.Errorf("nach Ende: %+v", got)
	}

	// Abgelaufen.
	p2 := mkPlan(t, s, sess)
	exec(t, s, "UPDATE plans SET expires_at = unixepoch() WHERE id = ?", p2.ID)
	if _, err := s.ClaimPlan(ctx, p2.ID, sess.ID); !errors.Is(err, ErrPlanNotReady) {
		t.Errorf("abgelaufener Plan: %v", err)
	}

	// Abbrechen.
	p3 := mkPlan(t, s, sess)
	if err := s.CancelPlan(ctx, p3.ID, other.ID); !errors.Is(err, ErrPlanNotReady) {
		t.Errorf("Abbruch fremde Sitzung: %v", err)
	}
	if err := s.CancelPlan(ctx, p3.ID, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimPlan(ctx, p3.ID, sess.ID); !errors.Is(err, ErrPlanNotReady) {
		t.Errorf("abgebrochener Plan ausführbar: %v", err)
	}

	// Abgemeldet → Plan nicht mehr ausführbar.
	p4 := mkPlan(t, s, sess)
	s.DeleteSession(ctx, sess)
	if _, err := s.ClaimPlan(ctx, p4.ID, sess.ID); !errors.Is(err, ErrPlanNotReady) {
		t.Errorf("Plan nach Abmelden: %v", err)
	}

	// Ungültige Pläne.
	bad := Plan{Action: "x", ConfirmText: "x", SessionID: other.ID, UserID: u.ID,
		Params: json.RawMessage(`{`), Summary: json.RawMessage(`{}`), Commands: json.RawMessage(`[]`), Fingerprints: json.RawMessage(`[]`)}
	if err := s.CreatePlan(ctx, &bad, 60); err == nil {
		t.Error("ungültiges JSON angenommen")
	}
	if err := s.CreatePlan(ctx, &Plan{Action: "x"}, 60); err == nil {
		t.Error("unvollständiger Plan angenommen")
	}
}

func TestClaimPlanConcurrent(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	u := mkUser(t, s, "anna", RoleAdmin)
	sess := mkSession(t, s, u, "tok")
	p := mkPlan(t, s, sess)
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.ClaimPlan(ctx, p.ID, sess.ID)
			if err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			} else if !errors.Is(err, ErrPlanNotReady) {
				t.Errorf("Claim: %v", err)
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("%d gleichzeitige Claims erfolgreich, erwartet genau 1", wins)
	}
}

func TestFailInterrupted(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	u := mkUser(t, s, "anna", RoleAdmin)
	sess := mkSession(t, s, u, "tok")
	p := mkPlan(t, s, sess)
	s.ClaimPlan(ctx, p.ID, sess.ID)
	ready := mkPlan(t, s, sess)
	j, _ := s.CreateJob(ctx, "pool.create", p.ID, u.ID)
	s.StartJob(ctx, j.ID)

	ids, err := s.FailInterrupted(ctx)
	if err != nil || len(ids) != 1 || ids[0] != p.ID {
		t.Fatalf("FailInterrupted = %v %v", ids, err)
	}
	got, _ := s.PlanByID(ctx, p.ID)
	if got.State != PlanFailed || got.Error == "" {
		t.Errorf("Plan: %+v", got)
	}
	if got, _ := s.PlanByID(ctx, ready.ID); got.State != PlanReady {
		t.Errorf("bereiter Plan verändert: %s", got.State)
	}
	gj, _ := s.JobByID(ctx, j.ID)
	if gj.State != JobFailed || gj.Error == "" {
		t.Errorf("Auftrag: %+v", gj)
	}
}

func TestJobs(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	j, err := s.CreateJob(ctx, "pool.create", "", 0)
	if err != nil || j.State != JobQueued || !ValidID(j.ID) {
		t.Fatalf("CreateJob: %+v %v", j, err)
	}
	if _, err := s.CreateJob(ctx, "", "", 0); err == nil {
		t.Error("Auftrag ohne Art angenommen")
	}
	if err := s.JobProgress(ctx, j.ID, 0.5, "x"); err == nil {
		t.Error("Fortschritt vor Start angenommen")
	}
	if err := s.StartJob(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.StartJob(ctx, j.ID); err == nil {
		t.Error("doppelter Start")
	}
	s.JobProgress(ctx, j.ID, 7, "Pool wird angelegt")
	g, _ := s.JobByID(ctx, j.ID)
	if g.Progress != 1 || g.Message != "Pool wird angelegt" || g.StartedAt == 0 {
		t.Errorf("Fortschritt: %+v", g)
	}
	s.JobProgress(ctx, j.ID, 0.4, "halb")
	if err := s.FinishJob(ctx, j.ID, true, json.RawMessage(`{"pool":"tank"}`), ""); err != nil {
		t.Fatal(err)
	}
	g, _ = s.JobByID(ctx, j.ID)
	if g.State != JobDone || g.Progress != 1 || string(g.Result) != `{"pool":"tank"}` || g.FinishedAt == 0 {
		t.Errorf("fertig: %+v", g)
	}
	if err := s.FinishJob(ctx, j.ID, false, nil, "x"); err == nil {
		t.Error("zweites Ende angenommen")
	}

	j2, _ := s.CreateJob(ctx, "x", "", 0)
	s.StartJob(ctx, j2.ID)
	s.JobProgress(ctx, j2.ID, 0.3, "")
	if err := s.FinishJob(ctx, j2.ID, false, json.RawMessage(`{`), ""); err == nil {
		t.Error("ungültiges Ergebnis angenommen")
	}
	s.FinishJob(ctx, j2.ID, false, nil, "kaputt")
	g, _ = s.JobByID(ctx, j2.ID)
	if g.State != JobFailed || g.Progress != 0.3 || g.Error != "kaputt" || g.Result != nil {
		t.Errorf("fehlgeschlagen: %+v", g)
	}
	list, err := s.ListJobs(ctx, 0)
	if err != nil || len(list) != 2 {
		t.Errorf("ListJobs: %d %v", len(list), err)
	}
	if _, err := s.JobByID(ctx, NewID()); !errors.Is(err, ErrNotFound) {
		t.Errorf("unbekannter Auftrag: %v", err)
	}
}

func TestAuditChain(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	u := mkUser(t, s, "anna", RoleAdmin)
	if n, err := s.VerifyAudit(ctx); n != 0 || err != nil {
		t.Fatalf("leeres Log: %d %v", n, err)
	}
	e1, err := s.AppendAudit(ctx, AuditEntry{UserID: u.ID, UserName: "anna", IP: "192.0.2.1",
		Action: "pool.create", Event: "started", PlanID: "p1", Detail: json.RawMessage(`{"commands":[["zpool","create"]]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if e1.ID != 1 || e1.PrevHash != GenesisHash || len(e1.Hash) != 64 {
		t.Fatalf("Eintrag 1: %+v", e1)
	}
	e2, _ := s.AppendAudit(ctx, AuditEntry{UserName: "system", Action: "orad", Event: "start"})
	if e2.PrevHash != e1.Hash || string(e2.Detail) != "{}" {
		t.Fatalf("Eintrag 2: %+v", e2)
	}
	if n, err := s.VerifyAudit(ctx); n != 2 || err != nil {
		t.Fatalf("Prüfung: %d %v", n, err)
	}
	list, _ := s.AuditList(ctx, 0, 10)
	if len(list) != 2 || list[0].ID != 2 || list[1].UserID != u.ID {
		t.Fatalf("AuditList: %+v", list)
	}
	if list, _ := s.AuditList(ctx, 2, 10); len(list) != 1 || list[0].ID != 1 {
		t.Errorf("Blättern: %+v", list)
	}

	// Nur anhängend.
	if _, err := s.db.Exec("UPDATE audit_log SET ip = 'x' WHERE id = 1"); err == nil || !strings.Contains(err.Error(), "nur anhängend") {
		t.Errorf("UPDATE erlaubt: %v", err)
	}
	if _, err := s.db.Exec("DELETE FROM audit_log WHERE id = 1"); err == nil {
		t.Error("DELETE erlaubt")
	}

	// Fehlerhafte Einträge.
	if _, err := s.AppendAudit(ctx, AuditEntry{Action: "x"}); err == nil {
		t.Error("Eintrag ohne Ereignis angenommen")
	}
	if _, err := s.AppendAudit(ctx, AuditEntry{Action: "x", Event: "y", Detail: json.RawMessage(`{`)}); err == nil {
		t.Error("ungültiges JSON angenommen")
	}
	big := json.RawMessage(`"` + strings.Repeat("a", MaxAuditDetail) + `"`)
	if _, err := s.AppendAudit(ctx, AuditEntry{Action: "x", Event: "y", Detail: big}); err == nil {
		t.Error("übergroßer Eintrag angenommen")
	}
}

func TestAuditTamperDetected(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, sql string }{
		{"verändert", "UPDATE audit_log SET detail = '{\"commands\":[]}' WHERE id = 2"},
		{"gelöscht", "DELETE FROM audit_log WHERE id = 2"},
		{"Hash ersetzt", "UPDATE audit_log SET user_name = 'mallory', hash = 'ab' WHERE id = 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(t)
			for i := 0; i < 3; i++ {
				if _, err := s.AppendAudit(ctx, AuditEntry{UserName: "anna", Action: "a", Event: "e",
					Detail: json.RawMessage(`{"commands":[["zpool"]]}`)}); err != nil {
					t.Fatal(err)
				}
			}
			// Angreifer mit Dateizugriff entfernt die Trigger.
			exec(t, s, "DROP TRIGGER audit_log_no_update")
			exec(t, s, "DROP TRIGGER audit_log_no_delete")
			exec(t, s, tc.sql)
			if _, err := s.VerifyAudit(ctx); !errors.Is(err, ErrAuditChain) {
				t.Errorf("Manipulation nicht erkannt: %v", err)
			}
		})
	}
}

func TestDisksSeen(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	ds := []SeenDisk{
		{Identity: "SER1", ByID: "/dev/disk/by-id/ata-A_SER1", Model: "A", SizeBytes: 4e12},
		{Identity: "SER2", ByID: "/dev/disk/by-id/ata-B_SER2", Model: "B", SizeBytes: 1 << 62},
		{Identity: ""},
	}
	n, err := s.MarkDisksSeen(ctx, ds)
	if err != nil || len(n) != 2 {
		t.Fatalf("erste Sichtung: %v %v", n, err)
	}
	ds = append(ds, SeenDisk{Identity: "SER3", ByID: "/dev/disk/by-id/ata-C_SER3"})
	n, _ = s.MarkDisksSeen(ctx, ds)
	if len(n) != 1 || n[0] != "SER3" {
		t.Errorf("neue Platten: %v", n)
	}
	all, err := s.SeenDisks(ctx)
	if err != nil || len(all) != 3 || all[1].SizeBytes != 1<<62 {
		t.Errorf("SeenDisks: %+v %v", all, err)
	}
}

func TestPurgePlans(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	u := mkUser(t, s, "anna", RoleAdmin)
	sess := mkSession(t, s, u, "tok")
	old := mkPlan(t, s, sess)
	running := mkPlan(t, s, sess)
	s.ClaimPlan(ctx, running.ID, sess.ID)
	exec(t, s, "UPDATE plans SET created_at = unixepoch() - 8*86400")
	fresh := mkPlan(t, s, sess)
	if err := s.Purge(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PlanByID(ctx, old.ID); !errors.Is(err, ErrNotFound) {
		t.Error("alter Plan nicht entfernt")
	}
	for _, id := range []string{running.ID, fresh.ID} {
		if _, err := s.PlanByID(ctx, id); err != nil {
			t.Errorf("Plan %s entfernt: %v", id, err)
		}
	}
}

func TestSetSettingsAtomic(t *testing.T) {
	s := newStore(t)
	// Unabhängig von der Reihenfolge muss der zweite Schreibvorgang scheitern.
	exec(t, s, `CREATE TRIGGER reject_second BEFORE INSERT ON settings
 WHEN NEW.key IN ('test.a','test.b') AND EXISTS (SELECT 1 FROM settings WHERE key IN ('test.a','test.b'))
 BEGIN SELECT RAISE(ABORT,'second write'); END`)
	values := map[string]string{"test.a": "first", "test.b": "second"}
	if err := s.SetSettings(t.Context(), values); err == nil {
		t.Fatal("Schreibfehler fehlt")
	}
	for key := range values {
		if _, ok, err := s.Setting(t.Context(), key); err != nil || ok {
			t.Fatalf("%s nach Rollback: vorhanden=%v, Fehler=%v", key, ok, err)
		}
	}
}
