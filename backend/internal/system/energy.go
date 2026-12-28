package system

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"oraos/internal/disks"
	"oraos/internal/plans"
	"oraos/internal/smart"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Energieaktionen sind einzeln bestätigt. Ohne ausdrückliche Auswahl
// setzt auch der Dienststart weder Standby-Zeiten noch Wake-on-LAN.
type Energy struct {
	S        *Service
	Network  *Network
	Identify func(context.Context) (*disks.Inventory, error)
	LockDisk func(string, func() error) error
	Busy     func(context.Context) string
	Notify   Notifier
	// SMART sagt, ob eine Platte gerade schläft, ohne sie zu wecken (optional).
	SMART    *smart.Service
	mu       sync.Mutex
	upsState string
	upsCount int
	failed   map[string]bool
	// applied: Wartezeit, die ein Zeitplan zuletzt an die Platte gegeben hat.
	applied map[string]sleepApplied
	diskSeq func(string) uint64
	// retry: vor diesem Zeitpunkt nicht erneut versuchen.
	retry map[string]time.Time
}

type EnergyInput struct {
	Action  string `json:"action"`
	ID      string `json:"id"`
	Minutes int    `json:"minutes"`
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"`
	Confirm bool   `json:"confirm"`
	// Plan gehört zu „plan“; „plan-delete“ braucht nur die ID.
	Plan *SleepPlan `json:"plan"`
}

// SleepPlan setzt für ein wiederkehrendes Zeitfenster eine andere Wartezeit
// bis zum Ruhezustand. Er schaltet nie aus und weckt keine Platte: Die neue
// Wartezeit wird erst übergeben, wenn die Platte ohnehin läuft.
type SleepPlan struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Days    []int    `json:"days"` // Starttage, 0 = Sonntag
	From    string   `json:"from"` // HH:MM in der Zeitzone des Servers
	To      string   `json:"to"`   // früher als From: bis zum Folgetag; gleich: 24 Stunden
	Minutes int      `json:"minutes"`
	Disks   []string `json:"disks"`
	Enabled bool     `json:"enabled"`
}
type powerConfig struct {
	Time     string          `json:"time"`
	UPS      string          `json:"ups"`
	Shutdown bool            `json:"shutdown"`
	Wake     map[string]bool `json:"wake"`
	Sleep    map[string]int  `json:"sleep"`
	Plans    []SleepPlan     `json:"plans"`
}
type PowerDevice struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Failed bool   `json:"failed"`
}
type EnergyView struct {
	powerConfig
	Zone      string        `json:"zone"`
	Disks     []PowerDevice `json:"disks"`
	Cards     []PowerDevice `json:"cards"`
	Status    string        `json:"status"`
	Charge    *int          `json:"charge,omitempty"`
	ScanError bool          `json:"scanError"`
	Dev       bool          `json:"dev"`
	// ActivePlans sind die IDs der Zeitpläne, deren Fenster gerade läuft.
	ActivePlans []string `json:"activePlans"`
}

const energyKey = "power.options"

var upsName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$")

func (e *Energy) load(ctx context.Context) (powerConfig, error) {
	c := powerConfig{Wake: map[string]bool{}, Sleep: map[string]int{}}
	v, ok, err := e.S.Store.Setting(ctx, energyKey)
	if err == nil && ok {
		err = json.Unmarshal([]byte(v), &c)
	}
	if c.Wake == nil || c.Sleep == nil {
		return c, fmt.Errorf("Energieeinstellungen ungültig")
	}
	if c.Plans == nil {
		c.Plans = []SleepPlan{}
	}
	return c, err
}

const (
	maxPlans     = 20
	maxPlanDisks = 64
	asleepPause  = 2 * time.Minute
	failedPause  = 10 * time.Minute
)

// active sagt, ob das Zeitfenster zum Ortszeitpunkt now läuft.
func (p SleepPlan) active(now time.Time) bool {
	if !p.Enabled {
		return false
	}
	day, clock := int(now.Weekday()), now.Format("15:04")
	if p.From < p.To {
		return slices.Contains(p.Days, day) && clock >= p.From && clock < p.To
	}
	return slices.Contains(p.Days, day) && clock >= p.From ||
		slices.Contains(p.Days, (day+6)%7) && clock < p.To
}

