// Package notify speichert Meldungen und stellt sie über die eingerichteten
// Wege zu: E-Mail (SMTP), ntfy und Telegram. Passwörter und Tokens liegen
// AES-256-GCM-verschlüsselt in der Datenbank; der Schlüssel liegt getrennt
// davon in secret.key (0600). Es gibt keine Telemetrie: Nachrichten gehen nur
// an die Ziele, die ein Admin selbst eingetragen hat.
package notify

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

// Stufen in aufsteigender Wichtigkeit.
const (
	Info     = "info"
	Warning  = "warning"
	Critical = "critical"
)

func rank(level string) int {
	switch level {
	case Critical:
		return 3
	case Warning:
		return 2
	case Info:
		return 1
	}
	return 0
}

// Repeat: dieselbe Meldung wird in diesem Zeitraum nur einmal gespeichert
// und verschickt (z. B. viele Lesefehler hintereinander).
const Repeat = 15 * time.Minute

// Channel ist ein Benachrichtigungsweg, wie ihn die Oberfläche sieht.
type Channel struct {
	ID        int64             `json:"id"`
	Kind      string            `json:"kind"`
	Name      string            `json:"name"`
	MinLevel  string            `json:"minLevel"`
	Enabled   bool              `json:"enabled"`
	Config    map[string]string `json:"config"`
	HasSecret bool              `json:"hasSecret"`
	LastError string            `json:"lastError,omitempty"`
	// Categories nennt immer die wirksamen Themen, ohne Filter also alle.
	Categories []string `json:"categories"`
}

// Input beschreibt einen neuen oder geänderten Weg. Leeres Secret beim
// Ändern = unverändert.
type Input struct {
	Kind     string            `json:"kind"`
	Name     string            `json:"name"`
	MinLevel string            `json:"minLevel"`
	Enabled  bool              `json:"enabled"`
	Config   map[string]string `json:"config"`
	Secret   string            `json:"secret"`
	// Categories fehlt = unverändert, beim Anlegen alle Themen.
	Categories []string `json:"categories,omitempty"`
}

// Notification ist eine gespeicherte Meldung.
type Notification struct {
	ID      int64  `json:"id"`
	At      string `json:"at"`
	Level   string `json:"level"`
	Title   string `json:"title"`
	Message string `json:"message"`
	Source  string `json:"source,omitempty"`
}

// Service verwaltet Wege und Meldungen.
type Service struct {
	Store   *store.Store
	Log     *slog.Logger
	Events  svc.Publisher
	KeyPath string       // secret.key; Standard: <DataDir>/secret.key
	HTTP    *http.Client // für ntfy und Telegram
	// TelegramAPI ist austauschbar für Tests (Standard https://api.telegram.org).
	TelegramAPI string
	// SMTPDial öffnet die Verbindung zum Mailserver (austauschbar für Tests).
	SMTPDial func(ctx context.Context, addr string) (Conn, error)
	Now      func() time.Time
	// Hostname erscheint als Absender in den Nachrichten.
	Hostname func() string

	mu     sync.Mutex
	key    []byte
	recent map[string]time.Time
	wg     sync.WaitGroup
}

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) host() string {
	if s.Hostname != nil {
		if h := s.Hostname(); h != "" {
			return h
		}
	}
	return "oraos"
}

func (s *Service) client() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// --- Schlüssel und Verschlüsselung -------------------------------------------

func (s *Service) loadKey() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != nil {
		return s.key, nil
	}
	if s.KeyPath == "" {
		return nil, errors.New("kein Schlüsselpfad")
	}
	b, err := os.ReadFile(s.KeyPath)
	if errors.Is(err, os.ErrNotExist) {
		b = make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(s.KeyPath), 0o700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(s.KeyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		if _, err := f.Write(b); err != nil {
			f.Close()
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if len(b) != 32 {
		return nil, fmt.Errorf("%s: Schlüssel hat %d statt 32 Bytes", s.KeyPath, len(b))
	}
	s.key = b
	return b, nil
}

const secretPrefix = "v1:"

func (s *Service) seal(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	key, err := s.loadKey()
	if err != nil {
		return "", err
	}
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := gcm.Seal(nonce, nonce, []byte(plain), []byte("oraos-notify"))
	return secretPrefix + base64.StdEncoding.EncodeToString(out), nil
}

func (s *Service) open(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if !strings.HasPrefix(sealed, secretPrefix) {
		return "", errors.New("unbekanntes Format")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, secretPrefix))
	if err != nil {
		return "", err
	}
	key, err := s.loadKey()
	if err != nil {
		return "", err
	}
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("zu kurz")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte("oraos-notify"))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// --- Wege ----------------------------------------------------------------------

func toChannel(c store.Channel) Channel {
	cfg := c.Config
	if cfg == nil {
		cfg = map[string]string{}
	}
	return Channel{ID: c.ID, Kind: c.Kind, Name: c.Name, MinLevel: c.MinLevel, Enabled: c.Enabled,
		Config: cfg, HasSecret: c.Secret != "", LastError: c.LastError, Categories: effective(c.Categories)}
}

// Channels liefert alle Wege (ohne Geheimnisse).
func (s *Service) Channels(ctx context.Context) ([]Channel, error) {
	list, err := s.Store.ListChannels(ctx)
	if err != nil {
		return nil, svc.Internal("", err)
	}
	out := make([]Channel, 0, len(list))
	for _, c := range list {
		out = append(out, toChannel(c))
	}
	return out, nil
}

func notFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return svc.NotFound("channel_not_found", "Diesen Benachrichtigungsweg gibt es nicht.")
	}
	return svc.Internal("", err)
}

