package system

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Fehlende Sensoren bleiben unbekannt. Historische Firmware-Flags seit dem
// letzten Boot sind kein Beleg für eine aktuelle Störung.
type PiStatus struct {
	Model           string   `json:"model,omitempty"`
	FrequencyMHz    float64  `json:"frequencyMHz,omitempty"`
	ThrottleHistory *bool    `json:"throttleHistory,omitempty"`
	PowerHistory    *bool    `json:"powerHistory,omitempty"`
	PeakC           *float64 `json:"peakC,omitempty"`
	USBDisconnects  *int     `json:"usbDisconnects,omitempty"`
	USBLast         int64    `json:"usbLast,omitempty"`
	ObservedSince   int64    `json:"observedSince,omitempty"`
	Pi              bool     `json:"pi"`
	Undervoltage    *bool    `json:"undervoltage,omitempty"`
	Throttled       *bool    `json:"throttled,omitempty"`
	Hot             *bool    `json:"hot,omitempty"`
	LowMemory       *bool    `json:"lowMemory,omitempty"`
	HighSwap        *bool    `json:"highSwap,omitempty"`
	SDCard          *bool    `json:"sdCard,omitempty"`
	Temperature     *float64 `json:"temperatureC,omitempty"`
	Available       *uint64  `json:"availableMiB,omitempty"`
	Total           *uint64  `json:"totalMiB,omitempty"`
	SwapUsed        *uint64  `json:"swapUsedMiB,omitempty"`
	SwapTotal       *uint64  `json:"swapTotalMiB,omitempty"`
	SDWrite         *float64 `json:"sdWriteBps,omitempty"`
	Advice          []string `json:"advice,omitempty"`

	// Nur für Benachrichtigungen, nicht Teil der API.

	usbUnstable bool // derselbe Anschluss fiel wiederholt aus
}
type piMonitor struct {
	devices        map[string]string
	drops          map[string][]time.Time // Ausfälle der letzten Stunde je Anschluss
	disconnects    int
	since, lastUSB time.Time
	peak           *float64
	mu             sync.Mutex
	at             time.Time
	status         PiStatus
	card           string
	written        uint64
}

func (s *Service) PiStatus() PiStatus {
	m := &s.pi
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if s.nowFn != nil {
		now = s.nowFn()
	}
	dt := now.Sub(m.at)
	if !m.at.IsZero() && dt >= 0 && dt < 30*time.Second {
		return m.status
	}
	model := readTrim(s.sys("firmware/devicetree/base/model"))
	if !strings.HasPrefix(model, "Raspberry Pi") {
		model = readTrim(s.proc("device-tree/model"))
	}
	p := PiStatus{Pi: strings.HasPrefix(model, "Raspberry Pi")}
	if p.Pi {
		p.Model = strings.TrimRight(model, "\x00")
		if khz, err := strconv.ParseUint(readTrim(s.sys("devices/system/cpu/cpu0/cpufreq/scaling_cur_freq")), 10, 32); err == nil && khz > 0 && khz <= 10000000 {
			p.FrequencyMHz = float64(khz) / 1000
		}
		p.memory(s.meminfo())
		p.thermal(s)
		p.connections(s, m, now)
		p.card(s, m, dt)
		if p.Undervoltage != nil && *p.Undervoltage {
			p.Advice = append(p.Advice, "power")
		}
		if p.Hot != nil && *p.Hot || p.Throttled != nil && *p.Throttled && (p.Undervoltage == nil || !*p.Undervoltage) {
			p.Advice = append(p.Advice, "heat")
		}
		if p.LowMemory != nil && *p.LowMemory {
			p.Advice = append(p.Advice, "memory")
		}
		if p.HighSwap != nil && *p.HighSwap {
			p.Advice = append(p.Advice, "swap")
		}
		if p.SDCard != nil && *p.SDCard {
			if p.SDWrite != nil && *p.SDWrite >= 1<<20 {
				p.Advice = append(p.Advice, "sdBusy")
			} else {
				p.Advice = append(p.Advice, "sd")
			}
		}
	}
	m.at, m.status = now, p
	return p
}