// sleepFor liefert die gerade gültige Wartezeit einer Platte. covered heißt:
// Mindestens ein eingeschalteter Zeitplan ist für sie zuständig. Bei mehreren
// laufenden Fenstern gewinnt „wach lassen“, sonst die kürzere Wartezeit.
func (c powerConfig) sleepFor(id string, now time.Time) (minutes int, covered bool) {
	minutes = c.Sleep[id]
	planned, inside := 0, false
	for _, p := range c.Plans {
		if !p.Enabled || !slices.Contains(p.Disks, id) {
			continue
		}
		covered = true
		if !p.active(now) {
			continue
		}
		switch {
		case !inside:
			planned, inside = p.Minutes, true
		case planned == 0 || p.Minutes == 0:
			planned = 0
		default:
			planned = min(planned, p.Minutes)
		}
	}
	if inside {
		minutes = planned
	}
	return minutes, covered
}

func (e *Energy) localTime(ctx context.Context, now time.Time) time.Time {
	loc, err := time.LoadLocation(e.S.Timezone(ctx))
	if err != nil {
		return now
	}
	return now.In(loc)
}

// savePlan prüft den Zeitplan und übernimmt ihn in die Einstellungen.
func (e *Energy) savePlan(ctx context.Context, c *powerConfig, in *SleepPlan) error {
	if in == nil {
		return svc.Bad("plan", "Der Zeitplan fehlt.")
	}
	p := *in
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || !utf8.ValidString(p.Name) || utf8.RuneCountInString(p.Name) > 40 || strings.ContainsFunc(p.Name, unicode.IsControl) {
		return svc.Bad("plan_name", "Gib dem Zeitplan einen Namen mit höchstens 40 Zeichen.")
	}
	p.Days = slices.Compact(slices.Sorted(slices.Values(p.Days)))
	if len(p.Days) == 0 || p.Days[0] < 0 || p.Days[len(p.Days)-1] > 6 {
		return svc.Bad("plan_days", "Wähle mindestens einen Wochentag.")
	}
	if !autoTimeRe.MatchString(p.From) || !autoTimeRe.MatchString(p.To) {
		return svc.Bad("time", "Wähle eine Uhrzeit.")
	}
	if !slices.Contains([]int{0, 10, 20, 30, 60}, p.Minutes) {
		return svc.Bad("plan_minutes", "Wähle eine der angebotenen Wartezeiten.")
	}
	p.Disks = slices.Compact(slices.Sorted(slices.Values(p.Disks)))
	if len(p.Disks) == 0 || len(p.Disks) > maxPlanDisks {
		return svc.Bad("plan_disks", "Wähle mindestens eine Festplatte.")
	}
	at := -1
	var known []string
	if p.ID != "" {
		at = slices.IndexFunc(c.Plans, func(o SleepPlan) bool { return o.ID == p.ID })
		if at < 0 {
			return svc.NotFound("plan_unknown", "Den Zeitplan gibt es nicht mehr.")
		}
		known = c.Plans[at].Disks
	} else if len(c.Plans) >= maxPlans {
		return svc.Conflict("plan_limit", "Mehr als 20 Zeitpläne sind nicht möglich.")
	}
	// Schon eingeplante Platten dürfen gerade fehlen, neue müssen passen.
	if slices.ContainsFunc(p.Disks, func(id string) bool { return !slices.Contains(known, id) }) {
		inv, err := e.Identify(ctx)
		if err != nil {
			return err
		}
		for _, id := range p.Disks {
			if slices.Contains(known, id) {
				continue
			}
			if d, ok := inv.Lookup(id); !ok || !sleepOK(inv, d) {
				return svc.Conflict("disk_unavailable", "Nur SATA-Festplatten außerhalb des Systems sind erlaubt.")
			}
		}
	}
	if at >= 0 {
		c.Plans[at] = p
		return nil
	}
	p.ID = strings.ToLower(rand.Text()[:12])
	c.Plans = append(c.Plans, p)
	return nil
}