// Save legt einen Weg an (id 0) oder ändert ihn.
func (s *Service) Save(ctx context.Context, a plans.Actor, id int64, in Input) (Channel, error) {
	var cur store.Channel
	if id != 0 {
		var err error
		if cur, err = s.Store.ChannelByID(ctx, id); err != nil {
			return Channel{}, notFound(err)
		}
		if cur.Kind != in.Kind {
			// Art gewechselt: altes Geheimnis passt nicht mehr.
			cur.Secret = ""
		}
	}
	cfg, err := validate(in, in.Secret != "" || cur.Secret != "")
	if err != nil {
		return Channel{}, err
	}
	topics, err := chosen(in.Categories, cur.Categories)
	if err != nil {
		return Channel{}, err
	}
	secret := cur.Secret
	if in.Secret != "" {
		if secret, err = s.seal(in.Secret); err != nil {
			return Channel{}, svc.Internal("Das Passwort konnte nicht sicher gespeichert werden.", err)
		}
	}
	c, err := s.Store.SaveChannel(ctx, store.Channel{ID: id, Kind: in.Kind, Name: strings.TrimSpace(in.Name),
		MinLevel: in.MinLevel, Enabled: in.Enabled, Config: cfg, Secret: secret, Categories: topics})
	if err != nil {
		return Channel{}, notFound(err)
	}
	action := "notify.update"
	if id == 0 {
		action = "notify.create"
	}
	// Konfiguration ohne Geheimnis ins Audit.
	_ = svc.Audit(ctx, s.Store, s.log(), a, action, "done", map[string]any{
		"id": c.ID, "kind": c.Kind, "name": c.Name, "minLevel": c.MinLevel, "enabled": c.Enabled, "config": c.Config,
		"categories": effective(c.Categories), "secretChanged": in.Secret != ""})
	return toChannel(c), nil
}

