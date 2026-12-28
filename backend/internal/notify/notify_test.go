package notify

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

type events struct {
	mu    sync.Mutex
	kinds []string
}

func (e *events) Publish(kind string, _ any) {
	e.mu.Lock()
	e.kinds = append(e.kinds, kind)
	e.mu.Unlock()
}

func setup(t *testing.T) (*Service, *events) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ev := &events{}
	return &Service{Store: st, Events: ev, KeyPath: filepath.Join(dir, "secret.key"),
		Hostname: func() string { return "nas" }}, ev
}

var admin = plans.Actor{UserID: 1, UserName: "anna", Admin: true}

func status(err error) int {
	var se *svc.Error
	if errors.As(err, &se) {
		return se.Status
	}
	return 0
}

func TestSecretRoundTrip(t *testing.T) {
	s, _ := setup(t)
	sealed, err := s.seal("geheim")
	if err != nil || !strings.HasPrefix(sealed, "v1:") || strings.Contains(sealed, "geheim") {
		t.Fatalf("seal: %q %v", sealed, err)
	}
	plain, err := s.open(sealed)
	if err != nil || plain != "geheim" {
		t.Fatalf("open: %q %v", plain, err)
	}
	fi, err := os.Stat(s.KeyPath)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key: %v %v", fi, err)
	}
	// Neuer Dienst mit derselben Schlüsseldatei kann entschlüsseln.
	s2 := &Service{KeyPath: s.KeyPath}
	if p, err := s2.open(sealed); err != nil || p != "geheim" {
		t.Fatalf("reopen: %q %v", p, err)
	}
	// Manipulation fällt auf.
	raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, "v1:"))
	raw[len(raw)-1] ^= 1
	if _, err := s.open("v1:" + base64.StdEncoding.EncodeToString(raw)); err == nil {
		t.Fatal("manipuliertes Geheimnis akzeptiert")
	}
}

