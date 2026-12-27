package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

// Care speichert nur Einstellungen. Messungen bleiben im Arbeitsspeicher.
type Care struct {
	AutoRestart bool   `json:"autoRestart"`
	Time        string `json:"time"`
	Days        []int  `json:"days"`
	CPU         int    `json:"cpu"`
	RAM         int    `json:"ramMiB"`
	Rollback    bool   `json:"rollback"`
}
type CareState struct {
	Care
	Status      string `json:"status,omitempty"`
	CheckedAt   int64  `json:"checkedAt,omitempty"`
	Pi          bool   `json:"pi,omitempty"`
	RAMTotalMiB int64  `json:"ramTotalMiB,omitempty"`
}
type careMonitor struct {
	updates  map[string]time.Time
	mu       sync.Mutex
	apps     map[string]careSample
	restarts map[string]restartWindow
}
type careSample struct {
	status         string
	at             time.Time
	cpu, ram, down warningWindow
	identity       string
}
type warningWindow struct {
	since time.Time
	sent  bool
}

func (w *warningWindow) trigger(now time.Time, over bool) bool {
	if !over {
		*w = warningWindow{}
		return false
	}
	if w.since.IsZero() {
		w.since = now
	}
	if !w.sent && now.Sub(w.since) >= 3*time.Minute {
		w.sent = true
		return true
	}
	return false
}

func (c Care) valid() bool {
	if c.Time != "" {
		t, err := time.Parse("15:04", c.Time)
		if err != nil || t.Format("15:04") != c.Time {
			return false
		}
	}
	var days [8]bool
	for _, d := range c.Days {
		if d < 1 || d > 7 || days[d] {
			return false
		}
		days[d] = true
	}
	return c.CPU >= 0 && c.CPU <= 100000 && c.RAM >= 0 && c.RAM <= 1<<30
}

func (s *Service) careConfig(ctx context.Context, id string) (Care, error) {
	c := Care{Days: []int{}}
	raw, _, err := s.Store.Setting(ctx, "apps.care."+id)
	if err != nil {
		return c, err
	}
	if raw != "" && (json.Unmarshal([]byte(raw), &c) != nil || !c.valid()) {
		return Care{Days: []int{}}, svc.Conflict("invalid_care", "Bitte die App-Einstellungen für Updates und Warnungen erneut speichern.")
	}
	if c.Days == nil {
		c.Days = []int{}
	}
	return c, nil
}

var machineResources = sync.OnceValues(func() (bool, int64) {
	model, _ := os.ReadFile("/proc/device-tree/model")
	var info syscall.Sysinfo_t
	_ = syscall.Sysinfo(&info)
	return strings.Contains(string(model), "Raspberry Pi"), int64(info.Totalram) * int64(info.Unit) >> 20
})

func (s *Service) careState(ctx context.Context, id string) CareState {
	c, _ := s.careConfig(ctx, id)
	pi, total := machineResources()
	out := CareState{Care: c, Pi: pi, RAMTotalMiB: total}
	s.care.mu.Lock()
	x, ok := s.care.apps[id]
	s.care.mu.Unlock()
	if ok && s.now().Sub(x.at) < 2*time.Minute {
		out.Status = x.status
		out.CheckedAt = x.at.Unix()
	}
	return out
}

func (s *Service) SetCare(ctx context.Context, a plans.Actor, id string, c Care) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return err
	}
	if !c.valid() {
		return svc.Bad("invalid_care", "Bitte Uhrzeit, Wochentage und Warnschwellen prüfen.")
	}
	if err := s.acquire(id, "care"); err != nil {
		return err
	}
	defer s.release(id)
	if _, err := s.Store.AppByID(ctx, id); err != nil {
		return err
	}
	if c.Rollback {
		var folder string
		var err error
		if s.UpdateFolder != nil {
			folder, err = s.UpdateFolder(ctx)
		}
		if err != nil || folder == "" {
			return protectionRequired()
		}
	}
	raw, _ := json.Marshal(c)
	if err := s.Store.SetSetting(ctx, "apps.care."+id, string(raw)); err != nil {
		return err
	}
	s.resetCare(id)
	s.audit(ctx, a, "app.care", "done", map[string]any{"id": id, "care": c})
	s.publish(id)
	return nil
}

