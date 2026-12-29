package api

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"oraos/internal/backupdest"
	"oraos/internal/files"
	"oraos/internal/notify"
)

// Wann die Wochenübersicht der Sicherungen verschickt wird.
const (
	backupsOff      = "off"
	backupsProblems = "problems"
	backupsWeekly   = "weekly"
)

const (
	hourSeconds    = 3600
	overviewPeriod = 7 * daySeconds
	measureWait    = 3 * time.Second
	quotaWait      = 3 * time.Second
	quotaRuntime   = 5 * time.Minute
	quotaFresh     = 10 * time.Minute
	quotaRetry     = time.Minute
	quotaStale     = 7 * daySeconds
)

// overviewKind zählt alle Einträge einer Sicherungsart. Nicht Prüfbares steht
// unter Unknown oder Unavailable und gilt nie als gesichert.
type overviewKind struct {
	Kind        string `json:"kind"` // app, vm, lxc, folder oder sync
	Total       int    `json:"total"`
	Current     int    `json:"current"`
	Pending     int    `json:"pending"`
	Problems    int    `json:"problems"`
	Unplanned   int    `json:"unplanned"`
	Unknown     int    `json:"unknown"`
	Unavailable bool   `json:"unavailable,omitempty"`
	Last        int64  `json:"last"`
}

