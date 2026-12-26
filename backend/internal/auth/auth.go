package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"oraos/internal/store"
)

// Fehlercodes (stabil, gehen unverändert über die API).
const (
	CodeUnauthorized     = "unauthorized"
	CodeLoginFailed      = "login_failed"
	CodeRateLimited      = "rate_limited"
	CodeInvalidName      = "invalid_name"
	CodeInvalidPassword  = "invalid_password"
	CodeSetupDone        = "setup_done"
	CodeSetupCodeInvalid = "setup_code_invalid"
	CodeSetupCodeExpired = "setup_code_expired"
	CodeBusy             = "busy"
	CodeInternal         = "internal"
)

// Error ist ein Fehler mit Code, Meldung für Menschen und HTTP-Status.
// RetryAfter (Sekunden) ist bei rate_limited gesetzt. Err nur fürs Log.
type Error struct {
	Code       string
	Message    string
	Status     int
	RetryAfter int64
	Err        error
}

func (e *Error) Error() string { return e.Message }

func (e *Error) Unwrap() error { return e.Err }

func errInternal(cause error) *Error {
	return &Error{Code: CodeInternal, Status: http.StatusInternalServerError,
		Message: "Interner Fehler. Details stehen im Systemprotokoll.", Err: cause}
}

// ErrUnauthorized: keine oder keine gültige Sitzung.
var ErrUnauthorized = &Error{Code: CodeUnauthorized, Status: http.StatusUnauthorized,
	Message: "Bitte melde dich an."}

func errRateLimited(secs int64, prefix string) *Error {
	wait := "einen Moment"
	switch {
	case secs >= 120:
		wait = fmt.Sprintf("%d Minuten", (secs+59)/60)
	case secs > 1:
		wait = fmt.Sprintf("%d Sekunden", secs)
	}
	return &Error{Code: CodeRateLimited, Status: http.StatusTooManyRequests, RetryAfter: secs,
		Message: prefix + "Zu viele Fehlversuche – bitte " + wait + " warten."}
}

// Sitzungsdauer (Regel 7).
const (
	IdleTTL      = 12 * time.Hour      // Ablauf bei Inaktivität
	MaxTTL       = 7 * 24 * time.Hour  // Höchstdauer ohne „angemeldet bleiben“
	RememberTTL  = 30 * 24 * time.Hour // „angemeldet bleiben“
	SetupCodeTTL = 60 * time.Minute
)

// hashWait: so lange wartet eine Anmeldung höchstens auf einen freien
// Hash-Platz (Argon2id braucht je 64 MiB).
const hashWait = 15 * time.Second

// LoginBlock ist die Sperr-Regel: ab 5 Fehlversuchen wachsende Wartezeit
// (30 s, 60 s, 2 min, …) bis höchstens 15 Minuten.
func LoginBlock(failures int) int64 {
	if failures < 5 {
		return 0
	}
	if n := failures - 5; n < 5 {
		return 30 << n
	}
	return 900
}

// Manager meldet an und ab und verwaltet den Einrichtungs-Code.
type Manager struct {
	Store *store.Store
	Log   *slog.Logger
	// OnSetupCode zeigt einen neuen Einrichtungs-Code an (Journal, Bildschirm).
	// code == "" heißt: Es gibt keinen mehr (Einrichtung abgeschlossen).
	OnSetupCode func(code string, expires time.Time)
	// Now ist austauschbar für Tests.
	Now func() time.Time

	slots     chan struct{}
	dummyOnce sync.Once
	dummy     string
	setupMu   sync.Mutex
}

// New baut den Manager. hashSlots = gleichzeitige Argon2id-Berechnungen (≥ 1).
func New(st *store.Store, log *slog.Logger, hashSlots int) *Manager {
	if hashSlots < 1 {
		hashSlots = 1
	}
	return &Manager{Store: st, Log: log, slots: make(chan struct{}, hashSlots)}
}

