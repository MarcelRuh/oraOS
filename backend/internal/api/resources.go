package api

import (
	"context"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"oraos/internal/apps"
	"oraos/internal/files"
	"oraos/internal/storage"
	"oraos/internal/svc"
	"oraos/internal/system"
)

// registerResources: Sparmodus, freie Kapazität, Startreihenfolge und
// Speicher der Apps, Umzug auf einen anderen Pool und die Dateisuche.
func (s *Server) registerResources() {
	s.handle("GET /api/v1/resources/saver", s.admin(s.handleSaver))
	s.handle("PUT /api/v1/resources/saver", s.admin(s.limited(s.writeLimit, s.handleSetSaver)))
	s.handle("GET /api/v1/resources/capacity", s.admin(s.handleCapacity))
	s.handle("GET /api/v1/resources/autostart", s.admin(s.handleAutostart))
	s.handle("PUT /api/v1/resources/autostart", s.admin(s.limited(s.writeLimit, s.handleSetAutostart)))
	// Beide lesen viele Ordner: eigene Grenze, damit Tippen in der Suche
	// keine anderen Anfragen der Sitzung aufbraucht.
	scans := newLimiter(60, time.Minute, s.Now)
	s.handle("GET /api/v1/resources/peers", s.admin(s.limited(newLimiter(30, time.Minute, s.Now), s.handlePeerRates)))
	s.handle("GET /api/v1/resources/storage", s.admin(s.limited(scans, s.handleAppStorage)))
	s.handle("GET /api/v1/resources/search", s.admin(s.limited(scans, s.handleFileSearch())))
	s.handle("GET /api/v1/apps/{id}/move", s.admin(s.handleMoveTargets))
	s.handle("POST /api/v1/apps/{id}/move", s.admin(s.limited(s.execLimit, s.handleMoveApp)))
}

func (s *Server) systemReady(w http.ResponseWriter) bool {
	if s.System == nil {
		unavailable(w)
		return false
	}
	return true
}

func (s *Server) handleSaver(w http.ResponseWriter, r *http.Request) {
	if !s.systemReady(w) {
		return
	}
	out, err := s.System.Saver(r.Context())
	s.reply(w, r, out, err)
}

func (s *Server) handleSetSaver(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled     *bool `json:"enabled"`
		LoadPercent *int  `json:"loadPercent"`
		Temperature *int  `json:"temperature"`
		MemoryMiB   *int  `json:"memoryMiB"`
	}
	if !s.systemReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil || in.LoadPercent == nil || in.Temperature == nil || in.MemoryMiB == nil {
		s.writeErr(w, r, incomplete())
		return
	}
	out, err := s.System.SetSaver(r.Context(), actorOf(r), system.SaverOptions{
		Enabled: *in.Enabled, LoadPercent: *in.LoadPercent, Temperature: *in.Temperature, MemoryMiB: *in.MemoryMiB})
	s.reply(w, r, out, err)
}

func (s *Server) handlePeerRates(w http.ResponseWriter, r *http.Request) {
	if !s.systemReady(w) {
		return
	}
	out, err := s.System.PeerRates(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	s.reply(w, r, out, err)
}

func (s *Server) handleCapacity(w http.ResponseWriter, r *http.Request) {
	if s.systemReady(w) {
		writeJSON(w, http.StatusOK, s.System.Capacity())
	}
}

func (s *Server) handleAutostart(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	out, err := s.Apps.Autostart(r.Context())
	s.reply(w, r, out, err)
}

func (s *Server) handleSetAutostart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled      *bool     `json:"enabled"`
		DelaySeconds *int      `json:"delaySeconds"`
		Order        *[]string `json:"order"`
		// Fehlt das Feld, bleiben die gespeicherten Voraussetzungen stehen.
		Dependencies map[string][]string `json:"dependencies"`
	}
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil || in.DelaySeconds == nil || in.Order == nil {
		s.writeErr(w, r, incomplete())
		return
	}
	out, err := s.Apps.SetAutostart(r.Context(), actorOf(r), apps.AutostartOptions{
		Enabled: *in.Enabled, DelaySeconds: *in.DelaySeconds, Order: *in.Order, Dependencies: in.Dependencies})
	s.reply(w, r, out, err)
}

func (s *Server) handleAppStorage(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	out, err := s.Apps.StorageUsage(r.Context())
	s.reply(w, r, out, err)
}

