package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"oraos/internal/svc"
)

type homePreferences struct {
	Count       *int     `json:"count"`
	HideStopped *bool    `json:"hideStopped"`
	Favorites   []string `json:"favorites"`
	Stats       *bool    `json:"stats"`
	Sort        string   `json:"sort"`
}

func (v homePreferences) valid() bool {
	if v.Count == nil || v.HideStopped == nil || v.Stats == nil || v.Favorites == nil || len(v.Favorites) > 512 {
		return false
	}
	switch *v.Count {
	case 0, 3, 5, 10:
	default:
		return false
	}
	switch v.Sort {
	case "name:asc", "name:desc", "cpuPercent:asc", "cpuPercent:desc", "memoryBytes:asc", "memoryBytes:desc":
	default:
		return false
	}
	seen := make(map[string]bool)
	for _, id := range v.Favorites {
		if id == "" || len(id) > 128 || seen[id] || strings.TrimSpace(id) != id || strings.IndexFunc(id, unicode.IsControl) >= 0 {
			return false
		}
		seen[id] = true
	}
	return true
}

func (s *Server) handleHomePreferences(w http.ResponseWriter, r *http.Request) {
	key := "home.preferences." + strconv.FormatInt(mustSession(r).UserID, 10)
	var v homePreferences
	if r.Method == http.MethodPut {
		if !decodeJSON(w, r, &v) {
			return
		}
		if !v.valid() {
			s.writeErr(w, r, svc.Bad("preferences", "Bitte prüfe die Einstellungen der Startseite."))
			return
		}
		raw, _ := json.Marshal(v)
		if err := s.Store.SetSetting(r.Context(), key, string(raw)); err != nil {
			s.writeErr(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	raw, ok, err := s.Store.Setting(r.Context(), key)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	configured := ok && json.Unmarshal([]byte(raw), &v) == nil && v.valid()
	if !configured {
		count, off := 3, false
		v = homePreferences{Count: &count, HideStopped: &off, Favorites: []string{}, Stats: &off, Sort: "name:asc"}
	}
	writeJSON(w, http.StatusOK, struct {
		homePreferences
		Configured bool `json:"configured"`
	}{v, configured})
}
