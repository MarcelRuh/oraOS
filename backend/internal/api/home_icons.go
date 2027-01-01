package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Eigene Bilder für Kacheln auf der Startseite (Apps und Links), pro Benutzer.
// Die Oberfläche verkleinert das gewählte Bild vorher (128 px) und schickt es
// als data:-Adresse; gespeichert wird eine Zuordnung Schlüssel → Bild, z. B.
// "app:jellyfin" oder "link:<id>". Erlaubt sind nur PNG, JPEG und WebP – der
// Inhalt wird am Dateikopf geprüft, SVG (Skripte) ist ausgeschlossen.
const (
	homeIconsKey     = "home.icons."
	maxHomeIcons     = 120
	maxHomeIconBytes = 40 << 10 // nach dem Dekodieren
	maxHomeIconsAll  = 2 << 20  // alle Bilder zusammen (base64)
)

var (
	homeIconKeyRe = regexp.MustCompile(`^(app|link):[A-Za-z0-9_-]{1,64}$`)
	homeIconTypes = map[string]string{"image/png": "png", "image/jpeg": "jpeg", "image/webp": "webp"}
	homeIconsMu   sync.Mutex
)

type homeIconsDTO struct {
	Icons map[string]string `json:"icons"`
}

type homeIconReq struct {
	Key   string `json:"key"`
	Image string `json:"image"` // leer = eigenes Bild entfernen
}

func homeIconsSetting(r *http.Request) string {
	return homeIconsKey + strconv.FormatInt(mustSession(r).UserID, 10)
}

// loadHomeIcons liest die gespeicherten Bilder; Ungültiges fällt weg.
func (s *Server) loadHomeIcons(r *http.Request) (map[string]string, error) {
	out := map[string]string{}
	raw, ok, err := s.Store.Setting(r.Context(), homeIconsSetting(r))
	if err != nil || !ok || raw == "" {
		return out, err
	}
	var saved map[string]string
	if json.Unmarshal([]byte(raw), &saved) != nil {
		return out, nil
	}
	for k, v := range saved {
		if homeIconKeyRe.MatchString(k) && validHomeIcon(v) == "" {
			out[k] = v
		}
	}
	return out, nil
}

// GET /home/icons
func (s *Server) handleHomeIcons(w http.ResponseWriter, r *http.Request) {
	icons, err := s.loadHomeIcons(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, homeIconsDTO{Icons: icons})
}

// POST /home/icons/fetch – einmalige Vorschau ohne Änderung der Kachel.
func (s *Server) handleFetchHomeIcon(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	select {
	case s.iconSlots <- struct{}{}:
		defer func() { <-s.iconSlots }()
	default:
		writeRateLimited(w, 1)
		return
	}
	data, mime, err := s.Apps.FetchHomeIcon(r.Context(), req.URL)
	if err != nil {
		// Fehler des HTTP-Clients können die Adresse samt Zugangsdaten enthalten.
		writeError(w, http.StatusBadRequest, codeBadRequest, "Bild konnte nicht geladen werden. Bitte eine öffentliche HTTPS-Adresse für PNG, JPEG, GIF oder WebP bis 5 MiB verwenden.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"image": "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data),
	})
}

// PUT /home/icons – setzt oder entfernt das Bild einer Kachel.
func (s *Server) handleSetHomeIcon(w http.ResponseWriter, r *http.Request) {
	var req homeIconReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if !homeIconKeyRe.MatchString(req.Key) {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Ungültige Kachel.")
		return
	}
	homeIconsMu.Lock()
	defer homeIconsMu.Unlock()
	icons, err := s.loadHomeIcons(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if msg := setHomeIcon(icons, req.Key, req.Image); msg != "" {
		writeError(w, http.StatusBadRequest, codeBadRequest, msg)
		return
	}
	raw, err := json.Marshal(icons)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if err := s.Store.SetSetting(r.Context(), homeIconsSetting(r), string(raw)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, homeIconsDTO{Icons: icons})
}

// setHomeIcon prüft Bild und gemeinsame Größenlimits für App- und Link-Kacheln.
func setHomeIcon(icons map[string]string, key, image string) string {
	if image == "" {
		delete(icons, key)
		return ""
	}
	if msg := validHomeIcon(image); msg != "" {
		return msg
	}
	if _, has := icons[key]; !has && len(icons) >= maxHomeIcons {
		return "Höchstens " + strconv.Itoa(maxHomeIcons) + " eigene Bilder."
	}
	total := len(image) - len(icons[key])
	for _, v := range icons {
		total += len(v)
	}
	if total > maxHomeIconsAll {
		return "Zu viele eigene Bilder – bitte erst alte entfernen."
	}
	icons[key] = image
	return ""
}

// validHomeIcon prüft eine data:-Adresse und liefert bei einem Fehler die Meldung.
func validHomeIcon(v string) string {
	const bad = "Bitte ein Bild als PNG, JPEG oder WebP wählen."
	head, b64, ok := strings.Cut(v, ",")
	if !ok || !strings.HasPrefix(head, "data:") || !strings.HasSuffix(head, ";base64") {
		return bad
	}
	mime := strings.TrimSuffix(strings.TrimPrefix(head, "data:"), ";base64")
	if _, ok := homeIconTypes[mime]; !ok {
		return bad
	}
	if base64.StdEncoding.DecodedLen(len(b64)) > maxHomeIconBytes+3 {
		return "Das Bild ist zu groß."
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(data) == 0 {
		return bad
	}
	if len(data) > maxHomeIconBytes {
		return "Das Bild ist zu groß."
	}
	if sniffHomeIcon(data) != mime {
		return bad
	}
	return ""
}

func sniffHomeIcon(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		return "image/jpeg"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}