func (s *Server) handleMoveTargets(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	out, err := s.Apps.MoveTargets(r.Context(), actorOf(r), r.PathValue("id"))
	s.reply(w, r, out, err)
}

func (s *Server) handleMoveApp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		// Leer heißt Systemplatte, deshalb muss das Feld angegeben sein.
		Pool *string `json:"pool"`
	}
	if !s.appsReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	if in.Pool == nil {
		s.writeErr(w, r, incomplete())
		return
	}
	s.jobAccepted(w, r)(s.Apps.MoveApp(r.Context(), actorOf(r), r.PathValue("id"), *in.Pool))
}

func incomplete() error {
	return svc.Bad("missing_field", "Bitte alle Einstellungen angeben.")
}

func (s *Server) reply(w http.ResponseWriter, r *http.Request, out any, err error) {
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

/* ---------------------------------------------------------------- Dateisuche */

// Grenzen der Suche: genug für „wo liegt die Datei“, ohne auf einem
// Raspberry Pi mit vielen kleinen Dateien minutenlang zu lesen.
const (
	searchHits = 30
	searchDirs = 3000
	searchTime = 4 * time.Second
	searchMax  = 100 // Zeichen
)

type fileHit struct {
	Path string `json:"path"`
	files.Entry
}

type fileSearch struct {
	Items []fileHit `json:"items"`
	// Truncated: nicht alle Ordner durchsucht oder mehr Treffer als angezeigt.
	Truncated bool `json:"truncated"`
}

// handleFileSearch sucht nach Dateinamen. Es läuft immer nur eine Suche: Wer
// weitertippt, bricht die vorige ab, statt die Platte doppelt zu beschäftigen.
func (s *Server) handleFileSearch() http.HandlerFunc {
	turn := make(chan struct{}, 1)
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.filesReady(w) {
			return
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if n := utf8.RuneCountInString(q); n < 2 || n > searchMax || !utf8.ValidString(q) {
			s.writeErr(w, r, svc.Bad("invalid_query", "Bitte 2 bis 100 Zeichen eingeben."))
			return
		}
		select {
		case turn <- struct{}{}:
			defer func() { <-turn }()
		case <-r.Context().Done():
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), searchTime)
		defer cancel()
		out, err := searchFiles(ctx, s.Files, q)
		s.reply(w, r, out, err)
	}
}

// searchFiles geht Ebene für Ebene vor: Treffer nah am Hauptordner zuerst.
// Gelesen wird über das Dateien-Modul, damit dessen Grenzen auch hier gelten
// (Papierkorb, nicht eingehängte Speicher, Links nach außen).
func searchFiles(ctx context.Context, src *files.Service, q string) (fileSearch, error) {
	out := fileSearch{Items: []fileHit{}}
	view := &files.Service{SystemRoot: src.SystemRoot, LegacyRoot: src.LegacyRoot, HostPath: src.HostPath, Log: src.Log}
	if src.Datasets != nil {
		// Einmal lesen statt für jeden Ordner („zfs list“ dauert).
		ds, err := src.Datasets(ctx)
		if err == nil {
			view.Datasets = func(context.Context) ([]storage.Dataset, error) { return ds, nil }
		}
	}
	roots, err := view.Roots(ctx)
	if err != nil {
		return out, err
	}
	words := strings.Fields(strings.ToLower(q))
	var queue []string
	for _, root := range roots {
		queue = append(queue, root.Path)
	}
	for read := 0; len(queue) > 0; read++ {
		if read >= searchDirs || ctx.Err() != nil {
			out.Truncated = true
			break
		}
		dir := queue[0]
		queue = queue[1:]
		list, err := view.List(ctx, dir)
		if err != nil {
			continue // inzwischen gelöscht oder nicht lesbar
		}
		out.Truncated = out.Truncated || list.Truncated
		for _, e := range list.Entries {
			p := path.Join(dir, e.Name)
			if matches(strings.ToLower(e.Name), words) {
				if len(out.Items) == searchHits {
					out.Truncated = true
					return out, nil
				}
				out.Items = append(out.Items, fileHit{Path: p, Entry: e})
			}
			// Links nicht folgen: Sie könnten im Kreis führen.
			if e.Kind == files.KindDir && !e.Link && len(queue) < 4*searchDirs {
				queue = append(queue, p)
			}
		}
	}
	return out, nil
}

func matches(name string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(name, w) {
			return false
		}
	}
	return true
}
