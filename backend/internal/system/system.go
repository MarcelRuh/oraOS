// Package system liefert Systeminformationen und -statistik, ändert
// Rechnername und Zeitzone, startet neu bzw. schaltet aus und kümmert sich
// um Updates sowie die Sicherung der oraOS-Einstellungen.
//
// Werte kommen aus /proc und /sys (nur lesen); Änderungen laufen
// ausschließlich über die Befehls-Whitelist (sysexec).
package system

import (
	"bufio"
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// SettingWizardDone merkt sich, ob der Einrichtungsassistent fertig ist.
const SettingWizardDone = "wizard.done"

// Service bündelt Systeminfo, Einstellungen und Energieaktionen.
type Service struct {
	History *History
	Energy  *Energy
	Store   *store.Store
	Run     sysexec.Runner
	Log     *slog.Logger
	Events  svc.Publisher
	Dev     bool
	// Version ist die laufende oraOS-Version.
	Version string
	// ProcRoot und SysRoot sind austauschbar für Tests ("/proc", "/sys").
	ProcRoot, SysRoot string
	// EtcRoot ist austauschbar für Tests ("/etc").
	EtcRoot string
	// TLSFingerprint liefert den SHA-256 des Zertifikats (optional).
	TLSFingerprint func() string
	// HTTPS meldet, ob die Oberfläche über HTTPS erreichbar ist (für die Adressen).
	HTTPS bool
	// Port ist der Port der Oberfläche (0 = Standardport).
	Port int
	// PortFunc liefert den aktuellen Port, falls er sich zur Laufzeit ändern
	// kann (nil = Port).
	PortFunc func() int
	// PowerDelay ist die Wartezeit vor Neustart/Ausschalten (Antwort soll noch ankommen).
	PowerDelay  time.Duration
	BeforePower func(context.Context) error // laufende Gäste vor dem Ausschalten schützen

	nowFn func() time.Time

	peers     peerMeter
	processes processSampler
	pi        piMonitor
	saver     saverMonitor

	tzMu sync.Mutex
	tz   []string
}

// ServiceState ist ein Systemdienst mit verständlichem Namen.
type ServiceState struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Active bool   `json:"active"`
}

// Info ist die Antwort von GET /system/info.
type Info struct {
	Hostname       string         `json:"hostname"`
	Timezone       string         `json:"timezone"`
	Version        string         `json:"version"`
	Kernel         string         `json:"kernel"`
	OS             string         `json:"os,omitempty"`
	Architecture   string         `json:"architecture"`
	CPUModel       string         `json:"cpuModel"`
	CPUCores       int            `json:"cpuCores"`
	MemTotalBytes  uint64         `json:"memTotalBytes"`
	UptimeSeconds  int64          `json:"uptimeSeconds"`
	ZFSVersion     string         `json:"zfsVersion,omitempty"`
	TLSFingerprint string         `json:"tlsFingerprint,omitempty"`
	WizardDone     bool           `json:"wizardDone"`
	DevMode        bool           `json:"devMode"`
	URLs           []string       `json:"urls"`
	Services       []ServiceState `json:"services,omitempty"`
}

// SettingsInput ist der Inhalt von PUT /system/settings (nil = unverändert).
type SettingsInput struct {
	Hostname   *string `json:"hostname,omitempty"`
	Timezone   *string `json:"timezone,omitempty"`
	WizardDone *bool   `json:"wizardDone,omitempty"`
}

// Dienste, deren Zustand das Dashboard zeigt.
var watched = []ServiceState{
	{Name: "smbd", Title: "Netzlaufwerke"},
	{Name: "avahi-daemon", Title: "Im Netzwerk sichtbar"},
	{Name: "docker", Title: "Apps"},
	{Name: "zfs-zed", Title: "Festplatten-Überwachung"},
}

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Log
}

func (s *Service) proc(p string) string { return filepath.Join(or(s.ProcRoot, "/proc"), p) }
func (s *Service) sys(p string) string  { return filepath.Join(or(s.SysRoot, "/sys"), p) }
func (s *Service) etc(p string) string  { return filepath.Join(or(s.EtcRoot, "/etc"), p) }

