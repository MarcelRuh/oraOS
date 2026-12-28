package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"oraos/internal/files"
	"oraos/internal/notify"
	"oraos/internal/smart"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

const reportKey = "reports.preferences"
const historyKey = "reports.trends"
const daySeconds = 86400

type reportControl struct {
	settings sync.Mutex
	scan     sync.Mutex
	fleet    sync.Mutex
	probe    spaceProbe
	quota    quotaCache
}
type reportPreferences struct {
	Revision string            `json:"revision"`
	Weekly   bool              `json:"weekly"`
	Alerts   bool              `json:"alerts"`
	Backups  string            `json:"backups,omitempty"` // off, problems oder weekly
	Slots    map[string]string `json:"slots"`
	Servers  []managedServer   `json:"servers"`
}
type reportPoint struct {
	At          int64
	Free, Total uint64
}
type reportHistory struct {
	External      map[string]diskSeen
	Points        map[string][]reportPoint
	Since         map[string]int64
	Weekly, Alarm int64
	WeeklyDisks   []reportDisk
	Backups       map[string]backupSeen
	// Letzte Auswertung und letzter Versand der Sicherungsübersicht.
	BackupWeekly, BackupSent int64
}
type reportSpace struct {
	Name    string `json:"name"`
	Total   uint64 `json:"total"`
	Free    uint64 `json:"free"`
	Samples int    `json:"samples"`
	Days    *int   `json:"days,omitempty"`
}
type reportDisk struct {
	Rotational  bool   `json:"rotational"`
	Transport   string `json:"transport"`
	ID          string `json:"id"`
	Device      string `json:"device"`
	Model       string `json:"model"`
	Serial      string `json:"serial"`
	Pool        string `json:"pool"`
	Size        uint64 `json:"size"`
	Health      string `json:"health"`
	Temperature *int   `json:"temperature,omitempty"`
	Standby     bool   `json:"standby"`
}
type systemReport struct {
	Destinations []files.Destination `json:"destinations,omitempty"`
	Preferences  reportPreferences   `json:"preferences"`
	Disks        []reportDisk        `json:"disks"`
	Space        []reportSpace       `json:"space"`
	Coverage     []coverageItem      `json:"coverage"`
	Missing      []string            `json:"missing"`
	Limits       []string            `json:"limits"`
	LastWeekly   int64               `json:"lastWeekly"`
	WeeklyDisks  []reportDisk        `json:"weeklyDisks"`
	At           int64               `json:"at"`
	Fingerprint  string              `json:"fingerprint"`
	BackupDisks  []backupForecast    `json:"backupDisks"`
	Overview     backupOverview      `json:"overview"`

	syncs  int              // so viele Destinations stammen aus Sync-Plänen
	plans  []files.SyncPlan // alle Sync-Pläne
	absent map[string]bool  // Sicherungsarten, die es auf diesem Gerät nicht gibt
}

