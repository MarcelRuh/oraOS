package api

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"oraos/internal/auth"
	"oraos/internal/store"
	"oraos/internal/svc"
)

type passkeyUser struct {
	name        string
	handle      []byte
	credentials []webauthn.Credential
}

func (u passkeyUser) WebAuthnID() []byte                         { return u.handle }
func (u passkeyUser) WebAuthnName() string                       { return u.name }
func (u passkeyUser) WebAuthnDisplayName() string                { return u.name }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

type passkeyFlow struct {
	data             webauthn.SessionData
	expires          time.Time
	origin, csrf, ip string
	// Nur beim Hinzufügen eines Schlüssels gesetzt.
	sid, uid           int64
	name, passwordHash string
}

type passkeyChallenges struct {
	sync.Mutex
	pending map[string]passkeyFlow
}

// checkOrigin prüft Origin gegen Schema und Host. Für WebAuthn ist der
// Header Pflicht. Keine fremden Subdomains oder Proxy-Header übernehmen.
func passkeyRP(r *http.Request) (*webauthn.WebAuthn, error) {
	origin := r.Header.Get("Origin")
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.Host != r.Host || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, svc.Bad("passkey_origin", "Öffne oraOS direkt über seinen HTTPS-Namen.")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || net.ParseIP(host) != nil || (u.Scheme != "https" || r.TLS == nil) && !(host == "localhost" && u.Scheme == "http" && r.TLS == nil) {
		return nil, svc.Bad("passkey_origin", "Passkeys erfordern einen Hostnamen und HTTPS.")
	}
	return webauthn.New(&webauthn.Config{RPID: host, RPOrigins: []string{origin}, RPDisplayName: "oraOS", AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired}})
}

func (s *Server) sendChallenge(w http.ResponseWriter, r *http.Request, flow passkeyFlow, publicKey any) {
	id, err := auth.RandomToken()
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	now := s.Now()
	flow.origin = r.Header.Get("Origin")
	flow.csrf = r.Header.Get("X-CSRF-Token")
	flow.expires = now.Add(2 * time.Minute)
	flow.ip = clientIP(r)
	if ip := net.ParseIP(flow.ip); ip != nil && ip.To4() == nil {
		flow.ip = ip.Mask(net.CIDRMask(64, 128)).String()
	}
	c := &s.passkeys
	c.Lock()
	if c.pending == nil {
		c.pending = make(map[string]passkeyFlow)
	}
	// Offene Anmeldungen dürfen das Einrichten eines Passkeys nicht blockieren.
	total, local := 0, 0
	for k, f := range c.pending {
		if !now.Before(f.expires) {
			delete(c.pending, k)
			continue
		}
		if (flow.uid == 0) == (f.uid == 0) {
			total++
			if flow.ip == f.ip {
				local++
			}
		}
	}
	if total >= 256 || local >= 16 {
		c.Unlock()
		writeError(w, 429, "rate_limited", "Bitte versuche es in zwei Minuten erneut.")
		return
	}
	c.pending[id] = flow
	c.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "publicKey": publicKey})
}

// Vor dem Prüfen verbrauchen, damit auch parallele Antworten nur einmal zählen.
func (s *Server) takeChallenge(r *http.Request, id string, sess store.Session) (passkeyFlow, bool) {
	c := &s.passkeys
	c.Lock()
	f, ok := c.pending[id]
	delete(c.pending, id)
	c.Unlock()
	return f, ok && f.uid == sess.UserID && f.sid == sess.ID && f.origin == r.Header.Get("Origin") && tokenEqual(f.csrf, r.Header.Get("X-CSRF-Token")) && s.Now().Before(f.expires)
}

func (s *Server) handlePasskeys(w http.ResponseWriter, r *http.Request) {
	keys, err := s.Store.Passkeys(r.Context(), mustSession(r).UserID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]any{"id": k.ID, "name": k.Name, "rpId": k.RPID, "origin": k.Origin, "createdAt": time.Unix(k.CreatedAt, 0).UTC()})
	}
	writeJSON(w, 200, map[string]any{"passkeys": out})
}