func or(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Hostname liest den Rechnernamen (hostnamectl, sonst Kernel).
func (s *Service) Hostname(ctx context.Context) string {
	if s.Run != nil {
		if res, err := s.Run.Run(ctx, sysexec.HostnameGet()); err == nil {
			if h := strings.TrimSpace(string(res.Stdout)); h != "" {
				return h
			}
		}
	}
	if h, err := os.Hostname(); err == nil {
		return h
	}
	return "oraos"
}

// Timezone liest die Zeitzone (timedatectl, sonst /etc/timezone bzw. /etc/localtime).
func (s *Service) Timezone(ctx context.Context) string {
	if s.Run != nil {
		if res, err := s.Run.Run(ctx, sysexec.TimezoneGet()); err == nil {
			for _, l := range strings.Split(string(res.Stdout), "\n") {
				if v, ok := strings.CutPrefix(strings.TrimSpace(l), "Timezone="); ok && v != "" {
					return v
				}
			}
		}
	}
	if tz := readTrim(s.etc("timezone")); tz != "" {
		return tz
	}
	if l, err := os.Readlink(s.etc("localtime")); err == nil {
		if _, after, ok := strings.Cut(l, "zoneinfo/"); ok {
			return after
		}
	}
	return "UTC"
}

func (s *Service) cpuModel() string {
	// Viele ARM-Boards melden unter /proc nur numerische CPU-IDs.
	if board := strings.TrimRight(readTrim(s.sys("firmware/devicetree/base/model")), "\x00"); board != "" {
		return board
	}
	f, err := os.Open(s.proc("cpuinfo"))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if ok && strings.TrimSpace(k) == "model name" {
			return strings.Join(strings.Fields(v), " ")
		}
	}
	return ""
}

func (s *Service) osName() string {
	f, err := os.Open(s.etc("os-release"))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "PRETTY_NAME="); ok {
			return strings.Trim(v, `"'`)
		}
	}
	return ""
}

// meminfo liefert Werte aus /proc/meminfo in Byte.
func (s *Service) meminfo() map[string]uint64 {
	out := map[string]uint64{}
	f, err := os.Open(s.proc("meminfo"))
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		fields := strings.Fields(v)
		if len(fields) == 0 {
			continue
		}
		n, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		if len(fields) > 1 && fields[1] == "kB" {
			n *= 1024
		}
		out[k] = n
	}
	return out
}

func (s *Service) uptime() int64 {
	f := strings.Fields(readTrim(s.proc("uptime")))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return int64(v)
}

// WizardDone meldet, ob der Einrichtungsassistent abgeschlossen ist.
func (s *Service) WizardDone(ctx context.Context) bool {
	if s.Store == nil {
		return false
	}
	v, ok, err := s.Store.Setting(ctx, SettingWizardDone)
	return err == nil && ok && v == "1"
}

// URLs nennt die Adressen, unter denen die Oberfläche erreichbar ist.
func (s *Service) URLs(hostname string) []string {
	scheme, def := "http", 80
	if s.HTTPS {
		scheme, def = "https", 443
	}
	cur := s.Port
	if s.PortFunc != nil {
		cur = s.PortFunc()
	}
	port := ""
	if cur != 0 && cur != def {
		port = ":" + strconv.Itoa(cur)
	}
	out := []string{}
	if hostname != "" {
		out = append(out, scheme+"://"+hostname+".local"+port)
	}
	for _, ip := range localIPv4() {
		out = append(out, scheme+"://"+ip+port)
	}
	return out
}

// localIPv4 liefert die IPv4-Adressen der echten Netzwerkkarten.
func localIPv4() []string {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || virtualIf(ifc.Name) {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLinkLocalUnicast() {
				out = append(out, ipn.IP.String())
			}
		}
	}
	slices.Sort(out)
	return out
}

