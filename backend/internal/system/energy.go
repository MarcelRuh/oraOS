package system

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/disks"
	"oraos/internal/plans"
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
	mu       sync.Mutex
	upsState string
	upsCount int
	failed   map[string]bool
}

type EnergyInput struct {
	Action  string `json:"action"`
	ID      string `json:"id"`
	Minutes int    `json:"minutes"`
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"`
	Confirm bool   `json:"confirm"`
}
type powerConfig struct {
	Time     string          `json:"time"`
	UPS      string          `json:"ups"`
	Shutdown bool            `json:"shutdown"`
	Wake     map[string]bool `json:"wake"`
	Sleep    map[string]int  `json:"sleep"`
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
	return c, err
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
	v := EnergyView{powerConfig: c, Zone: e.S.Timezone(ctx), Dev: e.S.Dev, Cards: []PowerDevice{}, Disks: []PowerDevice{}}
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
		}
		delete(e.failed, in.ID)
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
	for id, m := range c.Sleep {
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
		}
	}
}
