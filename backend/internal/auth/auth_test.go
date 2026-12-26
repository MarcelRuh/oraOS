package auth

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/store"
)

func TestMain(m *testing.M) {
	// Schnelle Hashes für die Tests (die echten Parameter prüft TestHashRealParams).
	hashParams.memory, hashParams.time, hashParams.threads = 64, 1, 1
	os.Exit(m.Run())
}

var bg = context.Background()

type codeSink struct {
	mu    sync.Mutex
	codes []string
}

func (c *codeSink) fn(code string, _ time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.codes = append(c.codes, code)
}

func (c *codeSink) last() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.codes) == 0 {
		return ""
	}
	return c.codes[len(c.codes)-1]
}

func newManager(t *testing.T) (*Manager, *store.Store, *codeSink) {
	t.Helper()
	st, err := store.Open(bg, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sink := &codeSink{}
	m := New(st, nil, 2)
	m.OnSetupCode = sink.fn
	return m, st, sink
}

func addUser(t *testing.T, st *store.Store, name, pw, role string) store.User {
	t.Helper()
	h, err := HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(bg, name, h, role)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func authErr(t *testing.T, err error, code string) *Error {
	t.Helper()
	var ae *Error
	if !errors.As(err, &ae) {
		t.Fatalf("Fehler = %v (%T), erwartet *auth.Error %s", err, err, code)
	}
	if ae.Code != code {
		t.Fatalf("Code = %s (%s), erwartet %s", ae.Code, ae.Message, code)
	}
	return ae
}

var cl = Client{IP: "192.0.2.10", UserAgent: "test"}

// --- Passwörter ----------------------------------------------------------

func TestHashRealParams(t *testing.T) {
	old := hashParams
	hashParams.memory, hashParams.time, hashParams.threads = ArgonMemory, ArgonTime, ArgonThreads
	defer func() { hashParams = old }()

	h, err := HashPassword("richtig-gutes-passwort")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("Hash-Format: %s", h)
	}
	ok, rehash, err := VerifyPassword(h, "richtig-gutes-passwort")
	if !ok || rehash || err != nil {
		t.Fatalf("Verify = %v %v %v", ok, rehash, err)
	}
	if ok, _, _ := VerifyPassword(h, "richtig-gutes-passwortX"); ok {
		t.Fatal("falsches Passwort akzeptiert")
	}
}

func TestVerifyRehash(t *testing.T) {
	h, _ := HashPassword("geheimes-passwort") // schwache Testparameter
	old := hashParams
	hashParams.time = 2
	defer func() { hashParams = old }()
	ok, rehash, err := VerifyPassword(h, "geheimes-passwort")
	if !ok || !rehash || err != nil {
		t.Fatalf("Verify = %v %v %v, erwartet rehash", ok, rehash, err)
	}
}

func TestParsePHCRejects(t *testing.T) {
	good, _ := HashPassword("x")
	parts := strings.Split(good, "$")
	bad := []string{
		"",
		"plain",
		"$argon2i$v=19$m=64,t=1,p=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=16$m=64,t=1,p=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=4194304,t=1,p=1$" + parts[4] + "$" + parts[5], // 4 GiB
		"$argon2id$v=19$m=64,t=99,p=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=64,t=1,p=0$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=64,t=1,p=1,x=3$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=64,t=1,p=1$!!$" + parts[5],
		"$argon2id$v=19$m=64,t=1,p=1$" + parts[4] + "$AAAA",
		"$argon2id$v=19$m=64,t=1,p=1$" + parts[4] + "$" + parts[5] + "$",
	}
	for _, b := range bad {
		if _, _, err := VerifyPassword(b, "x"); !errors.Is(err, ErrBadHash) {
			t.Errorf("%q: err = %v, erwartet ErrBadHash", b, err)
		}
	}
}

func TestCheckPassword(t *testing.T) {
	for pw, ok := range map[string]bool{
		"kurz":                         false,
		"123456789":                    false,
		"1234567890":                   true,
		"äöüäöüäöüä":                   true, // 10 Zeichen, 20 Bytes
		"\xff\xfe1234567890":           false,
		strings.Repeat("a", 1024):      true,
		strings.Repeat("a", 1025):      false,
		"leerzeichen sind erlaubt ok!": true,
	} {
		if err := CheckPassword(pw); (err == nil) != ok {
			t.Errorf("CheckPassword(%.20q) = %v", pw, err)
		}
	}
}

func TestCheckUserName(t *testing.T) {
	for name, ok := range map[string]bool{
		"robin": true, "a": true, "anna-lena": true, "user_2": true,
		"": false, "Robin": false, "2fast": false, "-x": false, "root": false,
		"systemd-network": false, "_apt": false, "ab cd": false, "jörg": false,
		strings.Repeat("a", 32): true, strings.Repeat("a", 33): false,
	} {
		if err := CheckUserName(name); (err == nil) != ok {
			t.Errorf("CheckUserName(%q) = %v", name, err)
		}
	}
}

// --- Sperre -----------------------------------------------------------------

func TestLoginBlock(t *testing.T) {
	want := map[int]int64{0: 0, 4: 0, 5: 30, 6: 60, 7: 120, 8: 240, 9: 480, 10: 900, 50: 900, 1 << 20: 900}
	for f, w := range want {
		if got := LoginBlock(f); got != w {
			t.Errorf("LoginBlock(%d) = %d, erwartet %d", f, got, w)
		}
	}
}

// --- Anmeldung ----------------------------------------------------------

func TestLoginLogout(t *testing.T) {
	m, st, _ := newManager(t)
	addUser(t, st, "robin", "sehr-geheimes-pw", store.RoleAdmin)

	l, err := m.Login(bg, "  Robin ", "sehr-geheimes-pw", false, cl)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Token) != 43 || l.Session.CSRFToken == "" || l.Session.CSRFToken == l.Token {
		t.Fatalf("Token/CSRF: %q %q", l.Token, l.Session.CSRFToken)
	}
	if l.MaxAge != 0 || l.Session.IdleSecs != int64(IdleTTL/time.Second) {
		t.Fatalf("ohne remember: MaxAge=%v idle=%d", l.MaxAge, l.Session.IdleSecs)
	}
	if got := l.Session.ExpiresAt - l.Session.CreatedAt; got != int64(MaxTTL/time.Second) {
		t.Fatalf("Höchstdauer = %d", got)
	}

	sess, err := m.Authenticate(bg, l.Token)
	if err != nil || sess.User.Name != "robin" || !sess.User.IsAdmin() {
		t.Fatalf("Authenticate = %+v, %v", sess, err)
	}
	if err := m.Logout(bg, sess); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Authenticate(bg, l.Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("nach Logout: %v", err)
	}
}