func (s *Server) beginRegistration(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name, Password string }
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || utf8.RuneCountInString(req.Name) > 64 || strings.IndexFunc(req.Name, unicode.IsControl) >= 0 {
		writeError(w, 400, "passkey_name", "Gib einen Namen mit 1 bis 64 Zeichen ein.")
		return
	}
	wa, err := passkeyRP(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	sess := mustSession(r)
	if err = s.Auth.ConfirmPassword(r.Context(), sess.User, req.Password, clientOf(r)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	keys, err := s.Store.Passkeys(r.Context(), sess.UserID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if len(keys) >= 10 {
		writeError(w, 400, "passkey_limit", "Du kannst bis zu zehn Passkeys speichern.")
		return
	}
	user := passkeyUser{name: sess.User.Name}
	var exclude []protocol.CredentialDescriptor
	for _, k := range keys {
		if k.RPID != wa.Config.RPID || k.Origin != r.Header.Get("Origin") {
			continue
		}
		user.handle = k.Handle
		var cred webauthn.Credential
		if err = json.Unmarshal(k.Data, &cred); err != nil {
			s.writeErr(w, r, err)
			return
		}
		exclude = append(exclude, cred.Descriptor())
	}
	if user.handle == nil {
		user.handle = make([]byte, 32)
		rand.Read(user.handle)
	}
	opts, data, err := wa.BeginRegistration(user, webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired), webauthn.WithExclusions(exclude))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.sendChallenge(w, r, passkeyFlow{data: *data, uid: sess.UserID, sid: sess.ID, passwordHash: sess.User.PasswordHash, name: req.Name}, opts.Response)
}

func (s *Server) finishRegistration(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID         string
		Credential json.RawMessage
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	sess := mustSession(r)
	flow, ok := s.takeChallenge(r, req.ID, sess)
	wa, err := passkeyRP(r)
	if !ok || err != nil || flow.passwordHash != sess.User.PasswordHash {
		writeError(w, 400, "passkey_expired", "Bitte starte die Einrichtung erneut.")
		return
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(req.Credential)
	if err != nil {
		writeError(w, 400, "invalid_passkey", "Ungültige Passkey-Antwort.")
		return
	}
	user := passkeyUser{name: sess.User.Name, handle: flow.data.UserID}
	cred, err := wa.CreateCredential(user, flow.data, parsed)
	if err != nil {
		writeError(w, 400, "invalid_passkey", "Der Passkey konnte nicht geprüft werden.")
		return
	}
	data, err := json.Marshal(cred)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	k := store.Passkey{ID: base64.RawURLEncoding.EncodeToString(cred.ID), Name: flow.name, RPID: wa.Config.RPID, Origin: flow.origin, UserID: flow.uid, Handle: user.handle, Data: data}
	if err = s.Store.AddPasskey(r.Context(), k, flow.sid, flow.passwordHash); err != nil {
		if errors.Is(err, store.ErrExists) || errors.Is(err, store.ErrNotFound) {
			writeError(w, 409, "passkey_conflict", "Bitte lade deine Passkeys neu.")
			return
		}
		s.writeErr(w, r, err)
		return
	}
	_ = svc.Audit(r.Context(), s.Store, s.log, actorOf(r), "auth.passkey.add", "done", map[string]string{"rpId": k.RPID})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removePasskey(w http.ResponseWriter, r *http.Request) {
	var req struct{ ID, Password string }
	if !decodeJSON(w, r, &req) {
		return
	}
	sess := mustSession(r)
	if err := s.Auth.ConfirmPassword(r.Context(), sess.User, req.Password, clientOf(r)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if err := s.Store.RemovePasskey(r.Context(), sess.UserID, req.ID, sess.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, 404, "passkey_missing", "Passkey nicht gefunden.")
			return
		}
		s.writeErr(w, r, err)
		return
	}
	_ = svc.Audit(r.Context(), s.Store, s.log, actorOf(r), "auth.passkey.remove", "done", nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) beginPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	var req struct{}
	if !decodeJSON(w, r, &req) {
		return
	}
	wa, err := passkeyRP(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	opts, data, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.sendChallenge(w, r, passkeyFlow{data: *data}, opts.Response)
}

func (s *Server) finishPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID         string
		Credential json.RawMessage
		Remember   bool
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	fail := func() { writeError(w, 401, auth.CodeLoginFailed, "Anmeldung mit diesem Passkey fehlgeschlagen.") }
	flow, ok := s.takeChallenge(r, req.ID, store.Session{})
	wa, err := passkeyRP(r)
	if !ok || err != nil {
		fail()
		return
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(req.Credential)
	if err != nil {
		fail()
		return
	}
	var k store.Passkey
	var u store.User
	lookup := func(rawID, handle []byte) (webauthn.User, error) {
		var err error
		k, err = s.Store.Passkey(r.Context(), base64.RawURLEncoding.EncodeToString(rawID), wa.Config.RPID, flow.origin)
		if err != nil || !bytes.Equal(k.Handle, handle) {
			return nil, auth.ErrUnauthorized
		}
		u, err = s.Store.UserByID(r.Context(), k.UserID)
		if err != nil || u.Disabled {
			return nil, auth.ErrUnauthorized
		}
		var c webauthn.Credential
		if err = json.Unmarshal(k.Data, &c); err != nil {
			return nil, err
		}
		return passkeyUser{name: u.Name, handle: k.Handle, credentials: []webauthn.Credential{c}}, nil
	}
	_, cred, err := wa.ValidatePasskeyLogin(lookup, flow.data, parsed)
	if err != nil || cred.Authenticator.CloneWarning {
		fail()
		return
	}
	after, err := json.Marshal(cred)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	l, err := s.Auth.LoginPasskey(r.Context(), u, req.Remember, clientOf(r), store.PasskeyUse{ID: k.ID, Before: k.Data, After: after})
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.startSession(w, r, l, http.StatusOK)
}