func (s *Server) registerReports() {
	s.handle("GET /api/v1/system/reports", s.admin(s.limited(newLimiter(12, time.Minute, s.Now), s.handleReports)))
	s.handle("PUT /api/v1/system/reports", s.admin(s.limited(s.writeLimit, s.saveReportSettings)))
	s.handle("GET /api/v1/system/protection", s.admin(s.limited(newLimiter(30, time.Minute, s.Now), s.handleProtection)))
	s.handle("GET /api/v1/system/fleet", s.admin(s.limited(newLimiter(6, time.Minute, s.Now), s.checkServers)))
}
func (s *Server) readReport(ctx context.Context, key string, out any) error {
	raw, ok, err := s.Store.Setting(ctx, key)
	if !ok || err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), out)
}
func (s *Server) reportSettings(ctx context.Context) (reportPreferences, error) {
	p := reportPreferences{Revision: svc.InitialPlanRevision, Weekly: true, Alerts: true, Slots: map[string]string{}, Servers: []managedServer{}}
	err := s.readReport(ctx, reportKey, &p)
	if p.Backups == "" {
		p.Backups = backupsOff
	}
	return p, err
}
func validLabel(v string) bool {
	return strings.TrimSpace(v) != "" && utf8.RuneCountInString(v) <= 48 && !strings.ContainsFunc(v, unicode.IsControl)
}
func (p reportPreferences) valid() bool {
	if p.Revision == "" || p.Slots == nil || len(p.Slots) > 256 || p.Servers == nil || len(p.Servers) > 12 {
		return false
	}
	for k, v := range p.Slots {
		if _, err := sysexec.ParseByID(k); err != nil || !validLabel(v) {
			return false
		}
	}
	if !slices.Contains([]string{"", backupsOff, backupsProblems, backupsWeekly}, p.Backups) {
		return false
	}
	seen := map[string]bool{}
	for _, v := range p.Servers {
		if !v.valid() || seen[v.Address] {
			return false
		}
		seen[v.Address] = true
	}
	return true
}
func (s *Server) saveReportSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision string            `json:"revision"`
		Weekly   *bool             `json:"weekly"`
		Alerts   *bool             `json:"alerts"`
		Backups  string            `json:"backups"`
		Slots    map[string]string `json:"slots"`
		Servers  []managedServer   `json:"servers"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	p := reportPreferences{Revision: in.Revision, Slots: in.Slots, Servers: in.Servers, Backups: in.Backups}
	if in.Weekly == nil || in.Alerts == nil || !p.valid() {
		writeError(w, 400, "invalid_report", "Bitte Steckplätze, private IP-Adressen und Zertifikat-Fingerabdrücke prüfen.")
		return
	}
	p.Weekly, p.Alerts = *in.Weekly, *in.Alerts
	ctx := r.Context()
	s.reports.settings.Lock()
	defer s.reports.settings.Unlock()
	old, err := s.reportSettings(ctx)
	if err == nil && p.Revision != old.Revision {
		writeError(w, 409, "report_changed", "Die Einstellungen haben sich geändert. Bitte neu laden.")
		return
	}
	if err == nil {
		p.Revision, _ = svc.NextPlanRevision(p.Revision, old.Revision)
		if p.Backups == "" { // ältere Oberfläche: Einstellung behalten
			p.Backups = old.Backups
		}
		raw, _ := json.Marshal(p)
		err = s.Store.SetSetting(ctx, reportKey, string(raw))
	}
	if err == nil {
		a := actorOf(r)
		info, _ := json.Marshal(map[string]any{"weekly": p.Weekly, "alerts": p.Alerts, "backups": p.Backups, "servers": len(p.Servers), "slots": len(p.Slots)})
		if _, e := s.Store.AppendAudit(context.WithoutCancel(ctx), store.AuditEntry{At: s.Now().Unix(), UserID: a.UserID, UserName: a.UserName, IP: a.IP, Action: "system.reports", Event: "success", Detail: info}); e != nil {
			s.log.Error("Berichtseinstellungen protokollieren", "err", e)
		}
	}
	s.reply(w, r, p, err)
}

// One sample per UTC day. Begin a new series after resizing, replacement,
// a reversed clock or a gap of more than a month.
func (h *reportHistory) space(name string, total, free uint64, at int64) reportSpace {
	pt := reportPoint{at, free, total}
	points := h.Points[name]
	if len(points) > 0 {
		last := points[len(points)-1]
		// ZFS used + available can drift by a few blocks with metadata.
		base := points[0].Total
		if at < last.At || max(base, total)-min(base, total) > base/1000 {
			points = nil
		} else if last.At/daySeconds == at/daySeconds {
			points = points[:len(points)-1]
		}
	}
	for len(points) > 0 && at-points[0].At >= 30*daySeconds {
		points = points[1:]
	}
	points = append(points, pt)
	h.Points[name] = points
	v := reportSpace{Name: name, Total: total, Free: free, Samples: len(points)}
	if free == 0 {
		v.Days = new(int)
		return v
	}
	if len(points) < 3 || at-points[0].At < 2*daySeconds {
		return v
	}
	// Least-squares slope of available bytes over elapsed days.
	var sx, sy, sxx, sxy float64
	for _, p := range points {
		x, y := float64(p.At-at)/daySeconds, float64(p.Free)-float64(free)
		sx += x
		sy += y
		sxx += x * x
		sxy += x * y
	}
	n := float64(len(points))
	rate := (sx*sy - n*sxy) / (n*sxx - sx*sx)
	if rate > 0 && float64(free)/rate <= 3650 {
		days := int(math.Ceil(float64(free) / rate))
		v.Days = &days
	}
	return v
}

func (s *Server) diskReport(ctx context.Context, r *systemReport) {
	if s.Disks == nil || s.SMART == nil {
		r.missing("disks")
		return
	}
	inv, err := s.Disks.Identify(ctx)
	if err != nil || inv == nil {
		r.missing("disks")
		return
	}
	var targets []smart.Target
	for _, d := range inv.Disks {
		if _, err := sysexec.ParseByID(d.ByID); err == nil {
			targets = append(targets, smart.Target{ByID: d.ByID, Serial: d.Serial})
		}
	}
	reports, err := s.SMART.CheckMany(ctx, targets)
	if err != nil {
		r.missing("smart")
	}
	for _, d := range inv.Disks {
		t := reportDisk{Rotational: d.Rotational, Transport: d.Transport, ID: d.ByID, Model: d.Model, Device: d.DevPath, Serial: d.Serial, Pool: d.Pool, Size: d.SizeBytes, Health: "unknown"}
		if rep := reports[d.ByID]; rep != nil {
			t.Health = string(rep.Health)
			t.Standby = rep.Standby
			t.Temperature = rep.TemperatureC
		}
		r.Disks = append(r.Disks, t)
	}
}
func (r *systemReport) missing(part string) {
	if !slices.Contains(r.Missing, part) {
		r.Missing = append(r.Missing, part)
	}
}
func (s *Server) collectReport(ctx context.Context) (systemReport, reportHistory, error) {
	h := reportHistory{Points: map[string][]reportPoint{}, Since: map[string]int64{}}
	pref, err := s.reportSettings(ctx)
	r := systemReport{Preferences: pref, At: s.Now().Unix(), Coverage: []coverageItem{}, Space: []reportSpace{}, Disks: []reportDisk{}, Missing: []string{}, Limits: []string{}, BackupDisks: []backupForecast{}}
	if err != nil {
		return r, h, err
	}
	if err = s.readReport(ctx, historyKey, &h); err != nil {
		return r, h, err
	}
	if h.Points == nil || h.Since == nil {
		return r, h, fmt.Errorf("ungültige Berichtsdaten")
	}
	r.LastWeekly = h.Weekly
	r.WeeklyDisks = append([]reportDisk{}, h.WeeklyDisks...)
	if s.System != nil {
		r.Limits = append(r.Limits, s.System.Capacity().Limits...)
		if fn := s.System.TLSFingerprint; fn != nil {
			r.Fingerprint = fn()
		}
	}
	s.diskReport(ctx, &r)
	s.coverage(ctx, &r, &h)
	for k, points := range h.Points {
		// Getrennte Sicherungsplatten behalten ihre letzte Messreihe.
		if h.Backups[k].Active && len(points) > 0 {
			continue
		}
		if len(points) == 0 || points[len(points)-1].At < r.At-30*daySeconds {
			delete(h.Points, k)
		}
	}
	r.overview(&h)
	return r, h, ctx.Err()
}
func (s *Server) handleReports(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.reports.scan.TryLock() {
		writeError(w, 409, "report_busy", "Bericht wird gerade erstellt. Bitte gleich erneut versuchen.")
		return
	}
	defer s.reports.scan.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	out, _, err := s.collectReport(ctx)
	s.reply(w, r, out, err)
}

func (r *systemReport) messages(h *reportHistory, send func(string, string, string, string)) {
	if r.Preferences.Alerts {
		for id, d := range h.External {
			if d.Offline > 0 && r.At-d.Offline >= 7*daySeconds && !d.Warned {
				name := d.Name
				if name == "" {
					name = id
				}
				send(notify.Warning, "Sicherungsziel fehlt", fmt.Sprintf("%s ist seit mindestens sieben Tagen nicht eingehängt. Unter Sicherung das Laufwerk und seinen Anschluss prüfen.", name), "backup")
				d.Warned = true
				h.External[id] = d
			}
		}
	}
	var open, late, fail, unknown, low int
	for _, x := range r.Coverage {
		switch x.State {
		case "missing", "partial":
			open++
		case "late", "failed":
			late++
		}
	}
	for _, d := range r.Disks {
		switch d.Health {
		case "ok":
		case "warning", "failing":
			fail++
		default:
			unknown++
		}
	}
	for _, v := range r.Space {
		if v.Free <= v.Total/10 || (v.Days != nil && *v.Days <= 30) {
			low++
		}
	}
	if r.Preferences.Alerts && late > 0 && r.At-h.Alarm >= daySeconds {
		send(notify.Warning, "Sicherung überfällig oder fehlgeschlagen", fmt.Sprintf("%d Einträge betroffen. Unter System → Berichte die Quelle prüfen und den Sicherungsplan erneut ausführen.", late), "backup")
		h.Alarm = r.At
	}
	if r.Preferences.Weekly && r.At-h.Weekly >= 7*daySeconds {
		level := notify.Info
		if late+fail+low > 0 {
			level = notify.Warning
		}
		send(level, "oraOS-Wochenbericht", fmt.Sprintf("Platten: %d, davon %d auffällig, %d ungeprüft. Speicherbereiche knapp: %d. Ohne vollständigen Sicherungsplan: %d. Überfällig/fehlgeschlagen: %d. Ressourcenwarnungen: %d. Fehlende Messbereiche: %d. Details unter System → Berichte.", len(r.Disks), fail, unknown, low, open, late, len(r.Limits), len(r.Missing)), "system")
		h.Weekly = r.At
		h.WeeklyDisks = slices.Clone(r.Disks)
	}
	r.weekly(h, send)
}
func (s *Server) reportTick(ctx context.Context) error {
	if !s.reports.scan.TryLock() {
		return nil
	}
	defer s.reports.scan.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	r, h, err := s.collectReport(ctx)
	if err != nil {
		return err
	}
	if s.Notify != nil {
		r.messages(&h, func(level, title, msg, source string) { s.Notify.Notify(ctx, level, title, msg, source) })
	}
	raw, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, historyKey, string(raw))
}
func (s *Server) RunReports(ctx context.Context) {
	t := time.NewTimer(90 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.reportTick(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("Systembericht", "err", err)
			}
			t.Reset(time.Hour)
		}
	}
}