type overviewIssue struct {
	Code  string `json:"code"` // failed, late, missing, partial, unknown, unavailable, target oder space
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

type backupOverview struct {
	Kinds  []overviewKind  `json:"kinds"`
	Issues []overviewIssue `json:"issues"`
	Open   int             `json:"open"`
	Last   int64           `json:"last"`           // zuletzt verschickt
	Next   int64           `json:"next,omitempty"` // nächste Auswertung
}

func (o *backupOverview) issue(code, kind string, n int) {
	if n <= 0 {
		return
	}
	o.Open += n
	for i := range o.Issues {
		if o.Issues[i].Code == code && o.Issues[i].Kind == kind {
			o.Issues[i].Count += n
			return
		}
	}
	o.Issues = append(o.Issues, overviewIssue{code, kind, n})
}

func (o *backupOverview) add(k *overviewKind, state string, last, now int64) {
	k.Total++
	switch state {
	case "done":
		k.Current++
	case "pending":
		k.Pending++
	case "late", "failed":
		k.Problems++
		o.issue(state, k.Kind, 1)
	case "missing", "partial":
		k.Unplanned++
		o.issue(state, k.Kind, 1)
	default:
		k.Unknown++
		o.issue("unknown", k.Kind, 1)
	}
	if last <= now && state != "failed" {
		k.Last = max(k.Last, last)
	}
}

// syncState bewertet ein Ziel eines Sync-Plans nach dessen eigenem Rhythmus.
// Wechselplatten und Pläne beim Anstecken dürfen getrennt sein.
func syncState(d files.Destination, p files.SyncPlan, known bool, now int64) string {
	if !known || p.Held {
		return "missing"
	}
	limit := int64(31 * daySeconds)
	switch {
	case p.Rotate || !p.Daily:
		if p.WarnDays > 0 {
			limit = int64(p.WarnDays) * daySeconds
		}
	case p.Frequency == "weekly":
		limit = 8 * daySeconds
	case p.Frequency == "monthly":
		limit = 32 * daySeconds
	default:
		limit = 26 * hourSeconds
	}
	switch last := max(d.Success, d.Copied); {
	case last > now || d.Since > now:
		return "unknown"
	case d.Overdue:
		return "late"
	case last <= 0 && d.Since > 0 && now-d.Since < limit:
		return "pending"
	case last <= 0 && d.Since <= 0:
		return "unknown"
	case last <= 0 || now-last >= limit:
		return "late"
	}
	return "done"
}

// overview fasst Abdeckung, Sync-Ziele und Sicherungsplatten zusammen.
func (r *systemReport) overview(h *reportHistory) {
	o := backupOverview{Kinds: []overviewKind{}, Issues: []overviewIssue{}, Last: h.BackupSent}
	parts := []struct {
		kind    string
		missing []string
	}{{"app", []string{"apps"}}, {"vm", []string{"vms"}}, {"lxc", []string{"lxc"}}, {"folder", []string{"folders", "datasets", "roots"}}, {"sync", []string{"sync"}}}
	for _, part := range parts {
		if r.absent[part.kind] {
			continue
		}
		k := overviewKind{Kind: part.kind}
		if part.kind == "sync" {
			for _, d := range r.Destinations[:min(r.syncs, len(r.Destinations))] {
				p, known := r.syncPlan(d)
				o.add(&k, syncState(d, p, known, r.At), max(d.Success, d.Copied), r.At)
			}
		} else {
			for _, c := range r.Coverage {
				// Vom Sync-Plan gesicherte Ordner zählen dort, nicht doppelt als offen.
				if c.Kind == part.kind && !(c.Kind == "folder" && c.State == "missing" && r.synced(c.Name)) {
					o.add(&k, c.State, c.Last, r.At)
				}
			}
		}
		for _, m := range part.missing {
			k.Unavailable = k.Unavailable || slices.Contains(r.Missing, m)
		}
		if k.Unavailable {
			o.issue("unavailable", k.Kind, 1)
		}
		o.Kinds = append(o.Kinds, k)
	}
	gone := map[string]bool{}
	for i, d := range r.Destinations {
		if !d.Missing {
			continue
		}
		if i < r.syncs {
			p, known := r.syncPlan(d)
			if !known || p.Held || p.Rotate || p.OnConnect {
				continue
			}
		}
		gone[d.Target] = true
	}
	o.issue("target", "target", len(gone))
	if slices.Contains(r.Missing, "targets") {
		o.issue("unavailable", "target", 1)
	}
	for _, d := range r.BackupDisks {
		if d.tight() {
			o.issue("space", "target", 1)
		}
	}
	if r.Preferences.Backups != backupsOff && h.BackupWeekly > 0 && h.BackupWeekly <= r.At {
		o.Next = h.BackupWeekly + overviewPeriod
	}
	r.Overview = o
}

func (r *systemReport) synced(folder string) bool {
	return slices.ContainsFunc(r.plans, func(p files.SyncPlan) bool {
		if p.Held || p.Source == "" || len(p.Targets) == 0 {
			return false
		}
		return folder == p.Source || len(p.Exclude) == 0 && strings.HasPrefix(folder, strings.TrimSuffix(p.Source, "/")+"/")
	})
}

func (r *systemReport) syncPlan(d files.Destination) (files.SyncPlan, bool) {
	for _, p := range r.plans {
		if p.Source == d.Source && slices.Contains(p.Targets, d.Target) {
			return p, true
		}
	}
	return files.SyncPlan{}, false
}

var kindNames = map[string]string{"app": "Apps", "vm": "VMs", "lxc": "Container", "folder": "Ordner", "sync": "Sync-Ziele"}

// weekly verschickt höchstens alle sieben Tage eine Übersicht aus reinen
// Zahlen. Namen und Pfade bleiben auf dem Server.
func (r *systemReport) weekly(h *reportHistory, send func(string, string, string, string)) {
	mode := r.Preferences.Backups
	if mode != backupsProblems && mode != backupsWeekly || h.BackupWeekly > 0 && h.BackupWeekly <= r.At && r.At-h.BackupWeekly < overviewPeriod {
		return
	}
	h.BackupWeekly = r.At
	o := r.Overview
	if mode == backupsProblems && o.Open == 0 {
		return
	}
	var kinds []string
	for _, k := range o.Kinds {
		text := fmt.Sprintf("%s %d/%d", kindNames[k.Kind], k.Current, k.Total)
		if k.Unavailable {
			text += " (nicht prüfbar)"
		}
		if k.Pending > 0 {
			text += fmt.Sprintf(" (%d erste Sicherung ausstehend)", k.Pending)
		}
		kinds = append(kinds, text)
	}
	counts := map[string]int{}
	for _, i := range o.Issues {
		counts[i.Code] += i.Count
	}
	var open []string
	for _, v := range []struct{ code, text string }{{"failed", "fehlgeschlagen"}, {"late", "überfällig"}, {"missing", "ohne Plan"}, {"partial", "nur teilweise im Plan"},
		{"unknown", "unklar"}, {"unavailable", "nicht prüfbar"}, {"target", "Sicherungsziel nicht erreichbar"}, {"space", "Sicherungsplatte fast voll"}} {
		if counts[v.code] > 0 {
			open = append(open, fmt.Sprintf("%d %s", counts[v.code], v.text))
		}
	}
	msg := "Aktuell gesichert: " + strings.Join(kinds, ", ") + ". "
	level := notify.Info
	if len(open) > 0 {
		msg += "Offen: " + strings.Join(open, ", ") + ". Details unter System → Berichte."
	} else {
		msg += "Keine offenen Probleme."
	}
	if counts["failed"]+counts["late"]+counts["unknown"]+counts["unavailable"]+counts["target"]+counts["space"] > 0 {
		level = notify.Warning
	}
	send(level, "Wöchentliche Sicherungsübersicht", msg, "backup")
	h.BackupSent = r.At
}

// backupSeen merkt sich eine Sicherungsplatte, damit ihre Prognose auch
// getrennt sichtbar bleibt.
type backupSeen struct {
	Name, Kind string
	Seen       int64
	Active     bool // von einem Plan verwendet
}

// backupForecast ist die Platzprognose einer Sicherungsplatte. Days zählt ab
// At, der letzten Messung.
type backupForecast struct {
	poolForecast
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Online bool   `json:"online"`
	At     int64  `json:"at"`
}

func (f backupForecast) tight() bool {
	return f.At > 0 && (f.FreeBytes <= f.TotalBytes/10 || f.Days != nil && *f.Days <= 30)
}

type spaceProbe struct {
	mu   sync.Mutex
	busy map[string]bool
	list func() ([]backupdest.Target, error)
	stat func(backupdest.Target) (total, free uint64, err error)
}

func (p *spaceProbe) targets() ([]backupdest.Target, error) {
	if p.list != nil {
		return p.list()
	}
	return backupdest.List()
}

// statTarget liest nur die Belegung des geprüften Einhängepunkts.
func statTarget(t backupdest.Target) (total, free uint64, err error) {
	f, err := t.OpenSyncDisk()
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	var st unix.Statfs_t
	if err = unix.Fstatfs(int(f.Fd()), &st); err != nil {
		return 0, 0, err
	}
	size := st.Frsize
	if size <= 0 {
		size = st.Bsize
	}
	if size <= 0 || st.Bfree > st.Blocks || st.Bavail > st.Bfree {
		return 0, 0, fmt.Errorf("ungültige Belegung")
	}
	// Reservierte Blöcke stehen Sicherungen nicht zur Verfügung.
	return (st.Blocks - st.Bfree + st.Bavail) * uint64(size), st.Bavail * uint64(size), nil
}

type spaceSample struct {
	id          string
	total, free uint64
}

// measure fragt alle Ziele gleichzeitig ab. Ein hängendes Netzlaufwerk hält
// weder den Bericht auf, noch sammeln sich dort wartende Abfragen.
func (p *spaceProbe) measure(ctx context.Context, targets []backupdest.Target) map[string]spaceSample {
	stat := p.stat
	if stat == nil {
		stat = statTarget
	}
	results := make(chan spaceSample, len(targets))
	n := 0
	for _, t := range targets {
		p.mu.Lock()
		busy := p.busy[t.ID]
		if !busy {
			if p.busy == nil {
				p.busy = map[string]bool{}
			}
			p.busy[t.ID] = true
		}
		p.mu.Unlock()
		if busy {
			continue
		}
		n++
		go func() {
			v := spaceSample{id: t.ID}
			total, free, err := stat(t)
			if err == nil && total > 0 && free <= total {
				v.total, v.free = total, free
			}
			p.mu.Lock()
			delete(p.busy, t.ID)
			p.mu.Unlock()
			results <- v
		}()
	}
	out := map[string]spaceSample{}
	wait := time.NewTimer(measureWait)
	defer wait.Stop()
	for ; n > 0; n-- {
		select {
		case v := <-results:
			if v.total > 0 {
				out[v.id] = v
			}
		case <-wait.C:
			return out
		case <-ctx.Done():
			return out
		}
	}
	return out
}

// backupSpace misst die von Plänen verwendeten Platten und Netzlaufwerke.
// Cloud-Ziele melden keine verlässliche Größe.
func (s *Server) backupSpace(ctx context.Context, r *systemReport, h *reportHistory, tracked map[string]bool, targets []backupdest.Target) {
	wanted := maps.Clone(tracked)
	for _, d := range r.Destinations[:min(r.syncs, len(r.Destinations))] {
		if p, known := r.syncPlan(d); known && !p.Held && backupdest.External(d.Target) {
			wanted[d.Target] = true
		}
	}
	if h.Backups == nil {
		h.Backups = map[string]backupSeen{}
	}
	var probe []backupdest.Target
	online := map[string]bool{}
	for _, t := range targets {
		if !wanted[t.ID] {
			continue
		}
		online[t.ID] = true
		if t.Kind == "disk" || t.Kind == "nas" {
			probe = append(probe, t)
		} else {
			delete(wanted, t.ID)
			delete(h.Backups, t.ID)
			delete(h.Points, t.ID)
		}
	}
	for id, b := range h.Backups {
		b.Active = wanted[id]
		h.Backups[id] = b
		if !b.Active && b.Seen < r.At-30*daySeconds {
			delete(h.Backups, id)
			delete(h.Points, id)
		}
	}
	for id := range wanted {
		if _, ok := h.Backups[id]; !ok {
			h.Backups[id] = backupSeen{Name: h.External[id].Name, Seen: r.At, Active: true}
		}
	}
	samples := s.reports.probe.measure(ctx, probe)
	for _, t := range probe {
		h.Backups[t.ID] = backupSeen{Name: t.Name, Kind: t.Kind, Seen: r.At, Active: true}
		if v, ok := samples[t.ID]; ok {
			h.space(t.ID, v.total, v.free, r.At)
		}
	}
	r.BackupDisks = h.backupForecasts(online)
}

// backupForecasts rechnet nur mit gespeicherten Messwerten.
func (h *reportHistory) backupForecasts(online map[string]bool) []backupForecast {
	out := []backupForecast{}
	for id, b := range h.Backups {
		if !b.Active {
			continue
		}
		f := backupForecast{ID: id, Kind: b.Kind, Online: online[id], poolForecast: poolForecast{Name: b.Name, State: "unknown", Points: []spacePoint{}}}
		if points := h.Points[id]; len(points) > 0 {
			last := points[len(points)-1]
			f.At, f.poolForecast = last.At, h.forecast(b.Name, id, last.Total, last.Free, last.At)
		}
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b backupForecast) int { return strings.Compare(a.Name+"\x00"+a.ID, b.Name+"\x00"+b.ID) })
	return out
}