func protectionRequired() error {
	return svc.Conflict("backup_required", "Bitte zuerst unter Sicherungen den Update-Schutz mit einem Ziel einrichten.")
}
func (s *Service) resetCare(id string) {
	s.care.mu.Lock()
	defer s.care.mu.Unlock()
	delete(s.care.apps, id)
}
func (s *Service) forgetCare(ctx context.Context, id string) {
	s.resetCare(id)
	s.care.mu.Lock()
	delete(s.care.updates, id)
	s.care.mu.Unlock()
	_ = s.Store.SetSetting(ctx, "apps.availability."+id, "")
	_ = s.Store.SetSetting(ctx, "apps.care."+id, "")
	_ = s.Store.SetSetting(ctx, "apps.slot."+id, "")
}

// Docker kann zwischen zwei Prüfungen mehrfach neu starten und
// während beider Abfragen „running“ melden. Historische Zähler beim
// Dienststart zählen nicht, ebenso wenig ein einzelner Neustart.
type restartWindow struct {
	count   int
	updated time.Time
	changed time.Time
}

func (s *Service) restartLoops(ctx context.Context, cs map[string][]listedContainer) map[string]bool {
	var ids []string
	for _, list := range cs {
		for _, c := range list {
			if c.running() || c.State == "restarting" {
				ids = append(ids, c.ID)
			}
		}
	}
	details, err := s.containerDetails(ctx, ids)
	if err != nil {
		return nil
	}
	return s.care.trackRestarts(s.now(), details)
}
func (m *careMonitor) trackRestarts(now time.Time, details map[string]containerDetail) map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	loops := make(map[string]bool)
	next := make(map[string]restartWindow, len(details))
	for id, d := range details {
		last := m.restarts[id]
		x := restartWindow{count: d.RestartCount, updated: now}
		if !last.updated.IsZero() && !now.Before(last.updated) && now.Sub(last.updated) < 2*time.Minute && x.count >= last.count {
			x.changed = last.changed
			if x.count > last.count {
				loops[id] = x.count-last.count >= 2 || (!last.changed.IsZero() && now.Sub(last.changed) < 3*time.Minute)
				x.changed = now
			}
		}
		next[id] = x
	}
	m.restarts = next
	return loops
}

// RunCare beobachtet unabhängig vom optionalen automatischen Neustart.
// Pro Runde eine Containerliste und bei aktiven Warnungen eine gemeinsame Messung.
func (s *Service) RunCare(ctx context.Context) {
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		cctx, cancel := context.WithTimeout(ctx, 35*time.Second)
		s.sampleCare(cctx)
		cancel()
		timer.Reset(45 * time.Second)
	}
}

func (s *Service) sampleCare(ctx context.Context) {
	sampled := s.now()
	if s.ready() != nil {
		return
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil || len(all) == 0 {
		return
	}
	configs := map[string]Care{}
	measure := false
	for _, app := range all {
		if app.State == StateStopped {
			s.care.mu.Lock()
			if !sampled.Before(s.care.updates[app.ID]) {
				delete(s.care.updates, app.ID)
			}
			s.care.mu.Unlock()
		}
		if app.State != StateRunning || s.isBusy(app.ID) {
			s.resetCare(app.ID)
			continue
		}
		c, err := s.careConfig(ctx, app.ID)
		if err != nil {
			continue
		}
		configs[app.ID] = c
		measure = measure || c.CPU > 0 || c.RAM > 0
	}
	if len(configs) == 0 {
		return
	}
	cs, err := s.containersOf(ctx, all)
	if err != nil {
		cs = nil
	}
	loops := s.restartLoops(ctx, cs)
	usage := map[string]AppUsage{}
	if measure {
		rows, _ := s.Usage(ctx)
		for _, u := range rows {
			usage[u.ID] = u
		}
	}
	slots := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, app := range all {
		c, ok := configs[app.ID]
		if !ok || ctx.Err() != nil {
			continue
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			status := s.probe(ctx, app, cs[app.ID])
			for _, container := range cs[app.ID] {
				if loops[container.ID] {
					status = "restarting"
					break
				}
			}
			if ctx.Err() == nil && !s.isBusy(app.ID) {
				s.checkUpdated(ctx, app, sampled, status)
				s.observeContainers(ctx, app, c, usage[app.ID], status, runningSet(cs[app.ID]))
			}
		})
	}
	wg.Wait()
}