func TestLoginRemember(t *testing.T) {
	m, st, _ := newManager(t)
	addUser(t, st, "anna", "sehr-geheimes-pw", store.RoleUser)
	l, err := m.Login(bg, "anna", "sehr-geheimes-pw", true, cl)
	if err != nil {
		t.Fatal(err)
	}
	if l.MaxAge != RememberTTL || l.Session.IdleSecs != int64(RememberTTL/time.Second) {
		t.Fatalf("remember: MaxAge=%v idle=%d", l.MaxAge, l.Session.IdleSecs)
	}
}

func TestAuthenticateBadTokens(t *testing.T) {
	m, _, _ := newManager(t)
	for _, tok := range []string{"", "x", strings.Repeat("A", 43), strings.Repeat("A", 44), strings.Repeat("!", 43)} {
		if _, err := m.Authenticate(bg, tok); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%q: %v", tok, err)
		}
	}
	if _, ok := TokenHash(strings.Repeat("_", 43)); !ok {
		t.Error("gültiges base64url abgelehnt")
	}
}

func TestLoginWrongAndUnknownSameError(t *testing.T) {
	m, st, _ := newManager(t)
	addUser(t, st, "robin", "sehr-geheimes-pw", store.RoleAdmin)
	_, e1 := m.Login(bg, "robin", "falsch-falsch", false, cl)
	_, e2 := m.Login(bg, "gibtsnicht", "falsch-falsch", false, Client{IP: "192.0.2.11"})
	a1, a2 := authErr(t, e1, CodeLoginFailed), authErr(t, e2, CodeLoginFailed)
	if a1.Message != a2.Message || a1.Status != http.StatusUnauthorized {
		t.Fatalf("Meldungen unterscheiden sich: %q / %q", a1.Message, a2.Message)
	}
}

