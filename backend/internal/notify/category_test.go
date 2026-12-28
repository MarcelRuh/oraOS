package notify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestCategoryOfSource(t *testing.T) {
	for source, want := range map[string]string{"backup": Backups, "storage": Storage, "zfs": Storage, "apps": Apps,
		"update": Updates, "system": System, "": System, "etwas-neues": System} {
		if got := Category(source); got != want {
			t.Errorf("Category(%q) = %q, erwartet %q", source, got, want)
		}
	}
}

func TestCategoriesSaved(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	in := Input{Kind: "ntfy", Name: "Handy", MinLevel: Info, Enabled: true, Config: map[string]string{"server": "https://ntfy.sh", "topic": "abc"}}
	c, err := s.Save(ctx, admin, 0, in)
	if err != nil || !slices.Equal(c.Categories, Categories()) {
		t.Fatalf("neu ohne Auswahl = alle: %v %v", c.Categories, err)
	}
	if raw, _ := s.Store.ChannelByID(ctx, c.ID); raw.Categories != nil {
		t.Fatalf("Filter ohne Auswahl gespeichert: %v", raw.Categories)
	}
	in.Categories = []string{System, Backups}
	if c, err = s.Save(ctx, admin, c.ID, in); err != nil || !slices.Equal(c.Categories, []string{Backups, System}) {
		t.Fatalf("Auswahl: %v %v", c.Categories, err)
	}
	if _, leaked := c.Config[channelKey]; leaked || len(c.Config) != 2 {
		t.Fatalf("Filter steht in der Konfiguration: %v", c.Config)
	}
	// Ältere Oberfläche ohne das Feld: Auswahl bleibt.
	in.Categories = nil
	if c, err = s.Save(ctx, admin, c.ID, in); err != nil || len(c.Categories) != 2 {
		t.Fatalf("Auswahl verloren: %v %v", c.Categories, err)
	}
	for _, wrong := range [][]string{{}, {"backup", "backup"}, {"fremd"}, {"backup,apps"}} {
		in.Categories = wrong
		if _, err = s.Save(ctx, admin, c.ID, in); status(err) != http.StatusBadRequest {
			t.Errorf("%q angenommen: %v", wrong, err)
		}
	}
	in.Categories = nil
	in.Config = map[string]string{"server": "https://ntfy.sh", "topic": "abc", channelKey: "apps"}
	if _, err = s.Save(ctx, admin, c.ID, in); status(err) != http.StatusBadRequest {
		t.Errorf("reservierter Schlüssel angenommen: %v", err)
	}
	in.Config = map[string]string{"server": "https://ntfy.sh", "topic": "abc"}
	in.Categories = Categories()
	if c, err = s.Save(ctx, admin, c.ID, in); err != nil || len(c.Categories) != 5 {
		t.Fatalf("alle Themen: %v %v", c.Categories, err)
	}
	if raw, _ := s.Store.ChannelByID(ctx, c.ID); raw.Categories != nil {
		t.Fatalf("alle Themen als Filter gespeichert: %v", raw.Categories)
	}
}

const channelKey = "_categories"

func TestCategoryDelivery(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, strings.TrimPrefix(r.URL.Path, "/")+string(b))
	}))
	defer srv.Close()
	for _, c := range []struct {
		topic string
		only  []string
	}{{"alle", nil}, {"platten", []string{Storage}}} {
		if _, err := s.Save(ctx, admin, 0, Input{Kind: "ntfy", Name: c.topic, MinLevel: Warning, Enabled: true,
			Config: map[string]string{"server": srv.URL, "topic": c.topic}, Categories: c.only}); err != nil {
			t.Fatal(err)
		}
	}
	send := func(level, source string) string {
		got = nil
		s.fanOut(ctx, Message{Level: level, Title: "T", Text: "X", Source: source})
		out := ""
		for _, g := range got {
			for _, topic := range []string{"alle", "platten"} {
				if strings.Contains(g, topic) {
					out += topic + " "
				}
			}
		}
		return out
	}
	for _, c := range []struct{ level, source, want string }{
		{Critical, "zfs", "alle platten "}, {Warning, "storage", "alle platten "}, {Critical, "backup", "alle "},
		{Warning, "", "alle "}, {Info, "storage", ""}} {
		if out := send(c.level, c.source); out != c.want {
			t.Errorf("%s/%s ging an %q, erwartet %q", c.level, c.source, out, c.want)
		}
	}
	// Unlesbarer Filter darf nichts verschlucken.
	list, _ := s.Store.ListChannels(ctx)
	list[1].Categories = []string{"unbekannt"}
	if _, err := s.Store.SaveChannel(ctx, list[1]); err != nil {
		t.Fatal(err)
	}
	if out := send(Critical, "backup"); out != "alle platten " {
		t.Errorf("unlesbarer Filter: %q", out)
	}
}
