package api

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"oraos/internal/disks"
	"oraos/internal/smart"
	"oraos/internal/sysexec"
	"oraos/internal/zfs"
)

// GET /disks – vollständige Inventur inklusive Signaturprüfung (Regel 5).
func (s *Server) handleDisks(w http.ResponseWriter, r *http.Request) {
	inv, err := s.Disks.Scan(r.Context())
	if err != nil {
		s.scanFailed(w, r, err)
		return
	}
	out := *inv
	if out.Disks == nil {
		out.Disks = []*disks.Disk{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) scanFailed(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		s.writeErr(w, r, r.Context().Err())
		return
	}
	s.log.Error("Platten-Inventur fehlgeschlagen", "err", err)
	writeError(w, http.StatusServiceUnavailable, "scan_failed",
		"Die Platten konnten nicht gelesen werden. Details stehen im Systemprotokoll.")
}

// GET /disks/{id}/smart – id ist der Name unter /dev/disk/by-id/.
// ?refresh=1 fragt die Platte sofort neu ab (sonst bis zu 10 min aus dem Speicher).
func (s *Server) handleDiskSMART(w http.ResponseWriter, r *http.Request) {
	id, err := sysexec.ParseByID(sysexec.ByIDDir + r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_disk", "Ungültige Platten-Kennung.")
		return
	}
	inv, err := s.Disks.Identify(r.Context())
	if err != nil {
		s.scanFailed(w, r, err)
		return
	}
	d, ok := inv.Lookup(string(id))
	if !ok {
		writeError(w, http.StatusNotFound, "disk_unknown", disks.ErrUnknownDisk.Error())
		return
	}
	t := smart.Target{ByID: d.ByID, Serial: d.Serial}
	var rep *smart.Report
	if r.URL.Query().Get("refresh") == "1" {
		rep, err = s.SMART.Refresh(r.Context(), t)
	} else {
		rep, err = s.SMART.Check(r.Context(), t)
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

// poolDTO vereint Belegung (zpool list) und Aufbau/Zustand (zpool status).
type poolDTO struct {
	zfs.PoolUsage
	// UsableBytes/UsableFreeBytes: nutzbarer Platz laut Wurzel-Dataset (bei
	// RAID 5/6 ohne Parität); 0, wenn unbekannt.
	UsableBytes     uint64      `json:"usableBytes"`
	UsableFreeBytes uint64      `json:"usableFreeBytes"`
	State           string      `json:"state,omitempty"`
	Status          string      `json:"status,omitempty"`
	Action          string      `json:"action,omitempty"`
	ErrorCount      uint64      `json:"errorCount"`
	Vdevs           []*zfs.Vdev `json:"vdevs"`
	Logs            []*zfs.Vdev `json:"logs,omitempty"`
	Cache           []*zfs.Vdev `json:"cache,omitempty"`
	Spares          []*zfs.Vdev `json:"spares,omitempty"`
	Special         []*zfs.Vdev `json:"special,omitempty"`
	Dedup           []*zfs.Vdev `json:"dedup,omitempty"`
	Scan            *scanDTO    `json:"scan,omitempty"`
}

// scanDTO ist die letzte oder laufende Datenprüfung (scrub) bzw. Wiederherstellung.
type scanDTO struct {
	Function      string     `json:"function"`
	State         string     `json:"state"`
	Progress      float64    `json:"progress"`
	ExaminedBytes uint64     `json:"examinedBytes"`
	TotalBytes    uint64     `json:"totalBytes"`
	Errors        uint64     `json:"errors"`
	StartedAt     *time.Time `json:"startedAt,omitempty"`
	EndedAt       *time.Time `json:"endedAt,omitempty"`
	// Nur solange sie läuft und ZFS verlässliche Zähler liefert (nie 0).
	BytesPerSecond   uint64 `json:"bytesPerSecond,omitempty"`
	RemainingSeconds uint64 `json:"remainingSeconds,omitempty"`
}

// toScan rechnet Rate und Restzeit zum Zeitpunkt now (Uhr des Servers) aus.
func toScan(sc *zfs.Scan, now time.Time) *scanDTO {
	if sc == nil {
		return nil
	}
	d := &scanDTO{Function: sc.Function, State: sc.State, Progress: sc.Progress,
		ExaminedBytes: sc.Examined, TotalBytes: sc.ToExamine, Errors: sc.Errors}
	d.BytesPerSecond, d.RemainingSeconds = sc.Rate(now)
	if sc.StartUnix > 0 {
		t := time.Unix(sc.StartUnix, 0).UTC()
		d.StartedAt = &t
	}
	if sc.EndUnix > 0 {
		t := time.Unix(sc.EndUnix, 0).UTC()
		d.EndedAt = &t
	}
	return d
}

type poolsResponse struct {
	Pools        []poolDTO `json:"pools"`
	ZFSAvailable bool      `json:"zfsAvailable"`
}

// GET /pools – alle importierten Pools (nur lesende Befehle).
func (s *Server) handlePools(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := s.Run.Run(ctx, sysexec.ZpoolListJSON())
	if errors.Is(err, sysexec.ErrProgramMissing) || errors.Is(err, sysexec.ErrZFSUnavailable) {
		writeJSON(w, http.StatusOK, poolsResponse{Pools: []poolDTO{}})
		return
	}
	if err != nil {
		s.zfsFailed(w, r, err)
		return
	}
	usage, err := zfs.ParsePoolList(list.Stdout)
	if err != nil {
		s.zfsFailed(w, r, err)
		return
	}
	if len(usage) == 0 {
		writeJSON(w, http.StatusOK, poolsResponse{Pools: []poolDTO{}, ZFSAvailable: true})
		return
	}
	st, err := s.Run.Run(ctx, sysexec.ZpoolStatusJSON())
	if err != nil {
		s.zfsFailed(w, r, err)
		return
	}
	statusAt := s.Now() // Zeitpunkt der Zähler, vor weiteren Abfragen
	status, err := zfs.ParseStatus(st.Stdout)
	if err != nil {
		s.zfsFailed(w, r, err)
		return
	}
	// Nutzbarer Platz: Wurzel-Dataset je Pool (used+available). Fehler hier
	// sind nicht schlimm – dann bleibt es bei der Rohgröße aus zpool list.
	roots := map[string]zfs.Dataset{}
	if ds, err := s.Run.Run(ctx, sysexec.ZfsListPoolSpace()); err == nil {
		if list, err := zfs.ParseDatasets(ds.Stdout); err == nil {
			for _, d := range list {
				if d.Name == d.Pool {
					roots[d.Name] = d
				}
			}
		}
	}
	out := poolsResponse{Pools: []poolDTO{}, ZFSAvailable: true}
	for name, u := range usage {
		p := poolDTO{PoolUsage: *u, Vdevs: []*zfs.Vdev{}}
		if d, ok := roots[name]; ok && d.UsedBytes+d.AvailBytes > 0 {
			p.UsableBytes, p.UsableFreeBytes = d.UsedBytes+d.AvailBytes, d.AvailBytes
		}
		if t, ok := status[name]; ok {
			p.State, p.Status, p.Action, p.ErrorCount = t.State, t.Status, t.Action, t.ErrorCount
			if t.Vdevs != nil {
				p.Vdevs = t.Vdevs
			}
			p.Logs, p.Cache, p.Spares, p.Special, p.Dedup = t.Logs, t.Cache, t.Spares, t.Special, t.Dedup
			p.Scan = toScan(t.Scan, statusAt)
		}
		out.Pools = append(out.Pools, p)
	}
	slices.SortFunc(out.Pools, func(a, b poolDTO) int {
		switch {
		case a.Name < b.Name:
			return -1
		case a.Name > b.Name:
			return 1
		}
		return 0
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) zfsFailed(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		s.writeErr(w, r, r.Context().Err())
		return
	}
	s.log.Error("ZFS-Abfrage fehlgeschlagen", "err", err)
	writeError(w, http.StatusServiceUnavailable, "zfs_failed",
		"ZFS konnte nicht abgefragt werden. Details stehen im Systemprotokoll.")
}

type layoutsRequest struct {
	Disks []string `json:"disks"`
}

// POST /pools/layouts – mögliche Aufteilungen für die gewählten Platten,
// mit Empfehlung (verändert nichts).
func (s *Server) handleLayouts(w http.ResponseWriter, r *http.Request) {
	var req layoutsRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	choice, err := s.Plans.PoolLayouts(r.Context(), actorOf(r), req.Disks)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, choice)
}