func (m *Manager) log() *slog.Logger {
	if m.Log == nil {
		return slog.Default()
	}
	return m.Log
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// withSlot begrenzt die gleichzeitigen Argon2id-Berechnungen.
func (m *Manager) withSlot(ctx context.Context, fn func()) error {
	t := time.NewTimer(hashWait)
	defer t.Stop()
	select {
	case m.slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return &Error{Code: CodeBusy, Status: http.StatusServiceUnavailable,
			Message: "Gerade melden sich sehr viele an. Bitte gleich noch einmal versuchen."}
	}
	defer func() { <-m.slots }()
	fn()
	return nil
}

// hashPassword rechnet unter einem Hash-Platz.
func (m *Manager) hashPassword(ctx context.Context, pw string) (string, error) {
	var h string
	var err error
	if serr := m.withSlot(ctx, func() { h, err = HashPassword(pw) }); serr != nil {
		return "", serr
	}
	return h, err
}

// dummyHash: Für unbekannte Namen wird trotzdem gerechnet, damit die
// Antwortzeit nicht verrät, ob es das Konto gibt.
func (m *Manager) dummyHash() string {
	m.dummyOnce.Do(func() {
		h, err := HashPassword("oraos-dummy-password")
		if err != nil {
			panic("auth: Dummy-Hash: " + err.Error())
		}
		m.dummy = h
	})
	return m.dummy
}

// Login ist eine erfolgreiche Anmeldung.
type Login struct {
	Token   string        // Wert für das Sitzungs-Cookie (nur dort!)
	Session store.Session // inkl. CSRF-Token und Konto
	// MaxAge > 0: dauerhaftes Cookie („angemeldet bleiben“), sonst Sitzungs-Cookie.
	MaxAge time.Duration
}

// Client beschreibt, woher eine Anfrage kommt.
type Client struct {
	IP        string
	UserAgent string
}

func normName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

func rateKeys(ip, name string) []string {
	keys := []string{"ip:" + ip}
	if name != "" {
		keys = append(keys, "user:"+name)
	}
	return keys
}

// blocked prüft die Sperre für alle Schlüssel.
func (m *Manager) blocked(ctx context.Context, prefix string, keys ...string) error {
	left, err := m.Store.LoginBlockedFor(ctx, keys...)
	if err != nil {
		return errInternal(err)
	}
	if left > 0 {
		return errRateLimited(left, prefix)
	}
	return nil
}

// failed zählt einen Fehlversuch und liefert die längste neue Sperre.
func (m *Manager) failed(ctx context.Context, keys ...string) (int64, error) {
	var longest int64
	for _, k := range keys {
		b, err := m.Store.LoginFailed(ctx, k, LoginBlock)
		if err != nil {
			return 0, err
		}
		longest = max(longest, b)
	}
	return longest, nil
}

// Login meldet mit Name und Passwort an.
func (m *Manager) Login(ctx context.Context, name, password string, remember bool, c Client) (*Login, error) {
	name = normName(name)
	keys := rateKeys(c.IP, name)
	if err := m.blocked(ctx, "", keys...); err != nil {
		return nil, err
	}

	var u store.User
	ok := false
	if len(password) <= MaxPasswordBytes && name != "" {
		var err error
		u, err = m.Store.UserByName(ctx, name)
		switch {
		case errors.Is(err, store.ErrNotFound):
			err = m.withSlot(ctx, func() { _, _, _ = VerifyPassword(m.dummyHash(), password) })
		case err != nil:
			return nil, errInternal(err)
		default:
			var rehash bool
			var verr error
			err = m.withSlot(ctx, func() { ok, rehash, verr = VerifyPassword(u.PasswordHash, password) })
			if verr != nil {
				m.log().Error("Passwort-Hash unlesbar", "user", u.Name, "err", verr)
				ok = false
			}
			if err == nil && ok && u.Disabled {
				ok = false
			}
			if err == nil && ok && rehash {
				u.PasswordHash = m.rehash(ctx, u.ID, u.PasswordHash, password)
			}
		}
		if err != nil {
			return nil, err
		}
	}

	if !ok {
		block, err := m.failed(ctx, keys...)
		if err != nil {
			return nil, errInternal(err)
		}
		m.log().Warn("Anmeldung fehlgeschlagen", "name", name, "ip", c.IP, "blockSecs", block)
		if block > 0 {
			return nil, errRateLimited(block, "Name oder Passwort falsch. ")
		}
		return nil, &Error{Code: CodeLoginFailed, Status: http.StatusUnauthorized, Message: "Name oder Passwort falsch."}
	}

	for _, k := range keys {
		if err := m.Store.LoginSucceeded(ctx, k); err != nil {
			return nil, errInternal(err)
		}
	}
	l, err := m.newSession(ctx, u, remember, c)
	if err != nil {
		return nil, err
	}
	m.log().Info("Angemeldet", "user", u.Name, "ip", c.IP, "remember", remember)
	return l, nil
}

func (m *Manager) rehash(ctx context.Context, userID int64, old, pw string) string {
	h, err := m.hashPassword(ctx, pw)
	if err == nil {
		err = m.Store.RehashPassword(ctx, userID, old, h)
	}
	if err != nil {
		m.log().Warn("Passwort-Hash nicht erneuert", "userId", userID, "err", err)
		return old
	}
	return h
}

func randomToken() (string, []byte, error) {
	b := make([]byte, 32) // 256 Bit
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	return base64.RawURLEncoding.EncodeToString(b), b, nil
}

// TokenHash ist der Wert, der in der Datenbank steht (SHA-256 der Rohbytes).
// ok=false bei einem Token, das gar nicht das richtige Format hat.
func TokenHash(token string) ([]byte, bool) {
	if len(token) != 43 {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return nil, false
	}
	h := sha256.Sum256(raw)
	return h[:], true
}

// RandomToken liefert ein neues Zufallstoken (256 Bit, base64url) –
// z. B. für das Vor-Login-CSRF-Cookie.
func RandomToken() (string, error) {
	t, _, err := randomToken()
	return t, err
}

// ConfirmPassword schützt das Ändern von Passwort und Passkeys auch bei offener Sitzung.
func (m *Manager) ConfirmPassword(ctx context.Context, u store.User, pw string, c Client) error {
	keys := rateKeys(c.IP, u.Name)
	if err := m.blocked(ctx, "", keys...); err != nil {
		return err
	}
	var ok bool
	if !u.Disabled && len(pw) <= MaxPasswordBytes {
		if err := m.withSlot(ctx, func() { ok, _, _ = VerifyPassword(u.PasswordHash, pw) }); err != nil {
			return err
		}
	}
	if !ok {
		if _, err := m.failed(ctx, keys...); err != nil {
			return errInternal(err)
		}
		return &Error{Code: "wrong_password", Status: http.StatusForbidden, Message: "Das aktuelle Passwort ist falsch."}
	}
	for _, k := range keys {
		if err := m.Store.LoginSucceeded(ctx, k); err != nil {
			return errInternal(err)
		}
	}
	return nil
}

// LoginPasskey wird erst nach der WebAuthn-Prüfung aufgerufen.
func (m *Manager) LoginPasskey(ctx context.Context, u store.User, remember bool, c Client, use store.PasskeyUse) (*Login, error) {
	if u.Disabled {
		return nil, ErrUnauthorized
	}
	l, err := m.newSession(ctx, u, remember, c, use)
	if err == nil {
		m.log().Info("Mit Passkey angemeldet", "user", u.Name, "ip", c.IP, "remember", remember)
	}
	return l, err
}

func (m *Manager) newSession(ctx context.Context, u store.User, remember bool, c Client, use ...store.PasskeyUse) (*Login, error) {
	token, raw, err := randomToken()
	if err != nil {
		return nil, errInternal(err)
	}
	csrf, _, err := randomToken()
	if err != nil {
		return nil, errInternal(err)
	}
	idle, maxAge, cookieAge := IdleTTL, MaxTTL, time.Duration(0)
	if remember {
		idle, maxAge, cookieAge = RememberTTL, RememberTTL, RememberTTL
	}
	h := sha256.Sum256(raw)
	sess, err := m.Store.CreateSession(ctx, h[:], u, csrf, c.IP, c.UserAgent,
		int64(idle/time.Second), int64(maxAge/time.Second), use...)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, errInternal(err)
	}
	return &Login{Token: token, Session: sess, MaxAge: cookieAge}, nil
}

