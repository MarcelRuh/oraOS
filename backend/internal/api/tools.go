package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/files"
	"oraos/internal/svc"
	"oraos/internal/system"
)

// registerTools: Werkzeuge des Dateimanagers (Ordnergrößen, große Dateien,
// Duplikate, Vergleich, Mehrfachumbenennen) sowie Ungenutztes und
// Verbrauchsvergleich der Apps.
func (s *Server) registerTools() {
	// Alle lesen viel: eigene Grenze, wie bei der Dateisuche.
	scans := newLimiter(30, time.Minute, s.Now)
	s.handle("GET /api/v1/resources/unused", s.admin(s.limited(scans, s.handleUnused)))
	s.handle("GET /api/v1/resources/compare", s.admin(s.limited(scans, s.handleUsageCompare())))
	s.handle("GET /api/v1/files/tools/sizes", s.fileAdmin(s.limited(scans, s.handleFolderSizes)))
	s.handle("GET /api/v1/files/tools/large", s.fileAdmin(s.limited(scans, s.handleLargeFiles)))
	s.handle("POST /api/v1/files/tools/duplicates", s.fileAdmin(s.limited(scans, s.handleDuplicates)))
	s.handle("POST /api/v1/files/tools/compare", s.fileAdmin(s.limited(scans, s.handleCompareFiles)))
	// Die Vorschau folgt dem Tippen.
	previews := newLimiter(120, time.Minute, s.Now)
	s.handle("POST /api/v1/files/tools/rename/preview", s.fileAdmin(s.limited(previews, s.handleRenamePreview)))
	s.handle("POST /api/v1/files/tools/rename", s.fileAdmin(s.limited(s.writeLimit, s.handleRenameMany)))
}

// GET /resources/unused
func (s *Server) handleUnused(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	vmCopyDeadline(w)
	out, err := s.Apps.Unused(r.Context(), actorOf(r))
	s.reply(w, r, out, err)
}

const (
	usageSources  = 100 // so viele Quellen vergleicht oraOS höchstens
	usageCacheFor = 5 * time.Minute
)

// UsageWindow ist der Verbrauch in einem Zeitraum (nil: nicht gemessen).
type UsageWindow struct {
	Days    int      `json:"days"`
	Samples int      `json:"samples"`
	CPUAvg  *float64 `json:"cpuAvg"`
	CPUPeak *float64 `json:"cpuPeak"`
	RAMAvg  *float64 `json:"ramAvg"`
	RAMPeak *float64 `json:"ramPeak"`
}

// UsageCompared vergleicht eine Quelle über 1, 7 und 30 Tage.
type UsageCompared struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Windows []UsageWindow `json:"windows"`
}

// UsageComparison ist die Antwort des Vergleichs.
type UsageComparison struct {
	At      int64           `json:"at"`
	Limited bool            `json:"limited"`
	Items   []UsageCompared `json:"items"`
}

// usageWindows fasst Tageswerte (jüngster zuerst) zu Zeiträumen zusammen.
// Durchschnitte sind nach der Zahl der Messungen gewichtet.
func usageWindows(day func(k int) (system.UsageSummary, error)) ([]UsageWindow, error) {
	out := make([]UsageWindow, 0, 3)
	var w UsageWindow
	var cpuSum, ramSum float64
	var cpuN, ramN int
	add := func(sum *float64, n *int, avg *float64, samples int) *float64 {
		if avg != nil {
			*sum += *avg * float64(samples)
			*n += samples
		}
		if *n == 0 {
			return nil
		}
		v := *sum / float64(*n)
		return &v
	}
	peak := func(a, b *float64) *float64 {
		if a == nil || b != nil && *b > *a {
			return b
		}
		return a
	}
	for k := range 30 {
		d, err := day(k)
		if err != nil {
			return nil, err
		}
		w.Days = k + 1
		w.Samples += d.Samples
		w.CPUAvg, w.RAMAvg = add(&cpuSum, &cpuN, d.CPUAvg, d.Samples), add(&ramSum, &ramN, d.RAMAvg, d.Samples)
		w.CPUPeak, w.RAMPeak = peak(w.CPUPeak, d.CPUPeak), peak(w.RAMPeak, d.RAMPeak)
		if w.Days == 1 || w.Days == 7 || w.Days == 30 {
			out = append(out, w)
		}
	}
	return out, nil
}

func (s *Server) compareUsage(ctx context.Context, now time.Time) (UsageComparison, error) {
	out := UsageComparison{At: now.Unix(), Items: []UsageCompared{}}
	h := s.System.History
	list, err := h.Series(ctx, now, 30, "host")
	if err != nil {
		return out, err
	}
	for i, src := range list.Sources {
		if i == usageSources {
			out.Limited = true
			break
		}
		w, err := usageWindows(func(k int) (system.UsageSummary, error) {
			return h.Summary(ctx, now.Add(-time.Duration(k)*24*time.Hour), src.ID)
		})
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, UsageCompared{ID: src.ID, Name: src.Name, Windows: w})
	}
	return out, nil
}