func TestValidation(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	cases := []Input{
		{Kind: "sms", Name: "x", MinLevel: Info},
		{Kind: "ntfy", Name: "", MinLevel: Info, Config: map[string]string{"topic": "a"}},
		{Kind: "ntfy", Name: "x", MinLevel: "egal", Config: map[string]string{"topic": "a"}},
		{Kind: "ntfy", Name: "x", MinLevel: Info, Config: map[string]string{"topic": "a b"}},
		{Kind: "ntfy", Name: "x", MinLevel: Info, Config: map[string]string{"topic": "a", "server": "ftp://x"}},
		{Kind: "ntfy", Name: "x", MinLevel: Info, Config: map[string]string{"topic": "a", "extra": "1"}},
		{Kind: "telegram", Name: "x", MinLevel: Info, Config: map[string]string{"chatId": "123"}},
		{Kind: "telegram", Name: "x", MinLevel: Info, Config: map[string]string{"chatId": "123"}, Secret: "kein-token"},
		{Kind: "telegram", Name: "x", MinLevel: Info, Config: map[string]string{"chatId": "abc"}, Secret: "12345:abcdefghijklmnopqrstuvwxyz0123456"},
		{Kind: "email", Name: "x", MinLevel: Info, Config: map[string]string{"host": "mail", "from": "a@b.de", "to": "kaputt"}},
		{Kind: "email", Name: "x", MinLevel: Info, Config: map[string]string{"host": "mail", "from": "a@b.de", "to": "c@d.de", "port": "99999"}},
		{Kind: "email", Name: "x", MinLevel: Info, Config: map[string]string{"host": "mail", "from": "a@b.de", "to": "c@d.de", "username": "u"}},
		{Kind: "email", Name: "x", MinLevel: Info, Config: map[string]string{"host": "-mail", "from": "a@b.de", "to": "c@d.de"}},
	}
	for i, in := range cases {
		if _, err := s.Save(ctx, admin, 0, in); status(err) != http.StatusBadRequest {
			t.Errorf("Fall %d: %v", i, err)
		}
	}
	c, err := s.Save(ctx, admin, 0, Input{Kind: "email", Name: "Mail", MinLevel: Warning, Enabled: true,
		Config: map[string]string{"host": "smtp.example.org", "from": "nas@example.org", "to": "a@example.org, b@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	if c.Config["port"] != "587" || c.Config["security"] != "starttls" || c.HasSecret {
		t.Fatalf("Vorgaben: %+v", c)
	}
	if _, err := s.Save(ctx, admin, 99, Input{Kind: "ntfy", Name: "x", MinLevel: Info, Config: map[string]string{"topic": "a"}}); status(err) != http.StatusNotFound {
		t.Fatalf("unbekannt: %v", err)
	}
	if err := s.Delete(ctx, admin, 99); status(err) != http.StatusNotFound {
		t.Fatalf("löschen unbekannt: %v", err)
	}
}

func TestNtfyAndTelegram(t *testing.T) {
	s, ev := setup(t)
	ctx := context.Background()
	type got struct{ path, title, prio, auth, body string }
	var mu sync.Mutex
	var reqs []got
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, got{r.URL.Path, r.Header.Get("Title"), r.Header.Get("Priority"), r.Header.Get("Authorization"), string(b)})
		f := fail
		mu.Unlock()
		if f {
			http.Error(w, "nope", http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	s.TelegramAPI = srv.URL

	n, err := s.Save(ctx, admin, 0, Input{Kind: "ntfy", Name: "Handy", MinLevel: Warning, Enabled: true,
		Config: map[string]string{"server": srv.URL + "/", "topic": "nas-alarm"}, Secret: "tk_abc"})
	if err != nil {
		t.Fatal(err)
	}
	if !n.HasSecret || n.Config["server"] != srv.URL {
		t.Fatalf("ntfy: %+v", n)
	}
	token := "12345:abcdefghijklmnopqrstuvwxyz0123456"
	tg, err := s.Save(ctx, admin, 0, Input{Kind: "telegram", Name: "Telegram", MinLevel: Critical, Enabled: true,
		Config: map[string]string{"chatId": "-100123"}, Secret: token})
	if err != nil {
		t.Fatal(err)
	}
	// Geheimnis liegt verschlüsselt in der Datenbank.
	raw, _ := s.Store.ChannelByID(ctx, tg.ID)
	if strings.Contains(raw.Secret, token) || !strings.HasPrefix(raw.Secret, "v1:") {
		t.Fatalf("Secret im Klartext: %q", raw.Secret)
	}
	// Ändern ohne Secret behält es.
	if tg, err = s.Save(ctx, admin, tg.ID, Input{Kind: "telegram", Name: "Telegram 2", MinLevel: Critical, Enabled: true,
		Config: map[string]string{"chatId": "-100123"}}); err != nil || !tg.HasSecret {
		t.Fatalf("update: %+v %v", tg, err)
	}

	if err := s.Test(ctx, admin, n.ID); err != nil {
		t.Fatal(err)
	}
	s.Notify(ctx, Info, "Nur Info", "egal", "test")           // geht an niemanden
	s.Notify(ctx, Warning, "Warnung", "Platte warm", "smart") // nur ntfy
	s.Notify(ctx, Warning, "Warnung", "Platte warm", "smart") // doppelt → verworfen
	s.Notify(ctx, Critical, "Ausfall", "Pool tank", "zfs")    // ntfy + Telegram
	s.Wait()

	mu.Lock()
	if len(reqs) != 4 {
		t.Fatalf("Anfragen: %+v", reqs)
	}
	if reqs[0].path != "/nas-alarm" || reqs[0].auth != "Bearer tk_abc" || reqs[0].prio != "3" || !strings.Contains(reqs[0].title, "Testnachricht") {
		t.Errorf("Test: %+v", reqs[0])
	}
	var tgReq got
	ntfyCount := 0
	for _, r := range reqs[1:] {
		if strings.HasPrefix(r.path, "/bot") {
			tgReq = r
		} else {
			ntfyCount++
		}
	}
	mu.Unlock()
	if ntfyCount != 2 || tgReq.path != "/bot"+token+"/sendMessage" {
		t.Fatalf("Verteilung: ntfy=%d tg=%+v", ntfyCount, tgReq)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(tgReq.body), &body); err != nil || body["chat_id"] != "-100123" || !strings.Contains(body["text"], "Pool tank") {
		t.Fatalf("Telegram-Body: %q", tgReq.body)
	}
	hist, err := s.History(ctx, 50)
	if err != nil || len(hist) != 3 || hist[0].Title != "Ausfall" || hist[0].Level != Critical {
		t.Fatalf("Verlauf: %+v %v", hist, err)
	}
	if len(ev.kinds) != 3 {
		t.Fatalf("Ereignisse: %v", ev.kinds)
	}

	// Fehler: verständliche Meldung, 502, LastError gesetzt, Token nicht in der Meldung.
	mu.Lock()
	fail = true
	mu.Unlock()
	err = s.Test(ctx, admin, tg.ID)
	var se *svc.Error
	if !errors.As(err, &se) || se.Status != http.StatusBadGateway || se.Code != "delivery_failed" || strings.Contains(se.Message, token) {
		t.Fatalf("Fehler: %v", err)
	}
	list, _ := s.Channels(ctx)
	for _, c := range list {
		if c.ID == tg.ID && c.LastError == "" {
			t.Fatal("LastError fehlt")
		}
	}
	if err := s.Delete(ctx, admin, tg.ID); err != nil {
		t.Fatal(err)
	}
}

// fakeSMTP spricht genug SMTP für net/smtp.
func fakeSMTP(t *testing.T) (net.Listener, chan string) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan string, 1)
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		w := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
		w("220 localhost ESMTP")
		var log strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			log.WriteString("> " + line + "\n")
			switch cmd := strings.ToUpper(strings.SplitN(line, " ", 2)[0]); cmd {
			case "EHLO":
				w("250-localhost")
				w("250 AUTH PLAIN")
			case "AUTH":
				w("235 ok")
			case "MAIL", "RCPT":
				w("250 ok")
			case "DATA":
				w("354 go")
				for {
					dl, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if dl == ".\r\n" {
						break
					}
					log.WriteString(dl)
				}
				w("250 queued")
			case "QUIT":
				w("221 bye")
				out <- log.String()
				return
			default:
				w("502 ?")
			}
		}
	}()
	return l, out
}

