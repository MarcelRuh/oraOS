// Package vms verwaltet private x86-64-Gäste. Nur systemd startet QEMU,
// je Gast in einem eigenen, unprivilegierten Dienst.
package vms

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/backupcrypt"
	"oraos/internal/files"
	"oraos/internal/plans"
	"oraos/internal/single"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

const (
	base      = "/var/lib/oraos-vms"
	maxGuests = 64
	gib       = 1 << 30
	reserve   = 2 * gib
)

type Config struct {
	Storage    string    `json:"storage,omitempty"`
	Template   string    `json:"template,omitempty"`
	Name       string    `json:"name"`
	CPUs       int       `json:"cpus"`
	Memory     int       `json:"memoryMiB"`
	Disk       int       `json:"diskGiB"`
	ISO        string    `json:"iso"`
	Autostart  bool      `json:"autostart,omitempty"`
	StartOrder int       `json:"startOrder,omitempty"`
	StartDelay int       `json:"startDelay,omitempty"`
	LAN        string    `json:"lanInterface,omitempty"`
	Devices    DeviceIDs `json:"devices,omitempty"`
	// CPULimit ist die Grenze in Prozent eines Kerns, siehe Limits.
	CPULimit    int    `json:"cpuLimit,omitempty"`
	CPUPriority string `json:"cpuPriority,omitempty"`
}

type VM struct {
	Config
	ID         string `json:"id"`
	State      string `json:"state"`
	MAC        string `json:"mac,omitempty"`
	Usage      *Usage `json:"usage,omitempty"` // nur in List, nie in einer Aktionsvorschau
	invocation string
	broken     bool
}

type Overview struct {
	SingleDisk    *single.VirtualDisk `json:"singleDisk,omitempty"`
	Available     bool                `json:"available"`
	Reason        string              `json:"reason"`
	KVM           bool                `json:"kvm"`
	MaxCPUs       int                 `json:"maxCpus"`
	MaxMemory     int                 `json:"maxMemoryMiB"`
	Free          uint64              `json:"freeBytes"`
	LANInterfaces []string            `json:"lanInterfaces"`
	Items         []VM                `json:"items"`
}

type Service struct {
	Single        single.VirtualStorage
	recoverSingle sync.Once
	Crypt         *backupcrypt.Service // nil: Sicherungen bleiben unverschlüsselt

	host       hostPaths
	dir        string
	run        sysexec.Runner
	store      *store.Store
	files      *files.Service
	probe      func() Overview
	monitor    func(id string) string // Pfad des QMP-Anschlusses
	mu         sync.Mutex             // Status prüfen und Änderung bzw. Bestätigung übernehmen
	create     sync.Mutex             // nur eine Speicheraktion gleichzeitig, blockiert keinen Stopp
	saving     string                 // ID der für eine Speicheraktion gesperrten VM, unter mu
	previews   map[string]preview
	powerUntil time.Time // kein Start zwischen Ein/Aus-Bestätigung und systemctl
	dev        bool
	usage      usageSampler
	history    usageSampler
	pending    map[string]Config // noch ausstehende automatische Starts, unter mu
}

// Busy meldet für automatische Updates auch eine laufende VM-Erstellung.
func (s *Service) Busy() bool {
	if !s.create.TryLock() {
		return true
	}
	s.create.Unlock()
	return false
}

