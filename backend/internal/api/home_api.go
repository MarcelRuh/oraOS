package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Reihenfolge der Kacheln unter „Programme & Apps“ auf der Startseite. Jeder
// Benutzer hat seine eigene. Gespeichert werden nur Schlüssel wie
// "sys:/files" oder "app:jellyfin"; was davon gerade sichtbar ist, entscheidet
// die Oberfläche (neue Apps hängt sie hinten an, entfernte überspringt sie).
const (
	homeOrderKey  = "home.order."
	maxHomeOrder  = 500
	maxHomeKeyLen = 200
)

type homeOrderDTO struct {
	Order []string `json:"order"`
}

// GET /home/order
func (s *Server) handleHomeOrder(w http.ResponseWriter, r *http.Request) {
	out := homeOrderDTO{Order: []string{}}
	key := homeOrderKey + strconv.FormatInt(mustSession(r).UserID, 10)
	raw, ok, err := s.Store.Setting(r.Context(), key)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if ok && raw != "" {
		var saved []string
		if json.Unmarshal([]byte(raw), &saved) == nil && validHomeOrder(saved) == "" {
			out.Order = saved
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// PUT /home/order – eine leere Liste stellt die Standardreihenfolge wieder her.
func (s *Server) handleSetHomeOrder(w http.ResponseWriter, r *http.Request) {
	var req homeOrderDTO
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Order == nil {
		req.Order = []string{}
	}
	if msg := validHomeOrder(req.Order); msg != "" {
		writeError(w, http.StatusBadRequest, codeBadRequest, msg)
		return
	}
	raw, err := json.Marshal(req.Order)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	key := homeOrderKey + strconv.FormatInt(mustSession(r).UserID, 10)
	if err := s.Store.SetSetting(r.Context(), key, string(raw)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

// validHomeOrder prüft die Liste und liefert bei einem Fehler die Meldung.
func validHomeOrder(order []string) string {
	if len(order) > maxHomeOrder {
		return "Höchstens " + strconv.Itoa(maxHomeOrder) + " Einträge."
	}
	seen := make(map[string]struct{}, len(order))
	for _, k := range order {
		if k == "" || len(k) > maxHomeKeyLen || !utf8.ValidString(k) ||
			strings.ContainsFunc(k, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return "Ungültiger Eintrag in der Reihenfolge."
		}
		if _, dup := seen[k]; dup {
			return "Jeder Eintrag darf nur einmal vorkommen."
		}
		seen[k] = struct{}{}
	}
	return ""
}