// Ab so vielen Ausfällen desselben Anschlusses in diesem Zeitraum gilt die
// Verbindung als instabil. Einmaliges Umstecken löst damit nichts aus.
const (
	usbDrops  = 3
	usbWindow = time.Hour
)

// Count observed disappearances and device-number changes on physical
// USB ports. Do not retain serial numbers or infer whether removal was intended.
func (p *PiStatus) connections(s *Service, m *piMonitor, now time.Time) {
	if m.since.IsZero() {
		m.since = now
	}
	p.ObservedSince = m.since.Unix()
	if p.Temperature != nil && (m.peak == nil || *p.Temperature > *m.peak) {
		m.peak = new(*p.Temperature)
	}
	p.PeakC = m.peak
	root := s.sys("bus/usb/devices")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	seen := map[string]string{}
	for _, e := range entries {
		n := e.Name()
		if !strings.Contains(n, "-") || strings.Contains(n, ":") {
			continue
		}
		id := readTrim(filepath.Join(root, n, "devnum"))
		if id == "" {
			return
		}
		seen[n] = id
	}
	for k, id := range m.devices {
		if seen[k] != id {
			m.disconnects++
			m.lastUSB = now
			// Fällt ein Hub aus, verschwinden alle Geräte dahinter mit. Das ist
			// ein Ausfall des Hubs, nicht einer je Gerät.
			if i := strings.LastIndexByte(k, '.'); i > 0 {
				if hub, ok := m.devices[k[:i]]; ok && seen[k[:i]] != hub {
					continue
				}
			}
			if m.drops == nil {
				m.drops = map[string][]time.Time{}
			}
			m.drops[k] = append(m.drops[k], now)
		}
	}
	for k, at := range m.drops {
		at = slices.DeleteFunc(at, func(t time.Time) bool { return now.Sub(t) >= usbWindow })
		if len(at) == 0 {
			delete(m.drops, k)
			continue
		}
		m.drops[k] = at
		p.usbUnstable = p.usbUnstable || len(at) >= usbDrops
	}
	m.devices = seen
	p.USBDisconnects = new(m.disconnects)
	if !m.lastUSB.IsZero() {
		p.USBLast = m.lastUSB.Unix()
	}
}

func (p *PiStatus) memory(info map[string]uint64) {
	total := info["MemTotal"]
	if avail, ok := info["MemAvailable"]; ok && total > 0 && avail <= total {
		p.Total, p.Available = new(total>>20), new(avail>>20)
		p.LowMemory = new(avail < total/10)
	}
	total, ok := info["SwapTotal"]
	if free, found := info["SwapFree"]; ok && found && free <= total {
		p.SwapTotal, p.SwapUsed = new(total>>20), new((total-free)>>20)
		p.HighSwap = new(total > 0 && free <= total/4)
	}
}

func (p *PiStatus) card(s *Service, m *piMonitor, dt time.Duration) {
	entries, err := os.ReadDir(s.sys("block"))
	if err != nil {
		return
	}
	p.SDCard = new(false)
	before := m.card
	m.card = ""
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "mmcblk") {
			continue
		}
		path := s.sys("block/" + e.Name())
		switch readTrim(path + "/device/type") {
		case "SD":
		case "":
			p.SDCard = nil
			continue
		default:
			continue
		}
		p.SDCard = new(true)
		fields := strings.Fields(readTrim(path + "/stat"))
		if len(fields) < 7 {
			return
		}
		sectors, err := strconv.ParseUint(fields[6], 10, 64)
		if err != nil {
			return
		}
		if before == e.Name() && dt >= 30*time.Second && dt <= 3*time.Minute && sectors >= m.written {
			p.SDWrite = new(float64(sectors-m.written) * 512 / dt.Seconds())
		}
		m.card, m.written = e.Name(), sectors
		return
	}
}