// virtualIf erkennt Docker-, Bridge- und VPN-Hilfsschnittstellen.
func virtualIf(name string) bool {
	for _, p := range []string{"lo", "docker", "veth", "br-", "virbr", "oraosbr", "vnet", "tap", "tun", "zt"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func (s *Service) services(ctx context.Context) []ServiceState {
	if s.Run == nil {
		return nil
	}
	names := make([]string, len(watched))
	for i, w := range watched {
		names[i] = w.Name
	}
	c, err := sysexec.SystemctlIsActive(names...)
	if err != nil {
		return nil
	}
	// is-active endet mit Code 3, sobald ein Dienst nicht läuft – die
	// Ausgabe (eine Zeile je Dienst) ist trotzdem gültig.
	res, _ := s.Run.Run(ctx, c)
	lines := strings.Split(strings.TrimSpace(string(res.Stdout)), "\n")
	if len(lines) != len(watched) {
		return nil
	}
	out := make([]ServiceState, len(watched))
	for i, w := range watched {
		w.Active = i < len(lines) && strings.TrimSpace(lines[i]) == "active"
		out[i] = w
	}
	return out
}

// Info sammelt die Systeminformationen.
func (s *Service) Info(ctx context.Context) Info {
	host := s.Hostname(ctx)
	info := Info{
		Hostname:      host,
		Timezone:      s.Timezone(ctx),
		Version:       s.Version,
		Kernel:        readTrim(s.proc("sys/kernel/osrelease")),
		OS:            s.osName(),
		Architecture:  runtime.GOARCH,
		CPUModel:      s.cpuModel(),
		CPUCores:      runtime.NumCPU(),
		MemTotalBytes: s.meminfo()["MemTotal"],
		UptimeSeconds: s.uptime(),
		ZFSVersion:    readTrim(s.sys("module/zfs/version")),
		WizardDone:    s.WizardDone(ctx),
		DevMode:       s.Dev,
		URLs:          s.URLs(host),
		Services:      s.services(ctx),
	}
	if s.TLSFingerprint != nil {
		info.TLSFingerprint = s.TLSFingerprint()
	}
	return info
}

// Timezones liefert alle bekannten Zeitzonen (zwischengespeichert).
func (s *Service) Timezones(ctx context.Context) ([]string, error) {
	s.tzMu.Lock()
	defer s.tzMu.Unlock()
	if s.tz != nil {
		return s.tz, nil
	}
	res, err := s.Run.Run(ctx, sysexec.TimezoneList())
	if err != nil {
		return nil, svc.Failed("Die Liste der Zeitzonen konnte nicht gelesen werden.", err)
	}
	out := []string{}
	for _, l := range strings.Split(string(res.Stdout), "\n") {
		if l = strings.TrimSpace(l); sysexec.ValidTimezone(l) {
			out = append(out, l)
		}
	}
	s.tz = out
	return out, nil
}

// Update ändert Rechnername, Zeitzone oder den Assistenten-Status.
func (s *Service) Update(ctx context.Context, a plans.Actor, in SettingsInput) (Info, error) {
	if !a.Admin {
		return Info{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	detail := map[string]any{}
	if in.Hostname != nil {
		h := strings.TrimSpace(*in.Hostname)
		c, err := sysexec.HostnameSet(h)
		if err != nil {
			return Info{}, svc.Bad("invalid_hostname", "Der Name darf nur Kleinbuchstaben, Ziffern und Bindestriche enthalten (höchstens 63 Zeichen).")
		}
		if h != s.Hostname(ctx) {
			if _, err := svc.Do(ctx, s.Run, "system.hostname", c); err != nil {
				return Info{}, svc.Failed("Der Name konnte nicht geändert werden.", err)
			}
			// Avahi meldet den neuen Namen (name.local) erst nach einem Neustart.
			if r, err := sysexec.SystemctlUnit("try-restart", "avahi-daemon"); err == nil {
				if _, err := svc.Do(ctx, s.Run, "system.hostname", r); err != nil {
					s.log().Warn("Avahi nicht neu gestartet", "err", err)
				}
			}
			detail["hostname"] = h
		}
	}
	if in.Timezone != nil {
		tz := strings.TrimSpace(*in.Timezone)
		zones, err := s.Timezones(ctx)
		if err != nil {
			return Info{}, err
		}
		if !slices.Contains(zones, tz) {
			return Info{}, svc.Bad("invalid_timezone", "Diese Zeitzone ist unbekannt.")
		}
		c, err := sysexec.TimezoneSet(tz)
		if err != nil {
			return Info{}, svc.Bad("invalid_timezone", "Diese Zeitzone ist unbekannt.")
		}
		if _, err := svc.Do(ctx, s.Run, "system.timezone", c); err != nil {
			return Info{}, svc.Failed("Die Zeitzone konnte nicht geändert werden.", err)
		}
		detail["timezone"] = tz
	}
	if in.WizardDone != nil {
		v := "0"
		if *in.WizardDone {
			v = "1"
		}
		if err := s.Store.SetSetting(ctx, SettingWizardDone, v); err != nil {
			return Info{}, svc.Failed("", err)
		}
		detail["wizardDone"] = *in.WizardDone
	}
	if len(detail) > 0 {
		_ = svc.Audit(ctx, s.Store, s.log(), a, "system.settings", "done", detail)
	}
	return s.Info(ctx), nil
}

// Power startet neu oder schaltet aus – kurz verzögert, damit die Antwort
// noch beim Browser ankommt.
func (s *Service) Power(ctx context.Context, a plans.Actor, action string) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	c, err := sysexec.SystemctlPower(action)
	if err != nil {
		return svc.Bad("invalid_action", "Unbekannte Aktion.")
	}
	if s.BeforePower != nil {
		if err := s.BeforePower(ctx); err != nil {
			return err
		}
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "system."+action, "requested", nil)
	s.log().Warn("Energieaktion angefordert", "action", action, "user", a.UserName)
	delay := s.PowerDelay
	if delay == 0 {
		delay = 2 * time.Second
	}
	go func() {
		time.Sleep(delay)
		bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := svc.Do(bg, s.Run, "system.power", c); err != nil {
			s.log().Error("Energieaktion fehlgeschlagen", "action", action, "err", err)
		}
	}()
	return nil
}
