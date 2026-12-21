package api

import (
	"encoding/json"
	"net/http"
	"net/url"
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

// Eigene Links auf der Startseite („App hinzufügen“ → „Link hinzufügen“).
// Auch sie gehören dem jeweiligen Benutzer; als Kachel erscheinen sie unter
// dem Schlüssel "link:<id>" und lassen sich wie Apps verschieben.
const (
	homeLinksKey     = "home.links."
	maxHomeLinks     = 100
	maxHomeLinkName  = 60
	maxHomeLinkURL   = 2000
	maxHomeLinkIDLen = 40
)

type homeLinkDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

type homeLinksDTO struct {
	Links []homeLinkDTO `json:"links"`
}

// GET /home/links
func (s *Server) handleHomeLinks(w http.ResponseWriter, r *http.Request) {
	out := homeLinksDTO{Links: []homeLinkDTO{}}
	key := homeLinksKey + strconv.FormatInt(mustSession(r).UserID, 10)
	raw, ok, err := s.Store.Setting(r.Context(), key)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if ok && raw != "" {
		var saved []homeLinkDTO
		if json.Unmarshal([]byte(raw), &saved) == nil && validHomeLinks(saved) == "" {
			out.Links = saved
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// PUT /home/links – ersetzt die ganze Liste.
func (s *Server) handleSetHomeLinks(w http.ResponseWriter, r *http.Request) {
	var req homeLinksDTO
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Links == nil {
		req.Links = []homeLinkDTO{}
	}
	for i := range req.Links {
		req.Links[i].Name = strings.TrimSpace(req.Links[i].Name)
		req.Links[i].URL = strings.TrimSpace(req.Links[i].URL)
	}
	if msg := validHomeLinks(req.Links); msg != "" {
		writeError(w, http.StatusBadRequest, codeBadRequest, msg)
		return
	}
	raw, err := json.Marshal(req.Links)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	key := homeLinksKey + strconv.FormatInt(mustSession(r).UserID, 10)
	if err := s.Store.SetSetting(r.Context(), key, string(raw)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

// validHomeLinks prüft die Links und liefert bei einem Fehler die Meldung.
// Erlaubt sind nur http- und https-Adressen mit Host – kein javascript:,
// data: oder file:.
func validHomeLinks(links []homeLinkDTO) string {
	if len(links) > maxHomeLinks {
		return "Höchstens " + strconv.Itoa(maxHomeLinks) + " Links."
	}
	seen := make(map[string]struct{}, len(links))
	for _, l := range links {
		if l.ID == "" || len(l.ID) > maxHomeLinkIDLen || strings.ContainsFunc(l.ID, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
		}) {
			return "Ungültige Link-ID."
		}
		if _, dup := seen[l.ID]; dup {
			return "Jede Link-ID darf nur einmal vorkommen."
		}
		seen[l.ID] = struct{}{}
		if l.Name == "" || utf8.RuneCountInString(l.Name) > maxHomeLinkName || !utf8.ValidString(l.Name) ||
			strings.ContainsFunc(l.Name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return "Der Name fehlt oder ist zu lang (höchstens " + strconv.Itoa(maxHomeLinkName) + " Zeichen)."
		}
		if !validLinkURL(l.URL) {
			return "Bitte eine vollständige Adresse mit http:// oder https:// angeben."
		}
	}
	return ""
}

func validLinkURL(raw string) bool {
	if raw == "" || len(raw) > maxHomeLinkURL || strings.ContainsFunc(raw, func(r rune) bool { return r <= 0x20 || r == 0x7f }) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// Dock (Taskleiste) – welche Programme und Apps angeheftet sind, pro Benutzer.
// "Nicht gesetzt" (Standard-Dock) unterscheidet sich von einer leeren Liste:
// DELETE stellt den Standard wieder her, PUT mit [] heißt „nichts angeheftet“.
const (
	homeDockKey = "home.dock."
	maxHomeDock = 60
)

type homeDockDTO struct {
	Custom bool     `json:"custom"`
	Keys   []string `json:"keys"`
}

type homeDockReq struct {
	Keys []string `json:"keys"`
}

// GET /home/dock
func (s *Server) handleHomeDock(w http.ResponseWriter, r *http.Request) {
	out := homeDockDTO{Keys: []string{}}
	key := homeDockKey + strconv.FormatInt(mustSession(r).UserID, 10)
	raw, ok, err := s.Store.Setting(r.Context(), key)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if ok && raw != "" {
		var saved []string
		if json.Unmarshal([]byte(raw), &saved) == nil && validHomeDock(saved) == "" {
			out.Custom = true
			out.Keys = saved
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// PUT /home/dock – speichert die angehefteten Einträge in dieser Reihenfolge.
func (s *Server) handleSetHomeDock(w http.ResponseWriter, r *http.Request) {
	var req homeDockReq
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Keys == nil {
		req.Keys = []string{}
	}
	if msg := validHomeDock(req.Keys); msg != "" {
		writeError(w, http.StatusBadRequest, codeBadRequest, msg)
		return
	}
	raw, err := json.Marshal(req.Keys)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	key := homeDockKey + strconv.FormatInt(mustSession(r).UserID, 10)
	if err := s.Store.SetSetting(r.Context(), key, string(raw)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, homeDockDTO{Custom: true, Keys: req.Keys})
}

// DELETE /home/dock – zurück zum Standard-Dock.
func (s *Server) handleResetHomeDock(w http.ResponseWriter, r *http.Request) {
	key := homeDockKey + strconv.FormatInt(mustSession(r).UserID, 10)
	if err := s.Store.SetSetting(r.Context(), key, ""); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, homeDockDTO{Keys: []string{}})
}

func validHomeDock(keys []string) string {
	if len(keys) > maxHomeDock {
		return "Höchstens " + strconv.Itoa(maxHomeDock) + " Einträge im Dock."
	}
	return validHomeOrder(keys)
}

// Ordner auf der Startseite. Ein Ordner erscheint in der Reihenfolge als
// "folder:<id>" und enthält Kachel-Schlüssel ("app:…", "link:…"). Jeder
// Schlüssel darf in höchstens einem Ordner stecken; Ordner in Ordnern gibt es nicht.
const (
	homeFoldersKey     = "home.folders."
	maxHomeFolders     = 50
	maxHomeFolderItems = 200
	maxHomeFolderName  = 40
)

type homeFolderDTO struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Items []string `json:"items"`
}

type homeFoldersDTO struct {
	Folders []homeFolderDTO `json:"folders"`
}

// GET /home/folders
func (s *Server) handleHomeFolders(w http.ResponseWriter, r *http.Request) {
	out := homeFoldersDTO{Folders: []homeFolderDTO{}}
	key := homeFoldersKey + strconv.FormatInt(mustSession(r).UserID, 10)
	raw, ok, err := s.Store.Setting(r.Context(), key)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if ok && raw != "" {
		var saved []homeFolderDTO
		if json.Unmarshal([]byte(raw), &saved) == nil && validHomeFolders(saved) == "" {
			out.Folders = saved
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// PUT /home/folders – ersetzt alle Ordner.
func (s *Server) handleSetHomeFolders(w http.ResponseWriter, r *http.Request) {
	var req homeFoldersDTO
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Folders == nil {
		req.Folders = []homeFolderDTO{}
	}
	for i := range req.Folders {
		req.Folders[i].Name = strings.TrimSpace(req.Folders[i].Name)
		if req.Folders[i].Items == nil {
			req.Folders[i].Items = []string{}
		}
	}
	if msg := validHomeFolders(req.Folders); msg != "" {
		writeError(w, http.StatusBadRequest, codeBadRequest, msg)
		return
	}
	raw, err := json.Marshal(req.Folders)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	key := homeFoldersKey + strconv.FormatInt(mustSession(r).UserID, 10)
	if err := s.Store.SetSetting(r.Context(), key, string(raw)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func validHomeFolders(folders []homeFolderDTO) string {
	if len(folders) > maxHomeFolders {
		return "Höchstens " + strconv.Itoa(maxHomeFolders) + " Ordner."
	}
	ids := make(map[string]struct{}, len(folders))
	used := map[string]struct{}{}
	for _, f := range folders {
		if f.ID == "" || len(f.ID) > maxHomeLinkIDLen || strings.ContainsFunc(f.ID, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
		}) {
			return "Ungültige Ordner-ID."
		}
		if _, dup := ids[f.ID]; dup {
			return "Jede Ordner-ID darf nur einmal vorkommen."
		}
		ids[f.ID] = struct{}{}
		if f.Name == "" || utf8.RuneCountInString(f.Name) > maxHomeFolderName || !utf8.ValidString(f.Name) ||
			strings.ContainsFunc(f.Name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return "Der Ordnername fehlt oder ist zu lang (höchstens " + strconv.Itoa(maxHomeFolderName) + " Zeichen)."
		}
		if len(f.Items) > maxHomeFolderItems {
			return "Zu viele Einträge in einem Ordner."
		}
		if msg := validHomeOrder(f.Items); msg != "" {
			return msg
		}
		for _, k := range f.Items {
			if strings.HasPrefix(k, "folder:") {
				return "Ordner können keine Ordner enthalten."
			}
			if _, dup := used[k]; dup {
				return "Eine Kachel kann nur in einem Ordner liegen."
			}
			used[k] = struct{}{}
		}
	}
	return ""
}