func (p *PiStatus) thermal(s *Service) {
	for _, t := range s.temps() {
		if strings.HasPrefix(t.Label, "Prozessor") && t.Celsius < 150 {
			p.Temperature = new(t.Celsius)
			p.Hot = new(t.Celsius >= 80)
			break
		}
	}
	if !s.Dev && s.SysRoot == "" && s.ProcRoot == "" {
		if flags, ok := piFirmware(); ok {
			p.flags(flags)
		}
	}
	chips, _ := filepath.Glob(s.sys("class/hwmon/hwmon*"))
	for _, dir := range chips {
		if readTrim(dir+"/name") == "rpi_volt" {
			v := readTrim(dir + "/in0_lcrit_alarm")
			if v == "1" || v == "0" && p.Undervoltage == nil {
				p.Undervoltage = new(v == "1")
			}
		}
	}
	devices, _ := filepath.Glob(s.sys("class/thermal/cooling_device*"))
	for _, d := range devices {
		if strings.HasPrefix(readTrim(d+"/type"), "thermal-cpufreq") || strings.HasPrefix(readTrim(d+"/type"), "cpufreq") {
			if state, err := strconv.Atoi(readTrim(d + "/cur_state")); err == nil && state > 0 {
				p.Throttled, p.Hot = new(true), new(true)
			}
		}
	}
}
func (p *PiStatus) flags(bits uint32) {
	p.PowerHistory = new(bits&(1<<16) != 0)
	p.Undervoltage = new(bits&1 != 0)
	p.Throttled = new(bits&4 != 0)
	p.ThrottleHistory = new(bits&(1<<18) != 0)
	if bits&8 != 0 {
		p.Hot = new(true)
	}
}

// Linux arm64: IOCTL_MBOX_PROPERTY (_IOWR(100, 0, char *)).
// Einziger, fester GET_THROTTLED-Tag ohne Löschen gespeicherter Flags.
// https://github.com/raspberrypi/linux/blob/rpi-6.12.y/drivers/char/broadcom/vcio.c
func piFirmware() (uint32, bool) {
	fd, err := unix.Open("/dev/vcio", unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return 0, false
	}
	defer unix.Close(fd)
	msg := [7]uint32{28, 0, 0x00030046, 4, 0, 0, 0}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), 0xc0086400, uintptr(unsafe.Pointer(&msg[0])))
	return msg[5], errno == 0 && msg[1] == 0x80000000 && msg[4] == 0x80000004
}

// Pro Störung nur einmal benachrichtigen. Speicher- und Schreibspitzen
// erst nach mehreren Messungen melden. Keine Nachrichten für fehlende Werte.
type piAlert struct {
	since, last time.Time
	sent        bool
}

func (a *piAlert) trigger(now time.Time, on bool, delay time.Duration) bool {
	if !on {
		a.since = time.Time{}
		a.sent = false
		return false
	}
	if a.since.IsZero() {
		a.since = now
	}
	if !a.sent && now.Sub(a.since) >= delay && now.Sub(a.last) >= time.Hour {
		a.sent, a.last = true, now
		return true
	}
	return false
}

type piNotice struct {
	key, level, msg string
	on              bool
	delay           time.Duration
	// Merker der Firmware bleibt bis zum Neustart gesetzt: nur melden, wenn er
	// neu ist und die akute Meldung (now) nicht schon dasselbe gesagt hat.
	history, now bool
}

func isSet(b *bool) bool { return b != nil && *b }

