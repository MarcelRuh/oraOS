package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

type homeWidget struct {
	ID       string `json:"id"`
	Position string `json:"position"`
	// Frei gewählte erste Spalte (0 bis 2). Fehlt sie, gilt der Standardplatz der Breite.
	Column *int `json:"column,omitempty"`
	// Numbers refer to 10px rows. An absent height keeps the old automatic sizing.
	Row    *int `json:"row,omitempty"`
	Height *int `json:"height,omitempty"`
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
		case "system", "apps", "vms", "lxc", "storage", "network", "launchpad", "shares",
			"transfers", "backup", "capacity":
		default:
			return false
		}
		last := 0 // letzte Spalte, in der die Karte noch ganz ins Raster passt
		switch item.Position {
		case "full", "hidden":
		case "left":
			last = 2
		case "right":
			last = 1
		default:
			return false
		}
		if item.Column != nil && (*item.Column < 0 || *item.Column > last) {
			return false
		}
		if item.Row != nil && (*item.Row < 0 || *item.Row > 9999) || item.Height != nil && (*item.Height < 12 || *item.Height > 200) {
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

// homeLayoutDTO nennt zusätzlich das Schreibtischprofil, zu dem die Karten gehören.
type homeLayoutDTO struct {
	homeLayout
	Workspace string `json:"workspace,omitempty"`
}

const (
	defaultWorkspace = "default"
	maxWorkspaces    = 12
)

// workspace ist ein persönliches Schreibtischprofil mit eigener Kartenanordnung.
type workspace struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"` // leer: noch nicht umbenanntes Standardprofil
	Widgets []homeWidget `json:"widgets"`
}

// workspaceSet enthält alle Profile einer Person. Ohne Profile gilt weiterhin
// die einzelne Anordnung unter homeLayoutKey.
type workspaceSet struct {
	Active string      `json:"active"`
	Items  []workspace `json:"items"`
}

type workspaceDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type workspacesDTO struct {
	Active string         `json:"active"`
	Items  []workspaceDTO `json:"items"`
}

// workspaceMu schützt Lesen und Schreiben der Profile als einen Schritt.
var workspaceMu sync.Mutex

func (v workspaceSet) index(id string) int {
	return slices.IndexFunc(v.Items, func(w workspace) bool { return w.ID == id })
}

func (v workspaceSet) dto() workspacesDTO {
	out := workspacesDTO{Active: v.Active, Items: make([]workspaceDTO, 0, len(v.Items))}
	for _, w := range v.Items {
		out.Items = append(out.Items, workspaceDTO{w.ID, w.Name})
	}
	return out
}

// taken vergleicht ohne Groß- und Kleinschreibung. Das unbenannte
// Standardprofil heißt in der Oberfläche „Standard“ oder „Default“.
func (v workspaceSet) taken(name, except string) bool {
	return slices.ContainsFunc(v.Items, func(w workspace) bool {
		if w.ID == except {
			return false
		}
		if w.Name == "" {
			return strings.EqualFold(name, "Standard") || strings.EqualFold(name, "Default")
		}
		return strings.EqualFold(w.Name, name)
	})
}

func workspacesKey(r *http.Request) string {
	return "home.workspaces." + strconv.FormatInt(mustSession(r).UserID, 10)
}

func (s *Server) readHomeLayout(r *http.Request) (homeLayout, error) {
	var layout homeLayout
	raw, _, err := s.Store.Setting(r.Context(), homeLayoutKey(r))
	if err == nil && (json.Unmarshal([]byte(raw), &layout) != nil || !layout.valid()) {
		layout.Widgets = []homeWidget{}
	}
	return layout, err
}

// readWorkspaces liefert eine leere Menge, wenn es keine lesbaren Profile gibt.
func (s *Server) readWorkspaces(r *http.Request) (workspaceSet, error) {
	raw, ok, err := s.Store.Setting(r.Context(), workspacesKey(r))
	if err != nil || !ok {
		return workspaceSet{}, err
	}
	var v workspaceSet
	if json.Unmarshal([]byte(raw), &v) != nil || v.index(defaultWorkspace) < 0 {
		return workspaceSet{}, nil
	}
	if v.index(v.Active) < 0 {
		v.Active = defaultWorkspace
	}
	for i, w := range v.Items {
		if !(homeLayout{w.Widgets}).valid() {
			v.Items[i].Widgets = []homeWidget{}
		}
	}
	return v, nil
}

func (s *Server) writeSettingJSON(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, key, string(raw))
}