func (s *Service) observe(ctx context.Context, a store.App, c Care, u AppUsage, status string) {
	s.observeContainers(ctx, a, c, u, status, "")
}
func (s *Service) observeContainers(ctx context.Context, a store.App, c Care, u AppUsage, status, identity string) {
	now := s.now()
	s.care.mu.Lock()
	if s.care.apps == nil {
		s.care.apps = map[string]careSample{}
	}
	x := s.care.apps[a.ID]
	changed := x.status != status
	if now.Before(x.at) || now.Sub(x.at) > 90*time.Second {
		x = careSample{}
	}
	x.at, x.status = now, status
	cpu := x.cpu.trigger(now, c.CPU > 0 && u.CPUPercent != nil && *u.CPUPercent > float64(c.CPU))
	ram := x.ram.trigger(now, c.RAM > 0 && u.MemoryBytes != nil && *u.MemoryBytes > int64(c.RAM)<<20)
	if x.identity != identity {
		x.down = warningWindow{}
		x.identity = identity
	}
	first := x.down.trigger(now, c.AutoRestart && identity != "" && unavailable(status))
	retry := x.down.sent
	s.care.apps[a.ID] = x
	s.care.mu.Unlock()
	if changed {
		s.publish(a.ID)
	}
	if retry {
		if first {
			if _, allowed := s.restartBudget(ctx, a.ID); !allowed {
				s.notify(ctx, "critical", "App dauerhaft nicht erreichbar", a.Name+" reagiert nicht. Automatische Neustarts sind derzeit begrenzt. Bitte die App prüfen.")
			}
		}
		s.restartUnavailable(ctx, a, identity)
	}
	if cpu {
		s.notify(ctx, "warning", "Hohe CPU-Auslastung", fmt.Sprintf("%s nutzt seit mindestens drei Minuten mehr als %d %% CPU.", a.Name, c.CPU))
	}
	if ram {
		s.notify(ctx, "warning", "Hoher RAM-Verbrauch", fmt.Sprintf("%s nutzt seit mindestens drei Minuten mehr als %d MiB RAM.", a.Name, c.RAM))
	}
}

func (s *Service) probe(ctx context.Context, a store.App, list []listedContainer) string {
	state := "unknown"
	for _, v := range list {
		if v.State == "restarting" {
			return "restarting"
		}
		if v.health() == "unhealthy" || v.State == "dead" || v.State == "exited" && !strings.HasPrefix(v.Status, "Exited (0)") {
			state = "unhealthy"
			continue
		}
		if v.health() == "starting" && state != "unhealthy" {
			state = "starting"
		}
		if v.running() && state == "unknown" {
			state = "healthy"
		}
	}
	if state != "healthy" {
		return state
	}
	// Nur lokal veröffentlichte Ports, nie Weiterleitungen, Proxy oder externe App-URLs.
	ports := s.HTTPPorts(a)
	if a.Custom && len(ports) != 1 {
		return state
	}
	if !a.Custom && len(ports) == 0 {
		if cat, err := s.catalog(); err == nil {
			if m, ok := cat.Get(a.CatalogID); ok && m.Web != nil && m.Web.HTTPS {
				for _, p := range m.Ports {
					if p.Name == m.Web.Port && p.Protocol == "tcp" {
						ports = []int{a.Ports[portKey(p)]}
					}
				}
			}
		}
	}
	if len(ports) != 1 || ports[0] < 1 || ports[0] > 65535 {
		return state
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(ports[0]))
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if a.Custom || len(s.HTTPPorts(a)) == 0 {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", addr)
		if err != nil {
			return "unreachable"
		}
		_ = conn.Close()
		return state
	}
	tr := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 32768}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "http://"+addr+"/", nil)
	if err != nil {
		return "unknown"
	}
	res, err := tr.RoundTrip(req)
	if err != nil {
		return "unreachable"
	}
	_ = res.Body.Close()
	if res.StatusCode >= 500 {
		return "unhealthy"
	}
	return state
}

func (c Care) scheduled(t time.Time) bool {
	if len(c.Days) > 0 && !slices.Contains(c.Days, 1+(int(t.Weekday())+6)%7) {
		return false
	}
	if c.Time == "" {
		return true
	}
	at, err := time.Parse("15:04", c.Time)
	if err != nil {
		return false
	}
	minutes := 60*(t.Hour()-at.Hour()) + t.Minute() - at.Minute()
	return minutes >= 0 && minutes < 15
}