// Authenticate liefert die Sitzung zu einem Cookie-Wert.
func (m *Manager) Authenticate(ctx context.Context, token string) (store.Session, error) {
	return m.authenticate(ctx, token, true)
}

// CheckSession prüft eine bestehende Verbindung ohne Benutzeraktivität.
func (m *Manager) CheckSession(ctx context.Context, token string) (store.Session, error) {
	return m.authenticate(ctx, token, false)
}

func (m *Manager) authenticate(ctx context.Context, token string, touch bool) (store.Session, error) {
	h, ok := TokenHash(token)
	if !ok {
		return store.Session{}, ErrUnauthorized
	}
	lookup := m.Store.LookupSession
	if touch {
		lookup = m.Store.SessionByToken
	}
	sess, err := lookup(ctx, h)
	if errors.Is(err, store.ErrNotFound) {
		return store.Session{}, ErrUnauthorized
	}
	if err != nil {
		return store.Session{}, errInternal(err)
	}
	return sess, nil
}

// Logout beendet eine Sitzung serverseitig.
func (m *Manager) Logout(ctx context.Context, sess store.Session) error {
	if err := m.Store.DeleteSession(ctx, sess); errors.Is(err, store.ErrNotFound) {
		return ErrUnauthorized
	} else if err != nil {
		return errInternal(err)
	}
	m.log().Info("Abgemeldet", "user", sess.User.Name)
	return nil
}