// GET /resources/compare
func (s *Server) handleUsageCompare() http.HandlerFunc {
	var mu sync.Mutex
	var last *UsageComparison
	return func(w http.ResponseWriter, r *http.Request) {
		if s.System == nil || s.System.History == nil {
			unavailable(w)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		now := s.Now()
		// Auch eine zurückgestellte Uhr verwirft das Ergebnis.
		if last == nil || now.Unix() < last.At || now.Unix()-last.At >= int64(usageCacheFor/time.Second) {
			v, err := s.compareUsage(r.Context(), now)
			if err != nil {
				s.writeErr(w, r, err)
				return
			}
			last = &v
		}
		writeJSON(w, http.StatusOK, last)
	}
}

// GET /files/tools/sizes?path=
func (s *Server) handleFolderSizes(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	vmCopyDeadline(w)
	out, err := s.Files.FolderSizes(r.Context(), r.URL.Query().Get("path"))
	s.reply(w, r, out, err)
}

// GET /files/tools/large?path=&minBytes=&days=
func (s *Server) handleLargeFiles(w http.ResponseWriter, r *http.Request) {
	if !s.filesReady(w) {
		return
	}
	q := r.URL.Query()
	var bytes int64
	var days int
	var err error
	if v := q.Get("minBytes"); v != "" {
		bytes, err = strconv.ParseInt(v, 10, 64)
	}
	if v := q.Get("days"); v != "" && err == nil {
		days, err = strconv.Atoi(v)
	}
	if err != nil {
		s.writeErr(w, r, svc.Bad("invalid_filter", "Ungültige Größe oder Zahl der Tage."))
		return
	}
	vmCopyDeadline(w)
	out, err := s.Files.LargeFiles(r.Context(), q.Get("path"), bytes, days)
	s.reply(w, r, out, err)
}

// POST /files/tools/duplicates
func (s *Server) handleDuplicates(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path     string `json:"path"`
		MinBytes int64  `json:"minBytes"`
	}
	if !s.filesReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	vmCopyDeadline(w)
	out, err := s.Files.FindDuplicates(r.Context(), in.Path, in.MinBytes)
	s.reply(w, r, out, err)
}

// POST /files/tools/compare
func (s *Server) handleCompareFiles(w http.ResponseWriter, r *http.Request) {
	var in struct {
		A string `json:"a"`
		B string `json:"b"`
	}
	if !s.filesReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	vmCopyDeadline(w)
	out, err := s.Files.Compare(r.Context(), in.A, in.B)
	s.reply(w, r, out, err)
}

// renameInput: Ordner und Namen getrennt, damit auch viele Einträge in eine
// Anfrage passen.
type renameInput struct {
	Folder string           `json:"folder"`
	Names  []string         `json:"names"`
	Rule   files.RenameRule `json:"rule"`
	Token  string           `json:"token"`
}

func (in renameInput) paths() []string {
	folder := strings.TrimSuffix(in.Folder, "/")
	out := make([]string, len(in.Names))
	for i, n := range in.Names {
		out[i] = folder + "/" + n
	}
	return out
}

// POST /files/tools/rename/preview
func (s *Server) handleRenamePreview(w http.ResponseWriter, r *http.Request) {
	var in renameInput
	if !s.filesReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	out, err := s.Files.PreviewRename(r.Context(), in.paths(), in.Rule)
	s.reply(w, r, out, err)
}

// POST /files/tools/rename
func (s *Server) handleRenameMany(w http.ResponseWriter, r *http.Request) {
	var in renameInput
	if !s.filesReady(w) || !decodeJSON(w, r, &in) {
		return
	}
	// Ein geschlossener Browser bricht das Umbenennen nicht mittendrin ab.
	ctx := context.WithoutCancel(r.Context())
	done, err := s.Files.RenameMany(ctx, actorOf(r), in.paths(), in.Rule, in.Token)
	// Auch nach rename_partial: Was umbenannt blieb, behält seinen Favoriten.
	s.moveRenamedFavorites(ctx, mustSession(r).UserID, done)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": done})
}

// moveRenamedFavorites zieht die Favoriten nach. Ist ein neuer Name der alte
// eines anderen Eintrags (Kette oder Tausch), geht es über einen Zwischennamen,
// sonst würde ein Favorit doppelt verschoben.
func (s *Server) moveRenamedFavorites(ctx context.Context, user int64, done []files.Renamed) {
	from := map[string]bool{}
	for _, d := range done {
		from[d.From] = true
	}
	var later []files.Renamed
	for i, d := range done {
		to := d.To
		if from[to] {
			to = d.From + ".umbenennen-" + strconv.Itoa(i)
			later = append(later, files.Renamed{From: to, To: d.To})
		}
		s.Files.MoveFavorites(ctx, user, d.From, to)
	}
	for _, d := range later {
		s.Files.MoveFavorites(ctx, user, d.From, d.To)
	}
}