// Delete entfernt einen Weg.
func (s *Service) Delete(ctx context.Context, a plans.Actor, id int64) error {
	c, err := s.Store.ChannelByID(ctx, id)
	if err != nil {
		return notFound(err)
	}
	if err := s.Store.DeleteChannel(ctx, id); err != nil {
		return notFound(err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "notify.delete", "done", map[string]any{"id": id, "name": c.Name})
	return nil
}

// Test schickt sofort eine Testnachricht über einen Weg.
func (s *Service) Test(ctx context.Context, a plans.Actor, id int64) error {
	c, err := s.Store.ChannelByID(ctx, id)
	if err != nil {
		return notFound(err)
	}
	msg := Message{Level: Info, Title: "Testnachricht von oraOS",
		Text: "Wenn du das liest, kommen Meldungen von „" + s.host() + "“ bei dir an.", Source: "system"}
	err = s.deliver(ctx, c, msg)
	_ = svc.Audit(ctx, s.Store, s.log(), a, "notify.test", result(err), map[string]any{"id": id, "name": c.Name})
	if err != nil {
		s.log().Warn("Testnachricht fehlgeschlagen", "channel", c.Name, "kind", c.Kind, "err", err)
		_ = s.Store.SetChannelError(ctx, c.ID, friendly(c.Kind))
		return &svc.Error{Code: "delivery_failed", Message: friendly(c.Kind), Status: http.StatusBadGateway, Err: err}
	}
	if c.LastError != "" {
		_ = s.Store.SetChannelError(ctx, c.ID, "")
	}
	return nil
}

func result(err error) string {
	if err != nil {
		return "failed"
	}
	return "done"
}

func friendly(kind string) string {
	switch kind {
	case "email":
		return "Die E-Mail konnte nicht verschickt werden. Bitte Server, Port, Benutzername und Passwort prüfen."
	case "ntfy":
		return "Die Nachricht konnte nicht an ntfy geschickt werden. Bitte Server und Thema prüfen."
	case "telegram":
		return "Die Nachricht konnte nicht an Telegram geschickt werden. Bitte Token und Chat-ID prüfen."
	}
	return "Die Nachricht konnte nicht verschickt werden."
}

// --- Meldungen ---------------------------------------------------------------

// Message ist eine zuzustellende Meldung.
type Message struct {
	Level, Title, Text, Source string
}

// ManualBackup meldet den Abschluss ohne Namen, Pfade oder rohe Fehlermeldungen.
func ManualBackup(ctx context.Context, send func(context.Context, string, string, string, string), title string, err error) {
	if send == nil || ctx.Err() != nil {
		return
	}
	if err != nil {
		send(ctx, Warning, title+" fehlgeschlagen", "Prüfe die Sicherung in oraOS.", "backup")
		return
	}
	send(ctx, Info, title+" fertig", "Die manuelle Sicherung wurde erstellt.", "backup")
}

// Notify speichert eine Meldung und verschickt sie im Hintergrund an alle
// passenden Wege. Wiederholungen innerhalb von Repeat werden verworfen.
func (s *Service) Notify(ctx context.Context, level, title, msg, source string) {
	if rank(level) == 0 {
		level = Info
	}
	key := level + "\x00" + title + "\x00" + msg
	now := s.now()
	s.mu.Lock()
	if s.recent == nil {
		s.recent = map[string]time.Time{}
	}
	for k, t := range s.recent {
		if now.Sub(t) > Repeat {
			delete(s.recent, k)
		}
	}
	if t, ok := s.recent[key]; ok && now.Sub(t) < Repeat {
		s.mu.Unlock()
		return
	}
	s.recent[key] = now
	s.mu.Unlock()

	n, err := s.Store.AddNotification(context.WithoutCancel(ctx), store.Notification{Level: level, Title: title, Message: msg, Source: source})
	if err != nil {
		s.log().Error("Meldung nicht gespeichert", "title", title, "err", err)
	} else {
		svc.Publish(s.Events, "notification", toNotification(n))
	}
	s.log().Info("Meldung", "level", level, "title", title, "source", source)

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		s.fanOut(dctx, Message{Level: level, Title: title, Text: msg, Source: source})
	}()
}

// Wait wartet auf laufende Zustellungen (für Tests und beim Beenden).
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) fanOut(ctx context.Context, m Message) {
	list, err := s.Store.ListChannels(ctx)
	if err != nil {
		s.log().Error("Benachrichtigungswege nicht lesbar", "err", err)
		return
	}
	for _, c := range list {
		if !c.Enabled || rank(m.Level) < rank(c.MinLevel) || !slices.Contains(effective(c.Categories), Category(m.Source)) {
			continue
		}
		err := s.deliver(ctx, c, m)
		msg := ""
		if err != nil {
			msg = friendly(c.Kind)
			s.log().Warn("Benachrichtigung nicht zugestellt", "channel", c.Name, "kind", c.Kind, "err", err)
		}
		if msg != c.LastError {
			_ = s.Store.SetChannelError(ctx, c.ID, msg)
		}
	}
}

func toNotification(n store.Notification) Notification {
	return Notification{ID: n.ID, At: time.Unix(n.At, 0).UTC().Format(time.RFC3339), Level: n.Level,
		Title: n.Title, Message: n.Message, Source: n.Source}
}

// History liefert die neuesten Meldungen zuerst.
func (s *Service) History(ctx context.Context, limit int) ([]Notification, error) {
	list, err := s.Store.ListNotifications(ctx, limit)
	if err != nil {
		return nil, svc.Internal("", err)
	}
	out := make([]Notification, 0, len(list))
	for _, n := range list {
		out = append(out, toNotification(n))
	}
	return out, nil
}

func (s *Service) deliver(ctx context.Context, c store.Channel, m Message) error {
	secret, err := s.open(c.Secret)
	if err != nil {
		return fmt.Errorf("Geheimnis nicht lesbar: %w", err)
	}
	switch c.Kind {
	case "email":
		return s.sendMail(ctx, c.Config, secret, m)
	case "ntfy":
		return s.sendNtfy(ctx, c.Config, secret, m)
	case "telegram":
		return s.sendTelegram(ctx, c.Config, secret, m)
	}
	return fmt.Errorf("unbekannte Art %q", c.Kind)
}
