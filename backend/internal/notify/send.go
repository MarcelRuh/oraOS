package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"oraos/internal/svc"
)

var (
	topicRe    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	tokenRe    = regexp.MustCompile(`^[0-9]{5,15}:[A-Za-z0-9_-]{30,50}$`)
	chatIDRe   = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)
	hostRe     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	smtpUserRe = regexp.MustCompile(`^[^\x00-\x1f\x7f]{0,200}$`)
)

var allowedKeys = map[string][]string{
	"email":    {"host", "port", "security", "username", "from", "to"},
	"ntfy":     {"server", "topic"},
	"telegram": {"chatId"},
}

func bad(code, msg string) error { return svc.Bad(code, msg) }

// validate prüft Eingaben und liefert die bereinigte Konfiguration.
func validate(in Input, haveSecret bool) (map[string]string, error) {
	keys, ok := allowedKeys[in.Kind]
	if !ok {
		return nil, bad("invalid_kind", "Bitte E-Mail, ntfy oder Telegram auswählen.")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 60 || strings.ContainsAny(name, "\x00\r\n\t") {
		return nil, bad("invalid_name", "Bitte einen Namen mit höchstens 60 Zeichen eingeben.")
	}
	if rank(in.MinLevel) == 0 {
		return nil, bad("invalid_level", "Bitte auswählen, ab welcher Wichtigkeit gemeldet wird.")
	}
	cfg := map[string]string{}
	for k, v := range in.Config {
		found := false
		for _, a := range keys {
			if a == k {
				found = true
			}
		}
		if !found {
			return nil, bad("invalid_config", fmt.Sprintf("Unbekannte Einstellung „%s“.", k))
		}
		cfg[k] = strings.TrimSpace(v)
	}
	switch in.Kind {
	case "email":
		if !hostRe.MatchString(cfg["host"]) {
			return nil, bad("invalid_host", "Bitte den Mailserver angeben (z. B. smtp.example.org).")
		}
		if cfg["security"] == "" {
			cfg["security"] = "starttls"
		}
		switch cfg["security"] {
		case "starttls", "tls", "none":
		default:
			return nil, bad("invalid_security", "Bitte die Verschlüsselung auswählen.")
		}
		if cfg["port"] == "" {
			cfg["port"] = map[string]string{"starttls": "587", "tls": "465", "none": "25"}[cfg["security"]]
		}
		if p, err := strconv.Atoi(cfg["port"]); err != nil || p < 1 || p > 65535 {
			return nil, bad("invalid_port", "Der Port muss eine Zahl zwischen 1 und 65535 sein.")
		}
		if !smtpUserRe.MatchString(cfg["username"]) {
			return nil, bad("invalid_username", "Der Benutzername enthält ungültige Zeichen.")
		}
		if cfg["username"] != "" && !haveSecret {
			return nil, bad("secret_required", "Bitte das Passwort für den Mailserver eingeben.")
		}
		if _, err := mailAddr(cfg["from"]); err != nil {
			return nil, bad("invalid_from", "Bitte eine gültige Absender-Adresse eingeben.")
		}
		if _, err := mailList(cfg["to"]); err != nil {
			return nil, bad("invalid_to", "Bitte eine oder mehrere gültige Empfänger-Adressen eingeben (durch Komma getrennt).")
		}
	case "ntfy":
		if cfg["server"] == "" {
			cfg["server"] = "https://ntfy.sh"
		}
		u, err := url.Parse(cfg["server"])
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil ||
			u.RawQuery != "" || u.Fragment != "" {
			return nil, bad("invalid_server", "Bitte die Adresse des ntfy-Servers angeben (z. B. https://ntfy.sh).")
		}
		cfg["server"] = strings.TrimRight(u.String(), "/")
		if !topicRe.MatchString(cfg["topic"]) {
			return nil, bad("invalid_topic", "Das Thema darf nur Buchstaben, Ziffern, - und _ enthalten (höchstens 64 Zeichen).")
		}
	case "telegram":
		if !chatIDRe.MatchString(cfg["chatId"]) {
			return nil, bad("invalid_chat", "Bitte die Chat-ID eingeben (eine Zahl oder @kanalname).")
		}
		if !haveSecret {
			return nil, bad("secret_required", "Bitte das Bot-Token eingeben.")
		}
	}
	if in.Kind == "telegram" && in.Secret != "" && !tokenRe.MatchString(in.Secret) {
		return nil, bad("invalid_token", "Das Bot-Token sieht nicht richtig aus (Form: 123456:ABC…).")
	}
	if len(in.Secret) > 512 {
		return nil, bad("invalid_secret", "Das Passwort ist zu lang.")
	}
	return cfg, nil
}

func mailAddr(s string) (*mail.Address, error) {
	a, err := mail.ParseAddress(s)
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(a.Address, "\r\n<>") {
		return nil, errors.New("ungültig")
	}
	return a, nil
}

func mailList(s string) ([]*mail.Address, error) {
	l, err := mail.ParseAddressList(s)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 || len(l) > 10 {
		return nil, errors.New("1 bis 10 Empfänger")
	}
	for _, a := range l {
		if strings.ContainsAny(a.Address, "\r\n<>") {
			return nil, errors.New("ungültig")
		}
	}
	return l, nil
}

func levelLabel(level string) string {
	switch level {
	case Critical:
		return "Wichtig"
	case Warning:
		return "Warnung"
	}
	return "Info"
}

func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

// --- ntfy ----------------------------------------------------------------------

func (s *Service) sendNtfy(ctx context.Context, cfg map[string]string, token string, m Message) error {
	target := cfg["server"] + "/" + url.PathEscape(cfg["topic"])
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(m.Text))
	if err != nil {
		return err
	}
	// Header nur ASCII-sicher; ntfy versteht RFC-2047-kodierte Titel.
	req.Header.Set("Title", mime.QEncoding.Encode("utf-8", oneLine("["+s.host()+"] "+m.Title)))
	req.Header.Set("Priority", map[string]string{Critical: "5", Warning: "4"}[m.Level])
	if req.Header.Get("Priority") == "" {
		req.Header.Set("Priority", "3")
	}
	req.Header.Set("Tags", map[string]string{Critical: "rotating_light", Warning: "warning", Info: "information_source"}[m.Level])
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return s.post(req)
}