// asleep fragt die Platte so ab, dass sie dabei nicht anläuft. Ohne sichere
// Auskunft gilt ein Fehler; dann bleibt die Platte unberührt.
func (e *Energy) asleep(ctx context.Context, id string) (bool, error) {
	if e.S.Dev {
		return false, nil
	}
	e.mu.Lock()
	if e.SMART == nil {
		e.SMART = smart.NewService(e.S.Run, smart.DefaultTTL, 1)
	}
	health := e.SMART
	e.mu.Unlock()
	inv, err := e.Identify(ctx)
	if err != nil {
		return false, err
	}
	d, ok := inv.Lookup(id)
	if !ok || !sleepOK(inv, d) {
		return false, errDiskGone
	}
	r, err := health.Refresh(ctx, smart.Target{ByID: d.ByID, Serial: d.Serial})
	if err != nil {
		return false, err
	}
	if r == nil || !r.Standby && !r.Supported {
		return false, errors.New("Ruhezustand nicht feststellbar")
	}
	return r.Standby, nil
}

var errDiskGone = errors.New("Festplatte nicht verfügbar")

type sleepApplied struct {
	minutes  int
	sequence uint64
}

// diskGeneration bemerkt ein erneutes Anschließen unter derselben ID.
// stat und das Kernelattribut lesen keine Daten von der Platte selbst.
func (e *Energy) diskGeneration(id string) uint64 {
	if e.S.Dev {
		return 0
	}
	if e.diskSeq != nil {
		return e.diskSeq(id)
	}
	if _, err := sysexec.ParseByID(id); err != nil {
		return 0
	}
	var st unix.Stat_t
	if unix.Stat(id, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK {
		return 0
	}
	path := fmt.Sprintf("/sys/dev/block/%d:%d/diskseq", unix.Major(st.Rdev), unix.Minor(st.Rdev))
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	return n
}

// nextPlanned wählt eine Platte, deren Wartezeit nicht zum Zeitplan passt.
func (e *Energy) nextPlanned(ctx context.Context, now, local time.Time) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, err := e.load(ctx)
	if err != nil {
		return "", err
	}
	ids := map[string]bool{}
	for _, p := range c.Plans {
		if p.Enabled {
			for _, id := range p.Disks {
				ids[id] = true
			}
		}
	}
	for id := range e.applied {
		ids[id] = true
	}
	for id := range e.retry {
		if !ids[id] {
			delete(e.retry, id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		if wait := e.retry[id].Sub(now); wait > 0 && wait <= failedPause {
			continue
		}
		want, covered := c.sleepFor(id, local)
		have, set := e.applied[id]
		if set && have.minutes == want && (!covered || have.sequence == e.diskGeneration(id)) {
			if !covered {
				delete(e.applied, id) // Grundeinstellung gilt wieder, fertig
			}
			continue
		}
		return id, nil
	}
	return "", nil
}

// runPlans gleicht höchstens eine Platte je Takt an. Schlafende Platten
// bleiben liegen, bis sie von selbst laufen: Schon das Setzen der Wartezeit
// kann ein Laufwerk hochdrehen.
func (e *Energy) runPlans(ctx context.Context, now time.Time) error {
	local := e.localTime(ctx, now)
	id, err := e.nextPlanned(ctx, now, local)
	if err != nil || id == "" {
		return err
	}
	sequence := e.diskGeneration(id)
	sleeping, err := e.asleep(ctx, id)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.retry == nil {
		e.retry = map[string]time.Time{}
	}
	if err != nil {
		e.retry[id] = now.Add(failedPause)
		if errors.Is(err, errDiskGone) {
			// Nach dem Wiederanstecken gilt an der Platte wieder ihr Werkswert.
			delete(e.applied, id)
			return nil
		}
		if ctx.Err() == nil {
			if e.failed == nil {
				e.failed = map[string]bool{}
			}
			e.failed[id] = true
		}
		return err
	}
	if sleeping {
		e.retry[id] = now.Add(asleepPause)
		return nil
	}
	// Seit der Auswahl kann jemand den Plan geändert haben.
	c, err := e.load(ctx)
	if err != nil {
		return err
	}
	want, covered := c.sleepFor(id, local)
	if e.diskGeneration(id) != sequence {
		return nil // zwischenzeitlich ausgetauscht, im nächsten Takt neu prüfen
	}
	if have, set := e.applied[id]; set && have.minutes == want && have.sequence == sequence || !set && !covered {
		return nil
	}
	if e.failed == nil {
		e.failed = map[string]bool{}
	}
	if err := e.applyDevice(ctx, EnergyInput{Action: "standby", ID: id, Minutes: want}); err != nil {
		e.failed[id] = true
		e.retry[id] = now.Add(failedPause)
		return err
	}
	delete(e.failed, id)
	delete(e.retry, id)
	if e.applied == nil {
		e.applied = map[string]sleepApplied{}
	}
	if covered {
		e.applied[id] = sleepApplied{minutes: want, sequence: sequence}
	} else {
		delete(e.applied, id)
	}
	return nil
}

func sleepOK(inv *disks.Inventory, d *disks.Disk) bool {
	return !inv.FailClosed && inv.Container == "" && d.Rotational && !d.Removable && d.Transport == "sata" && d.Serial != "" && d.ByID != "" &&
		(d.Role == disks.RoleAvailable || d.Role == disks.RoleInUse && d.Pool != "" && !slices.Contains(inv.SystemPools, d.Pool))
}
func (e *Energy) View(ctx context.Context) (EnergyView, error) {
	e.mu.Lock()
	c, err := e.load(ctx)
	failed := make(map[string]bool)
	for id, b := range e.failed {
		failed[id] = b
	}
	e.mu.Unlock()
	if err != nil {
		return EnergyView{}, err
	}
	v := EnergyView{powerConfig: c, Zone: e.S.Timezone(ctx), Dev: e.S.Dev, Cards: []PowerDevice{}, Disks: []PowerDevice{}, ActivePlans: []string{}}
	local := e.localTime(ctx, time.Now())
	for _, p := range c.Plans {
		if p.active(local) {
			v.ActivePlans = append(v.ActivePlans, p.ID)
		}
	}
	n, err := e.Network.Get(ctx)
	if err != nil {
		return EnergyView{}, err
	}
	for _, nic := range n.Interfaces {
		if nic.MAC != "" {
			v.Cards = append(v.Cards, PowerDevice{nic.MAC, nic.Name + " · " + nic.MAC, failed[nic.MAC]})
		}
	}
	inv, err := e.Identify(ctx)
	if err != nil || inv.FailClosed {
		v.ScanError = true
	} else {
		for _, d := range inv.Disks {
			if sleepOK(inv, d) {
				v.Disks = append(v.Disks, PowerDevice{d.ByID, d.Label(), failed[d.ByID]})
			}
		}
	}
	if c.UPS != "" {
		v.Status, v.Charge = readUPS(ctx, c.UPS)
	}
	return v, nil
}

func (e *Energy) applyDevice(ctx context.Context, in EnergyInput) error {
	run := func(cmd sysexec.Cmd) error {
		if e.S.Dev {
			return nil
		}
		_, err := svc.Do(ctx, e.S.Run, "energy."+in.Action, cmd)
		return svc.Failed("Das Gerät konnte die Einstellung nicht übernehmen. Prüfe, ob es die Funktion unterstützt.", err)
	}
	if in.Action == "wake" {
		n, err := e.Network.Get(ctx)
		if err != nil {
			return err
		}
		var name string
		for _, nic := range n.Interfaces {
			if nic.MAC == in.ID && in.ID != "" {
				if name != "" {
					return svc.Conflict("duplicate_mac", "Die MAC-Adresse ist nicht eindeutig.")
				}
				name = nic.Name
			}
		}
		cmd, err := sysexec.WakeOnLAN(name, in.Enabled)
		if err != nil {
			return svc.Bad("invalid_card", "Wähle eine vorhandene Netzwerkkarte.")
		}
		return run(cmd)
	}
	cmd, err := sysexec.Standby(in.ID, in.Minutes)
	if err != nil {
		return svc.Bad("invalid_disk", "Wähle eine Datenplatte und eine gültige Wartezeit.")
	}
	return e.LockDisk(in.ID, func() error {
		inv, err := e.Identify(ctx)
		if err != nil {
			return err
		}
		d, ok := inv.Lookup(in.ID)
		if !ok || !sleepOK(inv, d) {
			return svc.Conflict("disk_unavailable", "Nur SATA-Festplatten außerhalb des Systems sind erlaubt.")
		}
		return run(cmd)
	})
}

func (e *Energy) Change(ctx context.Context, a plans.Actor, in EnergyInput) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Nur Verwalter dürfen Energieeinstellungen ändern.")
	}
	if !in.Confirm {
		return svc.Bad("confirm", "Bestätige die Änderung.")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	c, err := e.load(ctx)
	if err != nil {
		return err
	}
	switch in.Action {
	case "schedule":
		if in.Time != "" && !autoTimeRe.MatchString(in.Time) {
			return svc.Bad("time", "Wähle eine Uhrzeit.")
		}
		c.Time = in.Time
	case "ups":
		if (in.ID != "" && !upsName.MatchString(in.ID)) || (in.ID == "" && in.Enabled) {
			return svc.Bad("ups", "Gib den lokalen USV-Namen aus NUT an.")
		}
		if in.Enabled {
			if status, _ := readUPS(ctx, in.ID); status == "" || isLow(status) {
				return svc.Conflict("ups_offline", "Die USV muss erreichbar und außerhalb des kritischen Zustands sein.")
			}
		}
		c.UPS = in.ID
		c.Shutdown = in.Enabled
		e.upsState, e.upsCount = "", 0
	case "wake", "standby":
		if err = e.applyDevice(ctx, in); err != nil {
			return err
		}
		if in.Action == "wake" {
			c.Wake[in.ID] = in.Enabled
		} else {
			c.Sleep[in.ID] = in.Minutes
			if _, set := e.applied[in.ID]; set {
				// Die Platte hat jetzt diesen Wert; ein laufender Plan setzt seinen neu.
				e.applied[in.ID] = sleepApplied{minutes: in.Minutes, sequence: e.diskGeneration(in.ID)}
			}
			delete(e.retry, in.ID)
		}
		delete(e.failed, in.ID)
	case "plan":
		if err = e.savePlan(ctx, &c, in.Plan); err != nil {
			return err
		}
		clear(e.retry)
	case "plan-delete":
		at := slices.IndexFunc(c.Plans, func(p SleepPlan) bool { return p.ID == in.ID && p.ID != "" })
		if at < 0 {
			return svc.NotFound("plan_unknown", "Den Zeitplan gibt es nicht mehr.")
		}
		c.Plans = slices.Delete(c.Plans, at, at+1)
		clear(e.retry)
	default:
		return svc.Bad("action", "Unbekannte Energieeinstellung.")
	}
	ctx = context.WithoutCancel(ctx)
	b, err := json.Marshal(c)
	if err == nil {
		err = e.S.Store.SetSetting(ctx, energyKey, string(b))
	}
	if err != nil {
		return svc.Internal("Die Einstellung wurde nicht dauerhaft gespeichert.", err)
	}
	return svc.Audit(ctx, e.S.Store, e.S.log(), a, "energy."+in.Action, "done", c)
}

func (e *Energy) restore(ctx context.Context) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, err := e.load(ctx)
	if err != nil {
		e.S.log().Error("Energieeinstellungen nicht lesbar", "err", err)
		return
	}
	e.failed = map[string]bool{}
	for mac, v := range c.Wake {
		if err := e.applyDevice(ctx, EnergyInput{Action: "wake", ID: mac, Enabled: v}); err != nil {
			e.failed[mac] = true
		}
	}
	now := e.localTime(ctx, time.Now())
	for id, m := range c.Sleep {
		if _, covered := c.sleepFor(id, now); covered {
			continue // übernimmt runPlans, ohne die Platte zu wecken
		}
		if err := e.applyDevice(ctx, EnergyInput{Action: "standby", ID: id, Minutes: m}); err != nil {
			e.failed[id] = true
		}
	}
	if len(e.failed) > 0 {
		e.S.log().Warn("Energieeinstellungen teilweise nicht übernommen", "anzahl", len(e.failed))
	}
}