func New(run sysexec.Runner, st *store.Store, f *files.Service, dev bool) *Service {
	s := &Service{host: realHost(), monitor: func(id string) string { return socket(id, "qmp") }, dir: base, dev: dev, run: run, store: st, files: f, previews: make(map[string]preview)}
	var recoverStorage sync.Once
	s.probe = func() Overview {
		if dev {
			return Overview{Reason: "Im Entwicklungsmodus sind echte virtuelle Maschinen ausgeschaltet."}
		}
		if err := os.MkdirAll(base, 0700); err != nil {
			return Overview{Reason: "Der VM-Speicher konnte nicht angelegt werden."}
		}
		fi, err := os.Lstat(base)
		if err != nil || !fi.IsDir() || fi.Mode().Perm()&0077 != 0 || !ownedByRoot(fi) {
			return Overview{Reason: "Der VM-Ordner ist nicht privat."}
		}
		recoverStorage.Do(func() { cleanupInterrupted(base) })
		var info unix.Sysinfo_t
		var disk unix.Statfs_t
		if unix.Sysinfo(&info) != nil || unix.Statfs(base, &disk) != nil {
			return Overview{Reason: "Der freie Speicher konnte nicht ermittelt werden."}
		}
		// Die vorhandenen Vorlagen und Sicherungen sind x86-Gäste.
		// ARM-KVM kann diese nicht ausführen, auch wenn /dev/kvm existiert.
		kvm := false
		if runtime.GOARCH == "amd64" {
			if fd, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0); err == nil {
				fd.Close()
				kvm = true
			}
		}
		h := Overview{KVM: kvm, MaxCPUs: min(64, runtime.NumCPU()), MaxMemory: max(0, int(uint64(info.Totalram)*uint64(info.Unit)>>20)-1024), Free: uint64(disk.Bavail) * uint64(disk.Bsize)}
		if total, _ := memoryMiB(); total > 0 {
			h.MaxMemory = min(h.MaxMemory, max(0, total-1024))
		}
		if _, err := os.Stat("/usr/bin/qemu-system-x86_64"); err != nil {
			h.Reason = "QEMU fehlt. Installiere das Debian-Paket qemu-system-x86."
		} else if _, err := os.Stat("/run/systemd/system"); err != nil {
			h.Reason = "Zum Starten wird systemd benötigt."
		} else if h.MaxMemory < 256 {
			h.Reason = "Für Gäste und oraOS werden mindestens 1280 MiB Arbeitsspeicher benötigt."
		} else {
			h.Available = true
		}
		return h
	}
	return s
}

// /proc kann in Containern eine niedrigere Grenze als sysinfo melden.
func memoryMiB() (total, available int) {
	data, err := os.ReadFile("/proc/meminfo")
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			switch {
			case strings.HasPrefix(line, "MemTotal:"):
				fmt.Sscanf(line, "MemTotal: %d kB", &total)
			case strings.HasPrefix(line, "MemAvailable:"):
				fmt.Sscanf(line, "MemAvailable: %d kB", &available)
			}
		}
	}
	return total / 1024, available / 1024
}

func ownedByRoot(fi os.FileInfo) bool {
	stat, ok := fi.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0
}