func (s *Server) handleHomeLayout(w http.ResponseWriter, r *http.Request) {
	v, err := s.readWorkspaces(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if at := v.index(v.Active); at >= 0 {
		writeJSON(w, http.StatusOK, homeLayoutDTO{homeLayout{v.Items[at].Widgets}, v.Active})
		return
	}
	layout, err := s.readHomeLayout(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, homeLayoutDTO{homeLayout: layout})
}

// handleSetHomeLayout speichert in das genannte Profil. So landet eine
// Anordnung nicht im falschen, wenn ein anderes Gerät inzwischen umgeschaltet hat.
func (s *Server) handleSetHomeLayout(w http.ResponseWriter, r *http.Request) {
	var in homeLayoutDTO
	if !decodeJSON(w, r, &in) {
		return
	}
	if !in.valid() {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Ungültige Anordnung der Karten.")
		return
	}
	workspaceMu.Lock()
	defer workspaceMu.Unlock()
	v, err := s.readWorkspaces(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if in.Workspace == "" {
		in.Workspace = v.Active
	}
	if in.Workspace == "" {
		err = s.writeSettingJSON(r.Context(), homeLayoutKey(r), in.homeLayout)
	} else {
		at := v.index(in.Workspace)
		if at < 0 {
			writeError(w, http.StatusConflict, "workspace_gone", "Dieses Schreibtischprofil gibt es nicht mehr. Lade die Seite neu.")
			return
		}
		v.Items[at].Widgets = in.Widgets
		err = s.writeSettingJSON(r.Context(), workspacesKey(r), v)
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) handleWorkspaces(w http.ResponseWriter, r *http.Request) {
	v, err := s.readWorkspaces(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v.dto())
}

// changeWorkspaces liest, ändert und speichert die Profile. change schreibt
// bei einem Fehler selbst die Antwort und liefert false.
func (s *Server) changeWorkspaces(w http.ResponseWriter, r *http.Request, change func(*workspaceSet) bool) {
	workspaceMu.Lock()
	defer workspaceMu.Unlock()
	v, err := s.readWorkspaces(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if !change(&v) {
		return
	}
	if err := s.writeSettingJSON(r.Context(), workspacesKey(r), v); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v.dto())
}

// workspaceName liest den Namen aus der Anfrage und antwortet bei Fehlern selbst.
func workspaceName(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	var in struct {
		Name   string `json:"name"`
		Source string `json:"source,omitempty"`
	}
	if !decodeJSON(w, r, &in) {
		return "", "", false
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 40 || strings.ContainsFunc(name, unicode.IsControl) {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Gib dem Profil einen Namen mit höchstens 40 Zeichen.")
		return "", "", false
	}
	return name, in.Source, true
}

func workspaceTaken(w http.ResponseWriter) bool {
	writeError(w, http.StatusConflict, "workspace_name_taken", "Ein Profil mit diesem Namen gibt es schon.")
	return false
}

func workspaceUnknown(w http.ResponseWriter) bool {
	writeError(w, http.StatusNotFound, codeNotFound, "Dieses Schreibtischprofil gibt es nicht mehr.")
	return false
}

// handleCreateWorkspace legt ein Profil als Kopie des angezeigten an und schaltet um.
func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	name, source, ok := workspaceName(w, r)
	if !ok {
		return
	}
	s.changeWorkspaces(w, r, func(v *workspaceSet) bool {
		if len(v.Items) == 0 {
			layout, err := s.readHomeLayout(r)
			if err != nil {
				s.writeErr(w, r, err)
				return false
			}
			*v = workspaceSet{Active: defaultWorkspace, Items: []workspace{{ID: defaultWorkspace, Widgets: layout.Widgets}}}
		}
		if len(v.Items) >= maxWorkspaces {
			writeError(w, http.StatusConflict, "workspace_limit", "Mehr als 12 Profile sind nicht möglich.")
			return false
		}
		if v.taken(name, "") {
			return workspaceTaken(w)
		}
		if source == "" {
			source = v.Active
		}
		at := v.index(source)
		if at < 0 {
			return workspaceUnknown(w)
		}
		id := strings.ToLower(rand.Text()[:12])
		v.Items = append(v.Items, workspace{ID: id, Name: name, Widgets: slices.Clone(v.Items[at].Widgets)})
		v.Active = id
		return true
	})
}

func (s *Server) handleRenameWorkspace(w http.ResponseWriter, r *http.Request) {
	name, _, ok := workspaceName(w, r)
	if !ok {
		return
	}
	s.changeWorkspaces(w, r, func(v *workspaceSet) bool {
		at := v.index(r.PathValue("id"))
		if at < 0 {
			return workspaceUnknown(w)
		}
		if v.taken(name, v.Items[at].ID) {
			return workspaceTaken(w)
		}
		v.Items[at].Name = name
		return true
	})
}

func (s *Server) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	s.changeWorkspaces(w, r, func(v *workspaceSet) bool {
		at := v.index(r.PathValue("id"))
		if at < 0 {
			return workspaceUnknown(w)
		}
		if v.Items[at].ID == defaultWorkspace {
			writeError(w, http.StatusConflict, "workspace_default", "Das Standardprofil bleibt immer erhalten.")
			return false
		}
		if v.Active == v.Items[at].ID {
			v.Active = defaultWorkspace
		}
		v.Items = slices.Delete(v.Items, at, at+1)
		return true
	})
}

func (s *Server) handleActivateWorkspace(w http.ResponseWriter, r *http.Request) {
	s.changeWorkspaces(w, r, func(v *workspaceSet) bool {
		at := v.index(r.PathValue("id"))
		if at < 0 {
			return workspaceUnknown(w)
		}
		v.Active = v.Items[at].ID
		return true
	})
}