func TestLoginDisabled(t *testing.T) {
	m, st, _ := newManager(t)
	u := addUser(t, st, "anna", "sehr-geheimes-pw", store.RoleUser)
	if err := st.SetUserDisabled(bg, u.ID, true); err != nil {
		t.Fatal(err)
	}
	_, err := m.Login(bg, "anna", "sehr-geheimes-pw", false, cl)
	authErr(t, err, CodeLoginFailed)
}

func TestLoginRateLimitPerUser(t *testing.T) {
	m, st, _ := newManager(t)
	addUser(t, st, "robin", "sehr-geheimes-pw", store.RoleAdmin)
	// 5 Fehlversuche von verschiedenen IPs: Sperre gilt für den Namen.
	for i := 0; i < 5; i++ {
		_, err := m.Login(bg, "robin", "falsch-falsch", false, Client{IP: "198.51.100." + string(rune('1'+i))})
		if i < 4 {
			authErr(t, err, CodeLoginFailed)
		} else {
			ae := authErr(t, err, CodeRateLimited)
			if ae.RetryAfter != 30 || ae.Status != http.StatusTooManyRequests {
				t.Fatalf("5. Fehlversuch: %+v", ae)
			}
		}
	}
	// Auch das richtige Passwort wird jetzt abgewiesen (vor dem Hashen).
	_, err := m.Login(bg, "ROBIN", "sehr-geheimes-pw", false, Client{IP: "203.0.113.1"})
	authErr(t, err, CodeRateLimited)
	// Ein anderer Name von einer anderen IP ist nicht betroffen.
	addUser(t, st, "anna", "sehr-geheimes-pw", store.RoleUser)
	if _, err := m.Login(bg, "anna", "sehr-geheimes-pw", false, Client{IP: "203.0.113.2"}); err != nil {
		t.Fatal(err)
	}
}

func TestLoginRateLimitPerIP(t *testing.T) {
	m, st, _ := newManager(t)
	addUser(t, st, "robin", "sehr-geheimes-pw", store.RoleAdmin)
	for i := 0; i < 5; i++ {
		_, _ = m.Login(bg, "name"+string(rune('a'+i)), "falsch-falsch", false, cl)
	}
	_, err := m.Login(bg, "robin", "sehr-geheimes-pw", false, cl)
	authErr(t, err, CodeRateLimited)
}

func TestLoginSuccessResetsCounter(t *testing.T) {
	m, st, _ := newManager(t)
	addUser(t, st, "robin", "sehr-geheimes-pw", store.RoleAdmin)
	for round := 0; round < 3; round++ {
		for i := 0; i < 4; i++ {
			_, err := m.Login(bg, "robin", "falsch-falsch", false, cl)
			authErr(t, err, CodeLoginFailed)
		}
		if _, err := m.Login(bg, "robin", "sehr-geheimes-pw", false, cl); err != nil {
			t.Fatalf("Runde %d: %v", round, err)
		}
	}
}

func TestLoginRehash(t *testing.T) {
	m, st, _ := newManager(t)
	u := addUser(t, st, "robin", "sehr-geheimes-pw", store.RoleAdmin) // t=1
	old := hashParams
	hashParams.time = 2
	defer func() { hashParams = old }()
	if _, err := m.Login(bg, "robin", "sehr-geheimes-pw", false, cl); err != nil {
		t.Fatal(err)
	}
	u2, _ := st.UserByID(bg, u.ID)
	if u2.PasswordHash == u.PasswordHash || !strings.Contains(u2.PasswordHash, ",t=2,") {
		t.Fatalf("Hash nicht erneuert: %s", u2.PasswordHash)
	}
}

func TestLoginTooLongPassword(t *testing.T) {
	m, st, _ := newManager(t)
	addUser(t, st, "robin", "sehr-geheimes-pw", store.RoleAdmin)
	_, err := m.Login(bg, "robin", strings.Repeat("x", MaxPasswordBytes+1), false, cl)
	authErr(t, err, CodeLoginFailed)
}