func TestEmail(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	l, out := fakeSMTP(t)
	defer l.Close()
	s.SMTPDial = func(ctx context.Context, _ string) (Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", l.Addr().String())
	}
	c, err := s.Save(ctx, admin, 0, Input{Kind: "email", Name: "Mail", MinLevel: Info, Enabled: true,
		Config: map[string]string{"host": "localhost", "port": "2525", "security": "none", "username": "nas",
			"from": "NAS <nas@example.org>", "to": "a@example.org"}, Secret: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Test(ctx, admin, c.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case log := <-out:
		for _, want := range []string{"AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00nas\x00pw")),
			"MAIL FROM:<nas@example.org>", "RCPT TO:<a@example.org>", "Subject: [nas] Info: Testnachricht von oraOS", "Content-Type: text/plain; charset=utf-8",
			"kommen Meldungen von"} {
			if !strings.Contains(log, want) {
				t.Errorf("fehlt %q in\n%s", want, log)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("keine Mail")
	}
}

func TestValidDiscordWebhook(t *testing.T) {
	for _, ok := range []string{
		"https://discord.com/api/webhooks/123/abc-DEF_9",
		"https://discordapp.com/api/webhooks/1/x",
		"https://canary.discord.com/api/webhooks/1/x",
	} {
		if err := ValidDiscordWebhook(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", "http://discord.com/api/webhooks/1/x", "https://evil.com/api/webhooks/1/x",
		"https://discord.com.evil.com/api/webhooks/1/x", "https://user@discord.com/api/webhooks/1/x",
		"https://discord.com:8443/api/webhooks/1/x", "https://discord.com/api/webhooks/abc/x",
		"https://discord.com/api/webhooks/1/x/extra", "https://discord.com/api/webhooks/1/x?wait=true",
		"https://discord.com/api/webhooks/1/../../users", "https://discord.com/api/webhooks/1/x y",
		"https://127.0.0.1/api/webhooks/1/x",
	} {
		if err := ValidDiscordWebhook(bad); err == nil {
			t.Errorf("%q angenommen", bad)
		}
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSendDiscord(t *testing.T) {
	s, _ := setup(t)
	var got map[string]any
	s.HTTP = &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "discord.com" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("Anfrage %s %v", r.URL, r.Header)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		return &http.Response{StatusCode: 204, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
	})}
	fields := make([]DiscordField, 30)
	for i := range fields {
		fields[i] = DiscordField{Name: "App", Value: ""}
	}
	const hook = "https://discord.com/api/webhooks/123/geheimesToken"
	if err := s.SendDiscord(context.Background(), hook, Warning, "Sicherung mit Fehlern", "@everyone Text", fields); err != nil {
		t.Fatal(err)
	}
	embeds, _ := got["embeds"].([]any)
	if len(embeds) != 1 {
		t.Fatalf("embeds = %v", got)
	}
	e := embeds[0].(map[string]any)
	if fs, _ := e["fields"].([]any); len(fs) != 25 {
		t.Errorf("%d Felder", len(fs))
	}
	if am, _ := got["allowed_mentions"].(map[string]any); am == nil {
		t.Error("Erwähnungen nicht abgeschaltet")
	}

	// Fehler dürfen das Token nicht enthalten.
	s.HTTP = &http.Client{Transport: rtFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection refused")
	})}
	err := s.SendDiscord(context.Background(), hook, Info, "t", "x", nil)
	if err == nil || strings.Contains(err.Error(), "geheimesToken") {
		t.Errorf("Fehler = %v", err)
	}
	s.HTTP = &http.Client{Transport: rtFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(`{"message":"Unknown Webhook"}`)), Header: http.Header{}}, nil
	})}
	if err := s.SendDiscord(context.Background(), hook, Info, "t", "x", nil); err == nil || strings.Contains(err.Error(), "geheimesToken") {
		t.Errorf("404: %v", err)
	}
}

func TestManualBackupNotice(t *testing.T) {
	var notes []Message
	send := func(_ context.Context, level, title, text, source string) {
		notes = append(notes, Message{Level: level, Title: title, Text: text, Source: source})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ManualBackup(ctx, send, "VM-Sicherung", nil)
	ManualBackup(t.Context(), nil, "App-Sicherung", nil)
	ManualBackup(t.Context(), send, "LXC-Sicherung", errors.New("/privat/secret"))
	ManualBackup(t.Context(), send, "App-Sicherung", nil)
	if len(notes) != 2 || notes[0].Level != Warning || notes[0].Source != "backup" ||
		strings.Contains(notes[0].Text, "privat") || notes[1].Level != Info || notes[1].Title != "App-Sicherung fertig" {
		t.Fatal(notes)
	}
}