func (s *Server) backupDisks(h *reportHistory) []backupForecast {
	online := map[string]bool{}
	targets, err := s.reports.probe.targets()
	if err != nil {
		s.Log.Debug("Platzprognose: Sicherungsziele nicht lesbar", "err", err)
	}
	for _, t := range targets {
		online[t.ID] = true
	}
	return h.backupForecasts(online)
}

// protectionQuota zählt die Dateien des ausgewählten Plans, die genug
// geprüfte Kopien auf unabhängigen Geräten haben.
type protectionQuota struct {
	State          string `json:"state"` // none, unscanned, running, partial, ready oder error
	Plan           string `json:"plan,omitempty"`
	OtherPlans     int    `json:"otherPlans"`
	Files          int64  `json:"files"`
	Protected      int64  `json:"protected"`
	Short          int64  `json:"short"` // weniger Kopien als gewünscht
	Unprotected    int64  `json:"unprotected"`
	Unknown        int64  `json:"unknown"`
	Bytes          int64  `json:"bytes"`
	ProtectedBytes int64  `json:"protectedBytes"`
	Percent        *int   `json:"percent,omitempty"`
	Stamp          int64  `json:"stamp"`
	Stale          bool   `json:"stale,omitempty"`
	At             int64  `json:"at"`
}