// --- Telegram --------------------------------------------------------------------

func (s *Service) sendTelegram(ctx context.Context, cfg map[string]string, token string, m Message) error {
	base := s.TelegramAPI
	if base == "" {
		base = "https://api.telegram.org"
	}
	body, _ := json.Marshal(map[string]any{
		"chat_id": cfg["chatId"],
		"text":    levelLabel(m.Level) + " · " + s.host() + "\n" + m.Title + "\n\n" + m.Text,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+token+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return errors.New("Anfrage an Telegram ungültig")
	}
	req.Header.Set("Content-Type", "application/json")
	err = s.post(req)
	if err != nil {
		// Das Token steckt in der URL – nie ins Protokoll schreiben.
		var ue *url.Error
		if errors.As(err, &ue) {
			return fmt.Errorf("telegram: %w", ue.Err)
		}
	}
	return err
}

func (s *Service) post(req *http.Request) error {
	resp, err := s.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, oneLine(string(snippet)))
	}
	return nil
}

// --- E-Mail ----------------------------------------------------------------------

// Conn ist eine Verbindung zum Mailserver.
type Conn = net.Conn

func (s *Service) dial(ctx context.Context, addr string) (net.Conn, error) {
	if s.SMTPDial != nil {
		return s.SMTPDial(ctx, addr)
	}
	d := net.Dialer{Timeout: 15 * time.Second}
	return d.DialContext(ctx, "tcp", addr)
}

func (s *Service) sendMail(ctx context.Context, cfg map[string]string, password string, m Message) error {
	from, err := mailAddr(cfg["from"])
	if err != nil {
		return err
	}
	to, err := mailList(cfg["to"])
	if err != nil {
		return err
	}
	host := cfg["host"]
	addr := net.JoinHostPort(host, cfg["port"])
	conn, err := s.dial(ctx, addr)
	if err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(time.Minute))
	}
	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if cfg["security"] == "tls" {
		tc := tls.Client(conn, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return err
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if err := c.Hello(s.host()); err != nil {
		return err
	}
	if cfg["security"] == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("Mailserver bietet kein STARTTLS an")
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			return err
		}
	}
	if cfg["username"] != "" {
		// PlainAuth verweigert unverschlüsselte Verbindungen außer zu localhost.
		if err := c.Auth(smtp.PlainAuth("", cfg["username"], password, host)); err != nil {
			return err
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	for _, r := range to {
		if err := c.Rcpt(r.Address); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(buildMail(from, to, s.host(), m, time.Now())); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func buildMail(from *mail.Address, to []*mail.Address, host string, m Message, now time.Time) []byte {
	var b bytes.Buffer
	rcpt := make([]string, 0, len(to))
	for _, a := range to {
		rcpt = append(rcpt, a.String())
	}
	subject := oneLine("[" + host + "] " + levelLabel(m.Level) + ": " + m.Title)
	hdr := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	hdr("From", from.String())
	hdr("To", strings.Join(rcpt, ", "))
	hdr("Subject", mime.QEncoding.Encode("utf-8", subject))
	hdr("Date", now.Format(time.RFC1123Z))
	hdr("MIME-Version", "1.0")
	hdr("Content-Type", "text/plain; charset=utf-8")
	hdr("Content-Transfer-Encoding", "8bit")
	hdr("Auto-Submitted", "auto-generated")
	b.WriteString("\r\n")
	text := m.Text + "\n\n-- \noraOS auf " + host + "\n"
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		b.WriteString(line + "\r\n")
	}
	return b.Bytes()
}