func TestHashSlotsBusy(t *testing.T) {
	m, _, _ := newManager(t)
	m.slots = make(chan struct{}, 1)
	m.slots <- struct{}{} // belegt
	ctx, cancel := context.WithTimeout(bg, 50*time.Millisecond)
	defer cancel()
	_, err := m.Login(ctx, "wer", "irgendwas-langes", false, cl)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}

// --- Einrichtung --------------------------------------------------------

func TestSetupCodeFormat(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		c, err := NewSetupCode()
		if err != nil {
			t.Fatal(err)
		}
		if len(c) != 9 || c[4] != '-' {
			t.Fatalf("Format: %q", c)
		}
		for _, r := range strings.ReplaceAll(c, "-", "") {
			if !strings.ContainsRune(SetupAlphabet, r) {
				t.Fatalf("Zeichen %q nicht im Alphabet", r)
			}
		}
		seen[c] = true
	}
	if len(seen) < 199 {
		t.Fatalf("zu viele Wiederholungen: %d", len(seen))
	}
	if got := NormalizeSetupCode(" abcd-ef gh\t"); got != "ABCDEFGH" {
		t.Fatalf("Normalize = %q", got)
	}
	if got := NormalizeSetupCode(strings.Repeat("a", 500)); len(got) != 64 {
		t.Fatalf("Normalize kürzt nicht: %d", len(got))
	}
}

func TestSetupFlow(t *testing.T) {
	m, st, sink := newManager(t)
	if err := m.EnsureSetupCode(bg, true); err != nil {
		t.Fatal(err)
	}
	code := sink.last()
	if code == "" {
		t.Fatal("kein Code angezeigt")
	}
	// Ohne force: gültiger Code bleibt.
	if err := m.EnsureSetupCode(bg, false); err != nil || sink.last() != code {
		t.Fatalf("Code ohne Not erneuert: %v", err)
	}

	// Ungültige Eingaben werden vor der Code-Prüfung abgewiesen (kein Fehlversuch).
	_, err := m.Setup(bg, code, "root", "sehr-geheimes-pw", cl)
	authErr(t, err, CodeInvalidName)
	_, err = m.Setup(bg, code, "robin", "kurz", cl)
	authErr(t, err, CodeInvalidPassword)

	_, err = m.Setup(bg, "AAAA-AAAA", "robin", "sehr-geheimes-pw", cl)
	authErr(t, err, CodeSetupCodeInvalid)

	l, err := m.Setup(bg, strings.ToLower(code), "Robin", "sehr-geheimes-pw", cl)
	if err != nil {
		t.Fatal(err)
	}
	if l.Session.User.Name != "robin" || !l.Session.User.IsAdmin() {
		t.Fatalf("Admin: %+v", l.Session.User)
	}
	if sink.last() != "" {
		t.Fatal("Code nach Einrichtung nicht entfernt")
	}
	if need, _ := m.NeedsSetup(bg); need {
		t.Fatal("NeedsSetup nach Einrichtung")
	}
	_, err = m.Setup(bg, code, "zweiter", "sehr-geheimes-pw", cl)
	authErr(t, err, CodeSetupDone)

	// Audit-Eintrag
	entries, err := st.AuditList(bg, 0, 10)
	if err != nil || len(entries) != 1 || entries[0].Action != "auth.setup" || entries[0].UserName != "robin" {
		t.Fatalf("Audit: %+v %v", entries, err)
	}
	// Mit Admin: EnsureSetupCode räumt auf und erzeugt nichts.
	n := len(sink.codes)
	if err := m.EnsureSetupCode(bg, false); err != nil || len(sink.codes) != n {
		t.Fatalf("EnsureSetupCode mit Admin: %v", err)
	}
	if valid, _ := st.SetupCodeValid(bg); valid {
		t.Fatal("Code nach Einrichtung noch gültig")
	}
}