// --- Einrichtung ---------------------------------------------------------

// NeedsSetup meldet, ob noch kein Admin existiert.
func (m *Manager) NeedsSetup(ctx context.Context) (bool, error) {
	has, err := m.Store.HasAdmin(ctx)
	return !has, err
}

// EnsureSetupCode sorgt dafür, dass genau dann ein gültiger Code existiert,
// wenn noch kein Admin da ist. force=true erzeugt immer einen neuen (beim
// Start: Der alte Code ist nur als Hash gespeichert und nicht mehr anzeigbar).
func (m *Manager) EnsureSetupCode(ctx context.Context, force bool) error {
	m.setupMu.Lock()
	defer m.setupMu.Unlock()
	need, err := m.NeedsSetup(ctx)
	if err != nil {
		return err
	}
	if !need {
		if err := m.Store.ClearSetupCode(ctx); err != nil {
			return err
		}
		if force && m.OnSetupCode != nil {
			m.OnSetupCode("", time.Time{})
		}
		return nil
	}
	if !force {
		valid, err := m.Store.SetupCodeValid(ctx)
		if err != nil || valid {
			return err
		}
	}
	return m.rotateLocked(ctx)
}

func (m *Manager) rotateLocked(ctx context.Context) error {
	code, err := NewSetupCode()
	if err != nil {
		return err
	}
	if err := m.Store.SetSetupCode(ctx, NormalizeSetupCode(code), int64(SetupCodeTTL/time.Second)); err != nil {
		return err
	}
	exp := m.now().Add(SetupCodeTTL)
	if m.OnSetupCode != nil {
		m.OnSetupCode(code, exp)
	}
	return nil
}