type quotaRun struct {
	done   chan struct{}
	cancel context.CancelFunc
}

type quotaCache struct {
	generation uint64
	mu         sync.Mutex
	key        string
	until      time.Time
	value      *protectionQuota
	run        *quotaRun
	wait       time.Duration
	page       func(ctx context.Context, revision, after string) (files.ProtectionPage, error)
}

// quotaPlan nimmt den ausgewählten Plan, sonst den ersten mit Dateiliste.
func quotaPlan(v files.SyncView) (files.SyncPlan, int) {
	var out files.SyncPlan
	n := 0
	for _, p := range append([]files.SyncPlan{v.Plan}, v.Plans...) {
		if !p.Catalog || p.Held || p.Source == "" || len(p.Targets) == 0 {
			continue
		}
		if out.Revision == "" {
			out = p
		} else if p.Revision != out.Revision {
			n++
		}
	}
	return out, n
}

func (s *Server) handleProtection(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.FileSync == nil {
		writeJSON(w, http.StatusOK, protectionQuota{State: "none"})
		return
	}
	v, err := s.FileSync.View(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	plan, others := quotaPlan(v)
	if plan.Revision == "" {
		writeJSON(w, http.StatusOK, protectionQuota{State: "none"})
		return
	}
	out := s.quota(r.Context(), plan.Revision, v.ProtectionGeneration)
	out.Plan, out.OtherPlans = plan.Name, others
	if out.Plan == "" {
		out.Plan = plan.Source
	}
	now := s.Now().Unix()
	out.Stale = out.Stamp > 0 && (out.Stamp > now || now-out.Stamp >= quotaStale)
	writeJSON(w, http.StatusOK, out)
}

// quota zählt höchstens einmal gleichzeitig im Hintergrund. Dauert es länger,
// kommt der letzte Stand desselben Plans mit dem Zustand running zurück.
func (s *Server) quota(ctx context.Context, revision string, generation uint64) protectionQuota {
	q := &s.reports.quota
	q.mu.Lock()
	if generation < q.generation {
		// Diese Anfrage hat ihren Plan schon vor einem neueren Abgleich gelesen.
		q.mu.Unlock()
		return protectionQuota{State: "running"}
	}
	if q.key != revision || generation != q.generation {
		q.generation = generation
		if q.run != nil {
			q.run.cancel()
			q.run = nil
		}
		q.key, q.value = revision, nil
	}
	if q.value != nil && s.Now().Before(q.until) {
		defer q.mu.Unlock()
		return *q.value
	}
	if q.run == nil {
		page := q.page
		if page == nil {
			page = func(ctx context.Context, revision, after string) (files.ProtectionPage, error) {
				return s.FileSync.Protection(ctx, revision, "", after)
			}
		}
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), quotaRuntime)
		run := &quotaRun{done: make(chan struct{}), cancel: cancel}
		q.run = run
		go func() {
			defer cancel()
			defer close(run.done)
			v, err := countProtection(work, func(after string) (files.ProtectionPage, error) { return page(work, revision, after) })
			v.At = s.Now().Unix()
			q.mu.Lock()
			defer q.mu.Unlock()
			if q.run != run {
				return
			}
			q.run, q.value, q.until = nil, &v, s.Now().Add(quotaFresh)
			if err != nil {
				s.log.Warn("Schutzquote", "err", err)
				q.until = s.Now().Add(quotaRetry)
			}
		}()
	}
	run, wait := q.run, q.wait
	q.mu.Unlock()
	if wait <= 0 {
		wait = quotaWait
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-run.done:
	case <-t.C:
	case <-ctx.Done():
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.key != revision || q.generation != generation || q.value == nil {
		return protectionQuota{State: "running"}
	}
	out := *q.value
	if q.run != nil {
		out.State = "running"
	}
	return out
}

