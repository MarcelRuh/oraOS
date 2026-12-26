package system

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// oldBody ist der Release-Text, wie ihn der Workflow bis v0.32.3 gebaut hat.
func oldBody(version, news string) string {
	if news != "" {
		news = "### Neu in v" + version + "\n\n" + news + "\n"
	}
	return "**Testversion – bitte noch nicht für wichtige Daten ohne Sicherung verwenden.**\n\n" + news + `

oraOS macht aus einem PC einen Heimserver: Festplatten sicher einrichten,
Ordner im Netzwerk freigeben, Apps mit einem Klick installieren.

### Variante 1: Neuinstallation mit der ISO

1. Diese Version hat keine eigene ISO.
2. Auf einen USB-Stick schreiben (z. B. mit balenaEtcher).

### Variante 2: Auf einem vorhandenen Debian 13 (Trixie, amd64)

` + "```\ncurl -fsSL https://example.org/install.sh | sudo bash\n```" + `

### Entfernen

` + "`sudo apt remove oraos`" + ` – Daten auf den Speicherpools bleiben erhalten.

- Fehler bitte melden.
`
}

const isoHint = `> Dieses Release enthält **keine neue ISO**. Neu installieren geht weiter mit der
> letzten ISO; vorhandene Systeme aktualisierst du wie gewohnt per Update.

`

func TestReleaseNotes(t *testing.T) {
	long := strings.Repeat("Größe ", 60)
	cases := []struct{ name, body, want string }{
		{"neu", "- Entzogene Rechte gelten sofort\n- Neue App: Beispiel\n", "• Entzogene Rechte gelten sofort\n• Neue App: Beispiel"},
		{"neu, ein Punkt mit CRLF", "- Nur eins\r\n", "• Nur eins"},
		{"neu, höchstens fünf", "- 1\n- 2\n- 3\n- 4\n- 5\n- 6", "• 1\n• 2\n• 3\n• 4\n• 5"},
		{"neu, Markdown und Umbruch", "* **Fett:** `x_y` und\n  [Link](https://example.org/a)\n  - Unterpunkt\n    mehr\n\n- \n- Zwei", "• Fett: x_y und Link\n• Zwei"},
		{"neu, danach Anleitung", "- Eins\n\n### Installation\n\n- Stick einstecken", "• Eins"},
		{"einfacher Text", "Neu: alles besser", "Neu: alles besser"},
		{"einfacher Text, zwei Zeilen", "Neu: alles besser\n\nUnd schneller\n", "Neu: alles besser\nUnd schneller"},
		{"leer", " \r\n\n", ""},
		{"alt, mit Einleitung", oldBody("0.32.3", isoHint+
			"**Dritte Durchsicht: Entzogene Rechte gelten\nsofort.**\n\n### Sicherheit\n\n- **Netzlaufwerke:** Lang und\n  breit erklärt.\n\n### Bedienung\n\n- **Dateien:** Noch mehr."),
			"• Dritte Durchsicht: Entzogene Rechte gelten sofort."},
		{"alt, Einleitung direkt vor Liste", oldBody("0.32.3", "**Kurz** gesagt.\n- Punkt"), "• Kurz gesagt."},
		{"alt, nur Punkte", oldBody("0.32.3", isoHint+"### Technik\n\n- **Eins:** erster\n  Punkt\n- Zwei\n\nNicht getestet: Hardware."), "• Eins: erster Punkt\n• Zwei"},
		{"alt, mehrere Versionen", oldBody("0.32.3", "- Aktuell\n\n### Neu in v0.32.1\n\n- Früher"), "• Aktuell"},
		{"alt, ohne Testbericht", oldBody("0.32.3", "- Aktuell\n\n### Getestet\n\n- Browser"), "• Aktuell"},
		{"alt, nur Anleitung im Abschnitt", oldBody("0.32.3", "### Installation\n\n- ISO laden"), ""},
		{"alt, nur ISO-Hinweis", oldBody("0.32.3", isoHint), ""},
		{"alt, nur Anleitung", oldBody("0.32.3", ""), ""},
		{"alt, andere Version", oldBody("0.32.30", "**Gehört nicht hierher.**\n\n- Auch nicht"), ""},
		{"zu lang", "- " + long, "• " + strings.TrimSpace(strings.Repeat("Größe ", 33)) + " …"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := releaseNotes(c.body, "0.32.3")
			if got != c.want {
				t.Fatalf("Notizen = %q, erwartet %q", got, c.want)
			}
			for l := range strings.SplitSeq(got, "\n") {
				if n := utf8.RuneCountInString(l); n > maxNoteLen+2 || !utf8.ValidString(l) {
					t.Errorf("Zeile mit %d Zeichen: %q", n, l)
				}
			}
		})
	}
}

// Notizen gibt es nur, solange eine neuere Version verfügbar ist.
func TestUpdateNotesOnlyWhenAvailable(t *testing.T) {
	s, _, _, dir := newService(t)
	var tag, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(release{Tag: tag, Body: body, Assets: testAssets(tag)})
	}))
	defer srv.Close()
	u := NewUpdater(s, filepath.Join(dir, "updates"))
	u.API, u.Client = srv.URL, srv.Client()

	for _, c := range []struct {
		tag, body, notes string
		avail            bool
	}{
		{"v99.0.0", "- Eins\n- Zwei", "• Eins\n• Zwei", true},
		{"v99.0.1", oldBody("99.0.1", isoHint+"**Kurz gesagt.**\n\n- Lang"), "• Kurz gesagt.", true},
		{"v99.0.2", oldBody("99.0.2", ""), "", true},
		{"v99.0.3", "- Drei", "• Drei", true},
		{"v" + strings.TrimPrefix(s.Version, "v"), "- Schon installiert", "", false},
	} {
		tag, body = c.tag, c.body
		if err := u.Check(context.Background()); err != nil {
			t.Fatal(err)
		}
		if st := u.Status(); st.Notes != c.notes || st.Available != c.avail {
			t.Errorf("%s: verfügbar = %v, Notizen = %q, erwartet %v, %q", c.tag, st.Available, st.Notes, c.avail, c.notes)
		}
	}
}