func (p *PiStatus) notices() []piNotice {
	advice := func(k string) bool { return slices.Contains(p.Advice, k) }
	heat := "Hohe Temperatur erkannt"
	if isSet(p.Throttled) {
		heat = "Der Prozessor wird gedrosselt"
	}
	if p.Temperature != nil {
		heat += fmt.Sprintf(" (%.0f °C)", *p.Temperature)
	}
	usb := "Derselbe USB-Anschluss hat innerhalb einer Stunde mindestens dreimal die Verbindung verloren. Falls nichts absichtlich abgezogen wurde: "
	if isSet(p.Undervoltage) || isSet(p.PowerHistory) {
		usb += "Auch Unterspannung wurde registriert – zuerst das Netzteil prüfen, dann USB-Kabel und Hub."
	} else {
		usb += "USB-Kabel, Hub und Stromversorgung der angeschlossenen Geräte prüfen."
	}
	return []piNotice{
		{key: "power", level: "critical", msg: "Unterspannung erkannt. Bitte Netzteil und Stromkabel prüfen.", on: advice("power")},
		{key: "powerHistory", level: "warning", msg: "Die Stromversorgung war kurzzeitig zu schwach (Unterspannung zwischen zwei Messungen). Bitte Netzteil und Stromkabel prüfen.",
			on: isSet(p.PowerHistory), history: true, now: isSet(p.Undervoltage)},
		{key: "heat", level: "critical", msg: heat + ". Bitte Kühlung und Auslastung prüfen.", on: advice("heat")},
		// Ohne registrierte Unterspannung bleibt als Ursache nur die Temperatur.
		{key: "heatHistory", level: "warning", msg: "Der Prozessor wurde wegen Hitze kurzzeitig gedrosselt. Bitte Kühlung und Auslastung prüfen.",
			on: isSet(p.ThrottleHistory) && p.PowerHistory != nil && !*p.PowerHistory, history: true, now: advice("heat")},
		{key: "usb", level: "warning", msg: usb, on: p.usbUnstable},
		{key: "memory", level: "critical", msg: "Weniger als 10 % RAM verfügbar. Bitte den App-Verbrauch prüfen.", on: advice("memory"), delay: 3 * time.Minute},
		{key: "swap", level: "warning", msg: "Der Auslagerungsspeicher ist zu mindestens 75 % belegt. Bitte nicht benötigte Apps anhalten.", on: advice("swap"), delay: 3 * time.Minute},
		{key: "sdBusy", level: "warning", msg: "Anhaltend hohe Schreiblast auf der SD-Karte. App-Daten auf einer SSD ablegen.", on: advice("sdBusy"), delay: 5 * time.Minute},
	}
}

type piWatch struct{ alerts map[string]*piAlert }

// due liefert die jetzt fälligen Meldungen. booted: Das Gerät ist gerade erst
// gestartet. Sonst gelten schon gesetzte Merker als bekannt, damit ein Neustart
// des Dienstes sie nicht erneut meldet.
func (w *piWatch) due(now time.Time, p PiStatus, booted bool) []piNotice {
	first := w.alerts == nil
	if first {
		w.alerts = map[string]*piAlert{}
	}
	var out []piNotice
	for _, v := range p.notices() {
		a := w.alerts[v.key]
		if a == nil {
			a = &piAlert{}
			w.alerts[v.key] = a
		}
		if v.history && v.on && (v.now || first && !booted) {
			a.since, a.sent = now, true
			continue
		}
		if a.trigger(now, v.on, v.delay) {
			out = append(out, v)
		}
	}
	return out
}

func (s *Service) WatchPi(ctx context.Context, n Notifier) {
	if s.Dev || n == nil || !s.PiStatus().Pi {
		return
	}
	tick := time.NewTicker(45 * time.Second)
	defer tick.Stop()
	up, _, _ := strings.Cut(readTrim(s.proc("uptime")), " ")
	sec, err := strconv.ParseFloat(up, 64)
	booted := err == nil && sec < 15*60
	var w piWatch
	for {
		for _, v := range w.due(time.Now(), s.PiStatus(), booted) {
			n.Notify(ctx, v.level, "Raspberry Pi", v.msg, "system")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
