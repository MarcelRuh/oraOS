package system

import (
	"context"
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
	Pi           bool     `json:"pi"`
	Undervoltage *bool    `json:"undervoltage,omitempty"`
	Throttled    *bool    `json:"throttled,omitempty"`
	Hot          *bool    `json:"hot,omitempty"`
	LowMemory    *bool    `json:"lowMemory,omitempty"`
	HighSwap     *bool    `json:"highSwap,omitempty"`
	SDCard       *bool    `json:"sdCard,omitempty"`
	Temperature  *float64 `json:"temperatureC,omitempty"`
	Available    *uint64  `json:"availableMiB,omitempty"`
	Total        *uint64  `json:"totalMiB,omitempty"`
	SwapUsed     *uint64  `json:"swapUsedMiB,omitempty"`
	SwapTotal    *uint64  `json:"swapTotalMiB,omitempty"`
	SDWrite      *float64 `json:"sdWriteBps,omitempty"`
	Advice       []string `json:"advice,omitempty"`
}
type piMonitor struct {
	mu      sync.Mutex
	at      time.Time
	status  PiStatus
	card    string
	written uint64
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
	p := PiStatus{Pi: strings.HasPrefix(readTrim(s.sys("firmware/devicetree/base/model")), "Raspberry Pi") || strings.HasPrefix(readTrim(s.proc("device-tree/model")), "Raspberry Pi")}
	if p.Pi {
		p.memory(s.meminfo())
		p.thermal(s)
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
	p.Undervoltage = new(bits&1 != 0)
	p.Throttled = new(bits&4 != 0)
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
func (s *Service) WatchPi(ctx context.Context, n Notifier) {
	if s.Dev || n == nil || !s.PiStatus().Pi {
		return
	}
	tick := time.NewTicker(45 * time.Second)
	defer tick.Stop()
	alerts := map[string]*piAlert{}
	for {
		p := s.PiStatus()
		for _, v := range []struct {
			key, level, msg string
			delay           time.Duration
		}{
			{"power", "critical", "Unterspannung erkannt. Bitte Netzteil und Stromkabel prüfen.", 0},
			{"heat", "critical", "Hohe Temperatur oder Drosselung erkannt. Bitte Kühlung und Auslastung prüfen.", 0},
			{"memory", "critical", "Weniger als 10 % RAM verfügbar. Bitte den App-Verbrauch prüfen.", 3 * time.Minute},
			{"swap", "warning", "Der Auslagerungsspeicher ist zu mindestens 75 % belegt. Bitte nicht benötigte Apps anhalten.", 3 * time.Minute},
			{"sdBusy", "warning", "Anhaltend hohe Schreiblast auf der SD-Karte. App-Daten auf einer SSD ablegen.", 5 * time.Minute},
		} {
			if alerts[v.key] == nil {
				alerts[v.key] = &piAlert{}
			}
			if alerts[v.key].trigger(time.Now(), slices.Contains(p.Advice, v.key), v.delay) {
				n.Notify(ctx, v.level, "Raspberry Pi", v.msg, "system")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
