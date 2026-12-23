package api

import (
	"encoding/json"
	"net/http"
	"strconv"
)

type homeWidget struct {
	ID       string `json:"id"`
	Position string `json:"position"`
}

type homeLayout struct {
	Widgets []homeWidget `json:"widgets"`
}

// Nur die Anordnung speichern. Welche Karten Daten abrufen dürfen, hängt
// weiterhin von der aktuellen Rolle ab, auch nach einem Rollenwechsel.
func (l homeLayout) valid() bool {
	if l.Widgets == nil {
		return false
	}
	seen := make(map[string]bool)
	for _, item := range l.Widgets {
		switch item.ID {
		case "system", "apps", "vms", "lxc", "storage", "network", "launchpad", "shares":
		default:
			return false
		}
		switch item.Position {
		case "full", "left", "right", "hidden":
		default:
			return false
		}
		if seen[item.ID] {
			return false
		}
		seen[item.ID] = true
	}
	return true
}

func homeLayoutKey(r *http.Request) string {
	return "home.layout." + strconv.FormatInt(mustSession(r).UserID, 10)
}

func (s *Server) handleHomeLayout(w http.ResponseWriter, r *http.Request) {
	raw, _, err := s.Store.Setting(r.Context(), homeLayoutKey(r))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var layout homeLayout
	if json.Unmarshal([]byte(raw), &layout) != nil || !layout.valid() {
		layout.Widgets = []homeWidget{}
	}
	writeJSON(w, http.StatusOK, layout)
}

func (s *Server) handleSetHomeLayout(w http.ResponseWriter, r *http.Request) {
	var layout homeLayout
	if !decodeJSON(w, r, &layout) {
		return
	}
	if !layout.valid() {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Ungültige Anordnung der Karten.")
		return
	}
	raw, err := json.Marshal(layout)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if err := s.Store.SetSetting(r.Context(), homeLayoutKey(r), string(raw)); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, layout)
}