// Die Adresse ist fest. Keine Verbindungen zu vom Browser gewählten Zielen.
func readUPS(ctx context.Context, id string) (string, *int) {
	if !upsName.MatchString(id) {
		return "", nil
	}
	d := net.Dialer{Timeout: time.Second}
	conn, err := d.DialContext(ctx, "tcp", "127.0.0.1:3493")
	if err != nil {
		return "", nil
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	return nutValues(bufio.NewReader(conn), conn, id)
}
func nutValues(r *bufio.Reader, w interface{ Write([]byte) (int, error) }, id string) (string, *int) {
	get := func(key string) string {
		prefix := "VAR " + id + " " + key
		if _, err := fmt.Fprintln(w, "GET "+prefix); err != nil {
			return ""
		}
		b, err := r.ReadSlice('\n')
		if err != nil {
			return ""
		}
		raw, ok := strings.CutPrefix(strings.TrimSpace(string(b)), prefix+" ")
		if !ok {
			return ""
		}
		v, _ := strconv.Unquote(raw)
		return v
	}
	status := get("ups.status")
	if status == "" {
		return "", nil
	}
	charge, err := strconv.Atoi(get("battery.charge"))
	if err != nil || charge < 0 || charge > 100 {
		return status, nil
	}
	return status, &charge
}
func isLow(status string) bool {
	words := strings.Fields(status)
	return slices.Contains(words, "FSD") || slices.Contains(words, "OB") && slices.Contains(words, "LB")
}

// Zwei gleiche Zustände abwarten. Bei Funkstille niemals abschalten.
// Eine Warnung je Zustandswechsel, weitere Abschaltversuche höchstens minütlich.
func (e *Energy) observeUPS(ctx context.Context, status string, auto bool) bool {
	state, level, msg := "normal", "warning", ""
	switch {
	case status == "":
		state, msg = "offline", "Der lokale NUT-Dienst liefert keinen USV-Status. Prüfe die Stromversorgung und die Verbindung."
	case isLow(status):
		state, level, msg = "critical", "critical", "Die USV meldet einen kritischen Zustand. Prüfe die Stromversorgung."
	case slices.Contains(strings.Fields(status), "OB"):
		state, msg = "battery", "Der Server läuft im Akkubetrieb."
	}
	if state != e.upsState {
		e.upsState, e.upsCount = state, 0
	}
	e.upsCount++
	if e.upsCount == 2 && msg != "" && e.Notify != nil {
		e.Notify.Notify(ctx, level, "Unterbrechungsfreie Stromversorgung", msg, "system")
	}
	return auto && state == "critical" && e.upsCount >= 2 && (e.upsCount-2)%4 == 0
}

func (e *Energy) step(ctx context.Context, now time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, err := e.load(ctx)
	if err != nil {
		return err
	}
	reason := ""
	if c.UPS != "" {
		status, _ := readUPS(ctx, c.UPS)
		if e.observeUPS(ctx, status, c.Shutdown) {
			reason = "ups"
		}
	}
	if reason == "" && c.Time != "" {
		loc, err := time.LoadLocation(e.S.Timezone(ctx))
		if err != nil {
			return err
		}
		now = now.In(loc)
		if now.Format("15:04") == c.Time {
			// Auch nach einem Neustart oder bei Zeitumstellung nur einmal pro Tag.
			date := now.Format("2006-01-02")
			last, _, err := e.S.Store.Setting(ctx, "power.lastDate")
			if err != nil || date <= last {
				return err
			}
			if err = e.S.Store.SetSetting(ctx, "power.lastDate", date); err != nil {
				return err
			}
			reason = "schedule"
		}
	}
	if reason == "" {
		return nil
	}
	if e.Busy != nil {
		if why := e.Busy(ctx); why != "" {
			err = svc.Conflict("busy", why)
		}
	}
	if err == nil {
		actor := svc.System
		actor.Admin = true
		err = e.S.Power(ctx, actor, "poweroff")
	}
	event := "requested"
	if err != nil {
		event = "skipped"
		if e.Notify != nil && (reason == "schedule" || e.upsCount == 2) {
			msg := "Die Abschaltzeit wurde übersprungen. Prüfe laufende Aufträge und das Systemprotokoll."
			level := "warning"
			if reason == "ups" {
				msg = "Die USV meldet einen kritischen Zustand. Bitte prüfe laufende Aufträge und fahre das Gerät sicher herunter."
				level = "critical"
			}
			e.Notify.Notify(ctx, level, "Automatisches Ausschalten fehlgeschlagen", msg, "system")
		}
	}
	_ = svc.Audit(ctx, e.S.Store, e.S.log(), svc.System, "energy."+reason, event, nil)
	return err
}
func (e *Energy) Run(ctx context.Context) {
	e.restore(ctx)
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if err := e.step(ctx, now); err != nil && ctx.Err() == nil {
				e.S.log().Warn("Energieautomatik", "err", err)
			}
			if err := e.runPlans(ctx, now); err != nil && ctx.Err() == nil {
				e.S.log().Warn("Zeitplan für den Ruhezustand", "err", err)
			}
		}
	}
}