func TestSetupCodeRetired(t *testing.T) {
	m, st, sink := newManager(t)
	if err := m.EnsureSetupCode(bg, true); err != nil {
		t.Fatal(err)
	}
	first := sink.last()
	var last error
	// Je Versuch eine andere IP, damit die IP-Sperre nicht vorher greift.
	for i := 0; i < store.SetupMaxFailures; i++ {
		_, last = m.Setup(bg, "WRONG-CODE", "robin", "sehr-geheimes-pw", Client{IP: "198.51.100." + string(rune('a'+i))})
	}
	authErr(t, last, CodeSetupCodeExpired)
	if sink.last() == first || sink.last() == "" {
		t.Fatal("kein neuer Code nach dem Verwerfen")
	}
	if valid, _ := st.SetupCodeValid(bg); !valid {
		t.Fatal("neuer Code ungültig")
	}
	if _, err := m.Setup(bg, sink.last(), "robin", "sehr-geheimes-pw", cl); err != nil {
		t.Fatalf("mit neuem Code: %v", err)
	}
}

func TestSetupRateLimitIP(t *testing.T) {
	m, _, sink := newManager(t)
	_ = m.EnsureSetupCode(bg, true)
	for i := 0; i < 4; i++ {
		_, err := m.Setup(bg, "WRONG-CODE", "robin", "sehr-geheimes-pw", cl)
		authErr(t, err, CodeSetupCodeInvalid)
	}
	_, err := m.Setup(bg, "WRONG-CODE", "robin", "sehr-geheimes-pw", cl)
	authErr(t, err, CodeRateLimited)
	_, err = m.Setup(bg, sink.last(), "robin", "sehr-geheimes-pw", cl)
	authErr(t, err, CodeRateLimited)
}

func TestSetupNoCode(t *testing.T) {
	m, _, sink := newManager(t)
	_, err := m.Setup(bg, "ABCD-EFGH", "robin", "sehr-geheimes-pw", cl)
	authErr(t, err, CodeSetupCodeExpired)
	if sink.last() == "" {
		t.Fatal("kein neuer Code erzeugt")
	}
}

func TestSetupConcurrent(t *testing.T) {
	m, st, sink := newManager(t)
	_ = m.EnsureSetupCode(bg, true)
	code := sink.last()
	var wg sync.WaitGroup
	var mu sync.Mutex
	okCount := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := m.Setup(bg, code, "admin"+string(rune('a'+i)), "sehr-geheimes-pw", Client{IP: "192.0.2." + string(rune('a'+i))})
			if err == nil {
				mu.Lock()
				okCount++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if okCount != 1 {
		t.Fatalf("%d Admins angelegt, erwartet 1", okCount)
	}
	if has, _ := st.HasAdmin(bg); !has {
		t.Fatal("kein Admin")
	}
}

func TestCodeFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "setup-code")
	f := CodeFile(p)
	exp := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := f("ABCD-EFGH", exp); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil || string(b) != "ABCD-EFGH\n2026-01-02T03:04:05Z\n" {
		t.Fatalf("Inhalt %q, %v", b, err)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("Rechte %v", fi.Mode().Perm())
	}
	if err := f("", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Datei nicht gelöscht")
	}
	if err := f("", time.Time{}); err != nil {
		t.Fatalf("zweites Löschen: %v", err)
	}
}

func TestRunSetupCodeRegenerates(t *testing.T) {
	m, st, sink := newManager(t)
	_ = m.EnsureSetupCode(bg, true)
	first := sink.last()
	if err := st.ClearSetupCode(bg); err != nil { // „abgelaufen“
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	go func() { m.RunSetupCode(ctx, 5*time.Millisecond); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for sink.last() == first && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if sink.last() == first {
		t.Fatal("kein neuer Code")
	}
}

func TestLateLogoutKeepsNewSession(t *testing.T) {
	m, st, _ := newManager(t)
	addUser(t, st, "robin", "sehr-geheimes-pw", store.RoleAdmin)
	login := func() *Login {
		l, err := m.Login(bg, "robin", "sehr-geheimes-pw", false, cl)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	old := login()
	if err := m.Logout(bg, old.Session); err != nil {
		t.Fatal(err)
	}
	current := login()
	if err := m.Logout(bg, old.Session); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
	if _, err := m.Authenticate(bg, current.Token); err != nil {
		t.Fatalf("verspätete Abmeldung hat neue Sitzung beendet: %v", err)
	}
}