// Setup legt mit dem Einrichtungs-Code den ersten Admin an und meldet ihn an.
func (m *Manager) Setup(ctx context.Context, code, name, password string, c Client) (*Login, error) {
	need, err := m.NeedsSetup(ctx)
	if err != nil {
		return nil, errInternal(err)
	}
	if !need {
		return nil, &Error{Code: CodeSetupDone, Status: http.StatusConflict,
			Message: "Die Einrichtung ist bereits abgeschlossen. Bitte anmelden."}
	}
	keys := rateKeys(c.IP, "")
	if err := m.blocked(ctx, "", keys...); err != nil {
		return nil, err
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if err := CheckUserName(name); err != nil {
		return nil, &Error{Code: CodeInvalidName, Status: http.StatusBadRequest, Message: err.Error()}
	}
	if err := CheckPassword(password); err != nil {
		return nil, &Error{Code: CodeInvalidPassword, Status: http.StatusBadRequest, Message: err.Error()}
	}
	hash, err := m.hashPassword(ctx, password)
	if err != nil {
		var ae *Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, errInternal(err)
	}

	u, retired, err := m.Store.CreateFirstAdmin(ctx, NormalizeSetupCode(code), name, hash)
	switch {
	case err == nil:
	case errors.Is(err, store.ErrSetupDone):
		return nil, &Error{Code: CodeSetupDone, Status: http.StatusConflict,
			Message: "Die Einrichtung ist bereits abgeschlossen. Bitte anmelden."}
	case errors.Is(err, store.ErrSetupNoCode):
		m.rotate(ctx)
		return nil, &Error{Code: CodeSetupCodeExpired, Status: http.StatusForbidden,
			Message: "Der Einrichtungs-Code ist abgelaufen. Auf dem Bildschirm des Servers steht jetzt ein neuer."}
	case errors.Is(err, store.ErrSetupCode):
		block, ferr := m.failed(ctx, keys...)
		if ferr != nil {
			return nil, errInternal(ferr)
		}
		m.log().Warn("Falscher Einrichtungs-Code", "ip", c.IP, "retired", retired)
		if retired {
			m.rotate(ctx)
			return nil, &Error{Code: CodeSetupCodeExpired, Status: http.StatusForbidden,
				Message: "Zu viele falsche Eingaben – der Code wurde verworfen. Auf dem Bildschirm des Servers steht jetzt ein neuer."}
		}
		if block > 0 {
			return nil, errRateLimited(block, "Der Einrichtungs-Code stimmt nicht. ")
		}
		return nil, &Error{Code: CodeSetupCodeInvalid, Status: http.StatusForbidden,
			Message: "Der Einrichtungs-Code stimmt nicht. Er steht auf dem Bildschirm des Servers und im Systemprotokoll."}
	default:
		if errors.Is(err, store.ErrExists) {
			return nil, &Error{Code: CodeInvalidName, Status: http.StatusConflict, Message: "Diesen Namen gibt es schon."}
		}
		return nil, errInternal(err)
	}

	for _, k := range keys {
		if err := m.Store.LoginSucceeded(ctx, k); err != nil {
			m.log().Warn("Sperrzähler nicht zurückgesetzt", "key", k, "err", err)
		}
	}
	detail, _ := json.Marshal(map[string]string{"name": u.Name})
	if _, err := m.Store.AppendAudit(ctx, store.AuditEntry{UserID: u.ID, UserName: u.Name, IP: c.IP,
		Action: "auth.setup", Event: "admin_created", Detail: detail}); err != nil {
		m.log().Error("Audit-Eintrag fehlgeschlagen", "action", "auth.setup", "err", err)
	}
	if m.OnSetupCode != nil {
		m.OnSetupCode("", time.Time{})
	}
	m.log().Info("Einrichtung abgeschlossen, erster Admin angelegt", "user", u.Name, "ip", c.IP)
	return m.newSession(ctx, u, false, c)
}

func (m *Manager) rotate(ctx context.Context) {
	m.setupMu.Lock()
	defer m.setupMu.Unlock()
	need, err := m.NeedsSetup(ctx)
	if err == nil && need {
		err = m.rotateLocked(ctx)
	}
	if err != nil {
		m.log().Error("Neuer Einrichtungs-Code fehlgeschlagen", "err", err)
	}
}