func randomID(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

var validName = regexp.MustCompile(`^[\pL\pN][\pL\pN ._-]{0,39}$`)

func (c Config) validate(h Overview) error {
	switch {
	case !h.Available:
		return svc.Unavailable("vm_unavailable", h.Reason, nil)
	case !validName.MatchString(c.Name) || strings.TrimSpace(c.Name) != c.Name:
		return svc.Bad("vm_name", "Wähle einen Namen mit bis zu 40 Zeichen. Beginne mit einem Buchstaben oder einer Ziffer.")
	case c.StartOrder < 0 || c.StartOrder > 99 || c.StartDelay < 0 || c.StartDelay > 600:
		return svc.Bad("vm_autostart", "Wähle eine Startreihenfolge von 0 bis 99 und eine Wartezeit von 0 bis 600 Sekunden.")
	case !c.limits().valid():
		return svc.Bad("vm_limits", "Prüfe die CPU-Grenze und die CPU-Priorität.")
	case c.LAN != "" && !wired(c.LAN):
		return svc.Bad("vm_lan", "Wähle eine verfügbare kabelgebundene Schnittstelle oder NAT.")
	case c.CPUs < 1 || c.CPUs > h.MaxCPUs || c.Memory < 256 || c.Memory > h.MaxMemory || c.Disk < 1 || c.Disk > 2048:
		return svc.Bad("vm_size", "Prüfe die Anzahl der Kerne, den Arbeitsspeicher und die Plattengröße.")
	}
	switch c.Template {
	case "", "custom": // auch bereits angelegte VMs ohne Profil
	case "windows11":
		if c.CPUs < 2 || c.Memory < 4096 || c.Disk < 64 {
			return svc.Bad("vm_size", "Windows 11 benötigt mindestens 2 Kerne, 4096 MiB RAM und 64 GiB Speicher.")
		}
	default:
		d, ok := distros[c.Template]
		if !ok {
			return svc.Bad("vm_template", "Unbekannte VM-Vorlage.")
		}
		if c.Memory < d.memory || c.Disk < d.disk {
			return svc.Bad("vm_size", fmt.Sprintf("%s benötigt mindestens %d MiB RAM und %d GiB Speicher.", d.name, d.memory, d.disk))
		}
	}
	return nil
}

func (s *Service) load(id string) (VM, error) {
	if _, err := sysexec.VMUnit(id); err != nil {
		return VM{}, svc.Bad("vm_id", "Ungültige VM-Kennung.")
	}
	path, storage, err := s.guestPath(id)
	// Der Speicherort kommt aus dem Index, auch bei defekter Konfiguration.
	entry := VM{Config: Config{Storage: storage}}
	if err != nil {
		return entry, err
	}
	b, err := os.ReadFile(filepath.Join(path, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return entry, svc.NotFound("vm_missing", "Diese virtuelle Maschine gibt es nicht.")
	}
	var c Config
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err != nil || !validName.MatchString(c.Name) {
		return entry, svc.Internal("Die VM-Einstellungen sind nicht lesbar.", err)
	}
	c.Storage = normalizeStorage(c.Storage)
	if c.Storage != storage {
		return entry, storageMissing()
	}
	return VM{Config: c, ID: id, MAC: macAddress(id), State: "unknown"}, nil
}

func (s *Service) inventory() ([]VM, error) {
	dirs, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, svc.Internal("Die VM-Liste ist nicht lesbar.", err)
	}
	list := []VM{}
	for _, d := range dirs {
		if !d.IsDir() && d.Type()&os.ModeSymlink == 0 {
			continue
		}
		if _, err := sysexec.VMUnit(d.Name()); err != nil {
			continue
		}
		v, err := s.load(d.Name())
		if err != nil {
			// Löschen verschiebt den ganzen Ordner atomar. Eine gleichzeitig
			// gelöschte VM überspringen, einen defekten Eintrag sichtbar lassen.
			if _, e := os.Lstat(filepath.Join(s.dir, d.Name())); errors.Is(e, os.ErrNotExist) {
				continue
			}
			v = VM{ID: d.Name(), Config: Config{Name: d.Name(), Storage: v.Storage}, broken: true}
		}
		list = append(list, v)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, nil
}

// Ein Fehler bei systemctl ist kein Beweis für Stillstand.
func (s *Service) states(ctx context.Context, list []VM) {
	if len(list) == 0 {
		return
	}
	units := make(map[string]*VM, len(list))
	ids := make([]string, 0, len(list))
	for i := range list {
		v := &list[i]
		v.State = "unknown"
		unit, _ := sysexec.VMUnit(v.ID)
		units[unit] = v
		ids = append(ids, v.ID)
	}
	cmd, err := sysexec.VMStatus(ids...)
	if err != nil {
		return
	}
	res, err := s.run.Run(ctx, cmd)
	if err != nil {
		return
	}
	for _, block := range strings.Split(strings.TrimSpace(string(res.Stdout)), "\n\n") {
		data := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			k, val, _ := strings.Cut(line, "=")
			data[k] = val
		}
		v := units[data["Id"]]
		if v == nil || data["LoadState"] != "loaded" {
			continue
		}
		v.invocation = data["InvocationID"]
		switch data["ActiveState"] {
		case "inactive":
			v.State = "stopped"
		case "failed":
			v.State = "failed"
		case "active":
			v.State = "running"
		case "activating":
			v.State = "starting"
		case "deactivating":
			v.State = "stopping"
		}
	}
}

func (s *Service) List(ctx context.Context) (Overview, error) {
	return s.listWithUsage(ctx, s.usage.measure)
}

// HistorySample hält die Zähler unabhängig von offenen Browserfenstern.
// Der Verlauf misst über das ganze Intervall zwischen zwei Stichproben.
func (s *Service) HistorySample(ctx context.Context) (Overview, error) {
	return s.listWithUsage(ctx, func(list []VM) {
		// Fünf Minuten und eine Minute Toleranz für die übrigen Messungen.
		s.history.measureInterval(list, 6*time.Minute)
	})
}

func (s *Service) listWithUsage(ctx context.Context, measure func([]VM)) (Overview, error) {
	h := s.probe()
	h.Items = []VM{}
	h.SingleDisk = s.Single.Current()
	h.LANInterfaces = lanInterfaces()
	if !h.Available {
		return h, nil
	}
	// Konfigurationen und Verzeichnisse erscheinen atomar. Die Liste
	// kann daher auch während eines längeren Start- oder Stoppvorgangs laden.
	list, err := s.inventory()
	if err != nil {
		return h, err
	}
	s.states(ctx, list)
	for i, v := range list {
		if v.broken {
			list[i].State = "broken"
		}
	}
	measure(list)
	h.Items = list
	return h, nil
}

func (s *Service) current(ctx context.Context, id string) (VM, error) {
	if h := s.probe(); !h.Available {
		return VM{}, svc.Unavailable("vm_unavailable", h.Reason, nil)
	}
	v, err := s.load(id)
	if err != nil {
		return VM{}, err
	}
	// Eine fehlgeschlagene Übernahme darf keine spätere Änderung überschreiben.
	if _, err := os.Lstat(filepath.Join(s.dir, id, "grow.json")); !errors.Is(err, os.ErrNotExist) {
		return VM{}, svc.Conflict("vm_disk", "Die Plattenvergrößerung ist noch nicht abgeschlossen. Warte kurz oder prüfe das Dienstprotokoll.")
	}
	list := []VM{v}
	s.states(ctx, list)
	if list[0].State == "unknown" {
		return VM{}, svc.Unavailable("vm_unknown", "Der Zustand ist unbekannt. Prüfe den VM-Dienst.", nil)
	}
	return list[0], nil
}

func (s *Service) audit(ctx context.Context, a plans.Actor, v VM, op, plan string, run func() error) error {
	detail := map[string]any{"id": v.ID, "name": v.Name, "plan": plan}
	log := slog.Default()
	action := "vm." + op
	if err := svc.Audit(ctx, s.store, log, a, action, "started", detail); err != nil {
		return svc.Internal("Das Protokoll ist nicht verfügbar.", err)
	}
	err := run()
	event := "done"
	if err != nil {
		event = "failed"
		log.Warn("VM-Aktion fehlgeschlagen", "id", v.ID, "aktion", op, "err", err)
	}
	_ = svc.Audit(context.WithoutCancel(ctx), s.store, log, a, action, event, detail)
	return err
}

func (v VM) hardware(kvm bool, devices string) string {
	accel, cpu := "tcg", "max"
	if kvm {
		accel, cpu = "kvm", "host"
	}
	profile, drive, nic := "bios", "virtio", "virtio-net-pci"
	var machine string
	if v.Template == "windows11" {
		profile, drive, nic = "windows11", "ide,index=0", "e1000e"
		// Q35 stellt IDE-Laufwerke per SATA bereit.
		machine = "-machine q35,smm=on -global driver=cfi.pflash01,property=secure,value=on" +
			" -drive if=pflash,unit=0,format=raw,readonly=on,file=" + firmware +
			" -drive if=pflash,unit=1,format=raw,file=" + socket(v.ID, "uefi.fd") +
			" -chardev socket,id=chrtpm,path=" + socket(v.ID, "tpm.sock") +
			" -tpmdev emulator,id=tpm0,chardev=chrtpm -device tpm-tis,tpmdev=tpm0"
	}
	cd := ""
	if v.ISO != "" {
		cd = "-drive file=" + socket(v.ID, "boot.iso") + ",media=cdrom,format=raw,readonly=on -boot order=c,once=d"
	}
	// Nur geprüfte Schnittstellennamen, nie freie Texte an systemd geben.
	lan := ""
	if interfaceName.MatchString(v.LAN) {
		lan = v.LAN
	}
	return fmt.Sprintf("PROFILE=%s\nMACHINE=%q\nDRIVE=%s\nNIC=%s\n", profile, machine, drive, nic) + fmt.Sprintf("ACCEL=%s\nCPU=%s\nCORES=%d\nRAM=%d\nMAC=%s\nLAN=%s\nCDROM=%q\nDEVICES=%q\n", accel, cpu, v.CPUs, v.Memory, macAddress(v.ID), lan, cd, devices)
}
