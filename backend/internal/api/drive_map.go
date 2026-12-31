package api

import (
	"context"
	"net/http"
	"path"

	"oraos/internal/files"
	"oraos/internal/storage"
	"oraos/internal/sysexec"
)

// reliableSpan: Erst ab zwei Wochen Messreihe gilt die Prognose als belastbar.
const reliableSpan = 14 * daySeconds

type driveMapDTO struct {
	Disks []storage.DriveStatus `json:"disks"`
	Pools []poolForecast        `json:"pools"`
	// Sicherungsplatten und Netzlaufwerke der Sicherungspläne
	Backups []backupForecast `json:"backups"`
}

type spacePoint struct {
	At        int64  `json:"at"`
	UsedBytes uint64 `json:"usedBytes"`
}

// poolForecast ist die Platzprognose eines Speicherpools.
type poolForecast struct {
	Name       string       `json:"name"`
	TotalBytes uint64       `json:"totalBytes"`
	FreeBytes  uint64       `json:"freeBytes"`
	Samples    int          `json:"samples"`
	SpanDays   int          `json:"spanDays"`
	State      string       `json:"state"` // collecting, stable, growing oder full
	Days       *int         `json:"days,omitempty"`
	Reliable   bool         `json:"reliable"`
	Points     []spacePoint `json:"points"`
}

func (s *Server) driveMapRoutes() {
	s.handle("GET /api/v1/storage/drive-map", s.admin(s.handleDriveMap))
	s.handle("PUT /api/v1/storage/drive-map/{id}", s.admin(s.limited(s.writeLimit, s.handleSetDriveLook)))

	s.handle("GET /api/v1/home/workspaces", s.authed(s.handleWorkspaces))
	s.handle("POST /api/v1/home/workspaces", s.authed(s.limited(s.writeLimit, s.handleCreateWorkspace)))
	s.handle("PUT /api/v1/home/workspaces/{id}", s.authed(s.limited(s.writeLimit, s.handleRenameWorkspace)))
	s.handle("DELETE /api/v1/home/workspaces/{id}", s.authed(s.limited(s.writeLimit, s.handleDeleteWorkspace)))
	s.handle("POST /api/v1/home/workspaces/{id}/activate", s.authed(s.limited(s.writeLimit, s.handleActivateWorkspace)))
}

func (s *Server) handleDriveMap(w http.ResponseWriter, r *http.Request) {
	if !s.storageReady(w) {
		return
	}
	drives, err := s.Storage.DriveMap(r.Context())
	if err != nil {
		s.scanFailed(w, r, err)
		return
	}
	h := s.measurements(r.Context())
	writeJSON(w, http.StatusOK, driveMapDTO{Disks: drives, Pools: s.forecasts(r.Context(), &h), Backups: s.backupDisks(&h)})
}

func (s *Server) handleSetDriveLook(w http.ResponseWriter, r *http.Request) {
	if !s.storageReady(w) {
		return
	}
	id, err := sysexec.ParseByID(sysexec.ByIDDir + r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_disk", "Ungültige Platten-Kennung.")
		return
	}
	var in storage.DriveLook
	if !decodeJSON(w, r, &in) {
		return
	}
	look, err := s.Storage.SetDriveLook(r.Context(), actorOf(r), string(id), in)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, look)
}

// measurements liefert eine Kopie der gespeicherten Messreihen.
func (s *Server) measurements(ctx context.Context) reportHistory {
	h := reportHistory{}
	if err := s.readReport(ctx, historyKey, &h); err != nil {
		s.Log.Debug("Platzprognose: Messreihe nicht lesbar", "err", err)
		h = reportHistory{}
	}
	if h.Points == nil {
		h.Points = map[string][]reportPoint{}
	}
	return h
}

// forecasts rechnet mit der Messreihe des Systemberichts, ohne sie zu ändern.
// Die Laufwerke bleiben auch ohne Speicherdaten sichtbar.
func (s *Server) forecasts(ctx context.Context, h *reportHistory) []poolForecast {
	out := []poolForecast{}
	var roots []files.Root
	var sets []storage.Dataset
	var err error
	if s.Files != nil {
		roots, sets, err = s.Files.RootInventory(ctx)
	} else {
		sets, err = s.Storage.FileDatasets(ctx)
	}
	if err != nil {
		s.Log.Debug("Platzprognose: Speicher teilweise nicht lesbar", "err", err)
	}
	now := s.Now().Unix()
	for _, d := range sets {
		if d.Name != d.Pool || d.Offline != "" || !path.IsAbs(d.Mountpoint) || d.Mountpoint == "/" {
			continue
		}
		// Gleiche Bezugsgrößen wie im Systembericht, sonst begänne die Reihe neu.
		at := path.Clean(d.Mountpoint)
		total, free := d.UsedBytes+d.AvailableBytes, d.AvailableBytes
		for _, root := range roots {
			if root.Path == at && root.TotalBytes > 0 && root.AvailableBytes <= root.TotalBytes {
				total, free = root.TotalBytes, root.AvailableBytes
				break
			}
		}
		if total == 0 || free > total {
			continue
		}
		out = append(out, h.forecast(d.Pool, at, total, free, now))
	}
	return out
}

func (h *reportHistory) forecast(pool, at string, total, free uint64, now int64) poolForecast {
	v := h.space(at, total, free, now)
	points := h.Points[at]
	span := now - points[0].At
	f := poolForecast{Name: pool, TotalBytes: total, FreeBytes: free, Samples: v.Samples,
		SpanDays: int(span / daySeconds), Reliable: span >= reliableSpan, Points: make([]spacePoint, 0, len(points))}
	for _, p := range points {
		f.Points = append(f.Points, spacePoint{p.At, p.Total - min(p.Free, p.Total)})
	}
	switch {
	case free == 0:
		f.State = "full"
	case v.Samples < 3 || span < 2*daySeconds:
		f.State = "collecting"
	case v.Days != nil:
		f.State, f.Days = "growing", v.Days
	default:
		f.State = "stable"
	}
	return f
}