// countProtection liest die Dateiliste seitenweise. Kommt währenddessen ein
// neuer Suchlauf dazu, beginnt die Zählung von vorn.
func countProtection(ctx context.Context, page func(after string) (files.ProtectionPage, error)) (protectionQuota, error) {
	var q protectionQuota
	for range 3 {
		q = protectionQuota{State: "partial"}
		after := ""
		for {
			p, err := page(after)
			if err != nil {
				if ctx.Err() != nil && q.Files > 0 {
					return q, nil
				}
				return protectionQuota{State: "error"}, err
			}
			if p.Stamp == 0 {
				return protectionQuota{State: "unscanned"}, nil
			}
			if q.Stamp == 0 {
				q.Stamp = p.Stamp
			}
			if q.Stamp != p.Stamp {
				break
			}
			for _, f := range p.Rows {
				q.count(f, p.Unverified)
			}
			if !p.More {
				q.State = "ready"
				if q.Files > 0 {
					n := int(q.Protected * 100 / q.Files) // abgerundet: 100 % nur, wenn alles geschützt ist
					q.Percent = &n
				}
				return q, nil
			}
			if len(p.Rows) == 0 || p.Rows[len(p.Rows)-1].Path <= after {
				return protectionQuota{State: "error"}, fmt.Errorf("Dateiliste ohne Fortschritt")
			}
			after = p.Rows[len(p.Rows)-1].Path
		}
	}
	return q, nil
}

func (q *protectionQuota) count(f files.FileProtection, unverified bool) {
	size := max(f.Bytes, 0)
	q.Files++
	q.Bytes += size
	switch {
	case f.Independent >= max(f.Required-1, 1):
		q.Protected++
		q.ProtectedBytes += size
	case f.Unknown || unverified:
		q.Unknown++
	case f.Independent > 0:
		q.Short++
	default:
		q.Unprotected++
	}
}
