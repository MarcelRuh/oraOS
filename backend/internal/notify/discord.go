package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

// Seal verschlüsselt ein Geheimnis (z. B. eine Webhook-Adresse) mit dem
// Schlüssel von oraOS. Leerer Text bleibt leer.
func (s *Service) Seal(plain string) (string, error) { return s.seal(plain) }

// Open entschlüsselt ein mit Seal verschlüsseltes Geheimnis.
func (s *Service) Open(sealed string) (string, error) { return s.open(sealed) }

// ValidDiscordWebhook prüft, ob raw eine Discord-Webhook-Adresse ist. Andere
// Ziele werden abgelehnt, damit über das Feld keine beliebigen Anfragen aus
// dem Heimnetz heraus möglich sind.
func ValidDiscordWebhook(raw string) error {
	msg := "Bitte die Webhook-Adresse aus Discord einfügen (beginnt mit https://discord.com/api/webhooks/)."
	if len(raw) > 512 || strings.ContainsAny(raw, " \t\r\n") {
		return bad("invalid_webhook", msg)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" {
		return bad("invalid_webhook", msg)
	}
	switch strings.ToLower(u.Hostname()) {
	case "discord.com", "discordapp.com", "ptb.discord.com", "canary.discord.com":
	default:
		return bad("invalid_webhook", msg)
	}
	rest, ok := strings.CutPrefix(u.Path, "/api/webhooks/")
	if !ok {
		return bad("invalid_webhook", msg)
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return bad("invalid_webhook", msg)
	}
	for _, r := range parts[0] {
		if r < '0' || r > '9' {
			return bad("invalid_webhook", msg)
		}
	}
	for _, r := range parts[1] {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return bad("invalid_webhook", msg)
		}
	}
	return nil
}

// DiscordField ist ein Feld in der Discord-Nachricht.
type DiscordField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// SendDiscord schickt eine Nachricht an einen Discord-Webhook.
func (s *Service) SendDiscord(ctx context.Context, webhook, level, title, text string, fields []DiscordField) error {
	if err := ValidDiscordWebhook(webhook); err != nil {
		return err
	}
	color := map[string]int{Critical: 0xd64545, Warning: 0xe0a030, Info: 0x3aa675}[level]
	if color == 0 {
		color = 0x3aa675
	}
	if len(fields) > 25 {
		fields = fields[:25]
	}
	for i := range fields {
		fields[i].Name = clip(oneLine(fields[i].Name), 256)
		fields[i].Value = clip(fields[i].Value, 1024)
		if fields[i].Value == "" {
			fields[i].Value = "–"
		}
	}
	body, _ := json.Marshal(map[string]any{
		"username":         "oraOS",
		"allowed_mentions": map[string]any{"parse": []string{}},
		"embeds": []map[string]any{{
			"title":       clip(oneLine(title), 256),
			"description": clip(text, 4000),
			"color":       color,
			"fields":      fields,
			"footer":      map[string]string{"text": clip(oneLine(levelLabel(level)+" · "+s.host()), 2048)},
			"timestamp":   s.now().UTC().Format("2006-01-02T15:04:05Z"),
		}},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhook, bytes.NewReader(body))
	if err != nil {
		return errors.New("Anfrage an Discord ungültig")
	}
	req.Header.Set("Content-Type", "application/json")
	err = s.post(req)
	if err != nil {
		// Das Token steckt in der Adresse – nie ins Protokoll schreiben.
		var ue *url.Error
		if errors.As(err, &ue) {
			return fmt.Errorf("discord: %w", ue.Err)
		}
		return fmt.Errorf("discord: %w", err)
	}
	return nil
}
