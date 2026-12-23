package vms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Durchgereicht wird nur, was der Server selbst nicht benutzt. oraOS löst nie
// einen Treiber: USB-Geräte dürfen keinen haben, Grafikkarten müssen schon beim
// Booten an vfio-pci gebunden und in ihrer IOMMU-Gruppe allein sein.
const (
	maxDevices   = 4
	pinnedMemory = 1024 // MiB neben dem Gast-RAM, wie bei libvirt
)

var (
	usbPort  = regexp.MustCompile(`^[0-9]{1,3}-[0-9]{1,3}(?:\.[0-9]{1,3}){0,6}$`)
	pciSlot  = regexp.MustCompile(`^[0-9a-f]{4,8}:[0-9a-f]{2}:[0-9a-f]{2}$`)
	pciFunc  = regexp.MustCompile(`^[0-9a-f]{4,8}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)
	hexID    = regexp.MustCompile(`^[0-9a-f]{4}$`)
	deviceID = regexp.MustCompile(`^(?:usb:[0-9a-f]{4}:[0-9a-f]{4}:[0-9]{1,3}-[0-9]{1,3}(?:\.[0-9]{1,3}){0,6}|gpu:[0-9a-f]{4}:[0-9a-f]{4}:[0-9a-f]{4,8}:[0-9a-f]{2}:[0-9a-f]{2})$`)
)

// DeviceIDs hält die Kennungen sortiert und mit Komma getrennt. So bleibt
// Config vergleichbar; in JSON ist es eine Liste.
type DeviceIDs string

func newDeviceIDs(ids []string) (DeviceIDs, error) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	if len(ids) > maxDevices || len(slices.Compact(slices.Clone(ids))) != len(ids) {
		return "", fmt.Errorf("höchstens %d verschiedene Geräte", maxDevices)
	}
	for _, id := range ids {
		if !deviceID.MatchString(id) {
			return "", errors.New("ungültige Gerätekennung")
		}
	}
	return DeviceIDs(strings.Join(ids, ",")), nil
}

func (d DeviceIDs) list() []string {
	if d == "" {
		return []string{}
	}
	return strings.Split(string(d), ",")
}

func (d DeviceIDs) MarshalJSON() ([]byte, error) { return json.Marshal(d.list()) }

func (d *DeviceIDs) UnmarshalJSON(b []byte) error {
	var ids []string
	if err := json.Unmarshal(b, &ids); err != nil {
		return err
	}
	v, err := newDeviceIDs(ids)
	*d = v
	return err
}

// Device ist ein Gerät des Servers. Ohne Ready nennt Reason den Grund.
type Device struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // usb oder gpu
	Name    string `json:"name"`
	Address string `json:"address"`
	Ready   bool   `json:"ready"`
	Reason  string `json:"reason,omitempty"`
	VM      string `json:"vmId,omitempty"` // schon zugewiesen

	nodes     []string // nur diese Gerätedateien darf der Gast öffnen
	functions []string // PCI-Funktionen der Grafikkarte
}

type DeviceList struct {
	KVM   bool     `json:"kvm"`
	IOMMU bool     `json:"iommu"`
	Items []Device `json:"items"`
}

// hostPaths sind die Orte des Kernels und von systemd; Tests setzen eigene.
type hostPaths struct {
	sys, dev, cmdline, units string
	control                  string // Vorgaben aus „systemctl set-property --runtime“
	grant                    func(node string) error
	reload                   func(context.Context, sysexec.Runner) error
}

func realHost() hostPaths {
	return hostPaths{sys: "/sys", dev: "/dev", cmdline: "/proc/cmdline", units: "/run/systemd/system", control: "/run/systemd/system.control", grant: grantNode, reload: reloadUnits}
}

func reloadUnits(ctx context.Context, run sysexec.Runner) error {
	cmd, err := sysexec.VMReload()
	if err == nil {
		_, err = svc.Do(ctx, run, "vm.devices", cmd)
	}
	return err
}

func grantNode(node string) error {
	fi, err := os.Lstat(node)
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeCharDevice == 0 {
		return errors.New("keine Gerätedatei")
	}
	return grantDisk(filepath.Dir(node), filepath.Base(node), 0660)
}

func attr(parts ...string) string {
	b, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func linkBase(parts ...string) string {
	target, err := os.Readlink(filepath.Join(parts...))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// label kürzt Namen aus der Hardware. Sie sind fremde Eingaben.
func label(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == unicode.ReplacementChar || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	return strings.TrimSpace(s)
}

func (h hostPaths) usb() ([]Device, error) {
	dir := filepath.Join(h.sys, "bus/usb/devices")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	interfaces := map[string][]string{}
	for _, e := range entries {
		if port, _, ok := strings.Cut(e.Name(), ":"); ok {
			interfaces[port] = append(interfaces[port], e.Name())
		}
	}
	var list []Device
	for _, e := range entries {
		port := e.Name()
		if !usbPort.MatchString(port) || attr(dir, port, "bDeviceClass") == "09" {
			continue // Hubs bleiben immer beim Server
		}
		vendor, product := attr(dir, port, "idVendor"), attr(dir, port, "idProduct")
		bus, err1 := strconv.Atoi(attr(dir, port, "busnum"))
		num, err2 := strconv.Atoi(attr(dir, port, "devnum"))
		if !hexID.MatchString(vendor) || !hexID.MatchString(product) || err1 != nil || err2 != nil || bus < 1 || bus > 999 || num < 1 || num > 999 {
			continue
		}
		d := Device{ID: "usb:" + vendor + ":" + product + ":" + port, Kind: "usb", Address: "Anschluss " + port}
		d.Name = label(attr(dir, port, "manufacturer") + " " + attr(dir, port, "product"))
		if d.Name == "" {
			d.Name = "USB-Gerät " + vendor + ":" + product
		}
		d.nodes = []string{filepath.Join(h.dev, "bus/usb", fmt.Sprintf("%03d/%03d", bus, num))}
		drivers := []string{}
		for _, name := range interfaces[port] {
			if driver := linkBase(dir, name, "driver"); driver != "" && !slices.Contains(drivers, driver) {
				drivers = append(drivers, driver)
			}
		}
		switch {
		case len(interfaces[port]) == 0:
			d.Reason = "Das Gerät ist am Server nicht aktiv."
		case slices.Contains(drivers, "usbfs"):
			d.Reason = "Ein Programm oder eine VM benutzt das Gerät gerade."
		case len(drivers) > 0:
			d.Reason = "Der Server benutzt das Gerät (Treiber " + label(strings.Join(drivers, ", ")) + ")."
		default:
			d.Ready = true
		}
		list = append(list, d)
	}
	return list, nil
}

func (h hostPaths) gpus() ([]Device, error) {
	dir := filepath.Join(h.sys, "bus/pci/devices")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	slots := map[string][]string{}
	order := []string{}
	for _, e := range entries {
		if !pciFunc.MatchString(e.Name()) {
			continue
		}
		slot, _, _ := strings.Cut(e.Name(), ".")
		slots[slot] = append(slots[slot], e.Name())
		if len(slots[slot]) == 1 {
			order = append(order, slot)
		}
	}
	global := h.vfioProblem()
	var list []Device
	for _, slot := range order {
		functions := slots[slot]
		slices.Sort(functions)
		i := slices.IndexFunc(functions, func(f string) bool { return strings.HasPrefix(attr(dir, f, "class"), "0x03") })
		if i < 0 {
			continue
		}
		vendor := strings.TrimPrefix(attr(dir, functions[i], "vendor"), "0x")
		device := strings.TrimPrefix(attr(dir, functions[i], "device"), "0x")
		if !hexID.MatchString(vendor) || !hexID.MatchString(device) {
			continue
		}
		maker := map[string]string{"10de": "NVIDIA", "1002": "AMD", "8086": "Intel"}[vendor]
		d := Device{ID: "gpu:" + vendor + ":" + device + ":" + slot, Kind: "gpu", Address: slot, functions: functions}
		d.Name = strings.TrimSpace(maker+" Grafikkarte") + " (" + vendor + ":" + device + ")"
		if d.Reason, d.nodes = h.isolated(functions); d.Reason == "" {
			d.Reason = global
		}
		d.Ready = d.Reason == ""
		list = append(list, d)
	}
	return list, nil
}

// vfioProblem nennt Einstellungen, die die Trennung durch die IOMMU aufheben.
func (h hostPaths) vfioProblem() string {
	module := filepath.Join(h.sys, "module")
	switch {
	case strings.Contains(attr(h.cmdline), "pcie_acs_override"):
		return "Der Kernel läuft mit pcie_acs_override. Die Gruppen sind damit nicht sicher getrennt."
	case attr(module, "vfio/parameters/enable_unsafe_noiommu_mode") == "Y":
		return "VFIO läuft ohne IOMMU-Schutz (noiommu)."
	case attr(module, "vfio_iommu_type1/parameters/allow_unsafe_interrupts") == "Y":
		return "VFIO erlaubt unsichere Interrupts."
	}
	return ""
}

func (h hostPaths) isolated(functions []string) (string, []string) {
	dir := filepath.Join(h.sys, "bus/pci/devices")
	nodes := []string{filepath.Join(h.dev, "vfio/vfio")}
	for _, f := range functions {
		if attr(dir, f, "boot_vga") == "1" {
			return "Der Server benutzt diese Grafikkarte für seinen Bildschirm.", nil
		}
	}
	for _, f := range functions {
		group := linkBase(dir, f, "iommu_group")
		if _, err := strconv.ParseUint(group, 10, 32); err != nil {
			return "Die IOMMU ist nicht aktiv.", nil
		}
		members, err := os.ReadDir(filepath.Join(h.sys, "kernel/iommu_groups", group, "devices"))
		if err != nil || len(members) == 0 {
			return "Die IOMMU-Gruppe ist nicht lesbar.", nil
		}
		for _, m := range members {
			// PCI-Brücken bleiben beim Kernel und stören die Trennung nicht.
			if !slices.Contains(functions, m.Name()) && !strings.HasPrefix(attr(dir, m.Name(), "class"), "0x0604") {
				return "Weitere Hardware des Servers steckt in derselben IOMMU-Gruppe.", nil
			}
		}
		if driver := linkBase(dir, f, "driver"); driver != "vfio-pci" {
			if driver == "" {
				driver = "keiner"
			}
			return "Die Karte ist nicht für VFIO vorbereitet (" + f + ", Treiber: " + label(driver) + ").", nil
		}
		if node := filepath.Join(h.dev, "vfio", group); !slices.Contains(nodes, node) {
			nodes = append(nodes, node)
		}
	}
	return "", nodes
}

func (h hostPaths) scan() ([]Device, error) {
	usb, err := h.usb()
	if err != nil {
		return nil, svc.Internal("Die USB-Geräte sind nicht lesbar.", err)
	}
	gpus, err := h.gpus()
	if err != nil {
		return nil, svc.Internal("Die Grafikkarten sind nicht lesbar.", err)
	}
	return append(append([]Device{}, gpus...), usb...), nil
}

// Devices zeigt alle USB-Geräte und Grafikkarten, auch die gesperrten.
func (s *Service) Devices() (DeviceList, error) {
	h := s.probe()
	if !h.Available {
		return DeviceList{}, svc.Unavailable("vm_unavailable", h.Reason, nil)
	}
	list := DeviceList{KVM: h.KVM}
	groups, _ := os.ReadDir(filepath.Join(s.host.sys, "kernel/iommu_groups"))
	list.IOMMU = len(groups) > 0
	var err error
	if list.Items, err = s.host.scan(); err != nil {
		return DeviceList{}, err
	}
	s.mu.Lock()
	guests, err := s.inventory()
	s.mu.Unlock()
	if err != nil {
		return DeviceList{}, err
	}
	for _, v := range guests {
		for _, id := range v.Devices.list() {
			for i := range list.Items {
				if list.Items[i].ID == id {
					list.Items[i].VM = v.ID
				}
			}
		}
	}
	return list, nil
}

// SetDevices ersetzt die Auswahl einer ausgeschalteten VM. Ein schon
// zugewiesenes Gerät darf fehlen, damit sich die übrigen ändern lassen.
func (s *Service) SetDevices(ctx context.Context, a plans.Actor, id string, ids []string) (VM, error) {
	if err := adminOnly(a); err != nil {
		return VM{}, err
	}
	want, err := newDeviceIDs(ids)
	if err != nil {
		return VM{}, svc.Bad("vm_device", fmt.Sprintf("Wähle höchstens %d verschiedene Geräte aus der Liste.", maxDevices))
	}
	if !s.create.TryLock() {
		return VM{}, busy()
	}
	defer s.create.Unlock()
	v, err := s.beginBackup(ctx, id)
	if err != nil {
		return VM{}, err
	}
	defer s.endSaving()
	if want == v.Devices {
		return v, nil
	}
	list, err := s.Devices()
	if err != nil {
		return VM{}, err
	}
	for _, id := range want.list() {
		if slices.Contains(v.Devices.list(), id) {
			continue
		}
		d, err := usable(list.Items, id, list.KVM)
		if err != nil {
			return VM{}, err
		}
		if d.VM != "" {
			return VM{}, svc.Conflict("vm_device_taken", "„"+d.Name+"“ gehört schon zu einer anderen VM.")
		}
	}
	v.Devices = want
	err = s.audit(ctx, a, v, "devices", string(want), func() error {
		dir := filepath.Join(s.dir, v.ID)
		if err := config(dir, v.Config); err != nil {
			return err
		}
		s.mu.Lock()
		s.invalidate(v.ID)
		s.mu.Unlock()
		return syncDir(dir)
	})
	if err != nil {
		return VM{}, err
	}
	return v, nil
}

func usable(list []Device, id string, kvm bool) (Device, error) {
	i := slices.IndexFunc(list, func(d Device) bool { return d.ID == id })
	if i < 0 {
		return Device{}, svc.Conflict("vm_device_missing", "Ein ausgewähltes Gerät ist nicht mehr am selben Anschluss. Stecke es zurück oder nimm es aus der VM.")
	}
	d := list[i]
	switch {
	case !d.Ready:
		return Device{}, svc.Conflict("vm_device_unsafe", "„"+d.Name+"“ lässt sich nicht durchreichen: "+d.Reason)
	case d.Kind == "gpu" && !kvm:
		return Device{}, svc.Conflict("vm_device_unsafe", "Eine Grafikkarte lässt sich nur mit KVM durchreichen.")
	}
	return d, nil
}

// prepareDevices prüft die Geräte bei jedem Start neu und gibt nur dieser einen
// VM-Instanz Zugriff darauf. Das Ergebnis sind die Argumente für QEMU.
func (s *Service) prepareDevices(ctx context.Context, v VM, h Overview) (string, error) {
	if v.Devices == "" {
		return "", s.allowDevices(ctx, v, nil)
	}
	all, err := s.host.scan()
	if err != nil {
		return "", err
	}
	devices := []Device{}
	for _, id := range v.Devices.list() {
		d, err := usable(all, id, h.KVM)
		if err != nil {
			return "", err
		}
		devices = append(devices, d)
	}
	if err := s.allowDevices(ctx, v, devices); err != nil {
		return "", err
	}
	for _, d := range devices {
		for _, node := range d.nodes {
			if filepath.Base(node) == "vfio" {
				continue // reiner Container, ohne Gruppe nutzlos und schon für alle lesbar
			}
			if err := s.host.grant(node); err != nil {
				return "", svc.Internal("Der Zugriff auf „"+d.Name+"“ konnte nicht vorbereitet werden.", err)
			}
		}
	}
	return deviceArgs(v.Template == "windows11", devices), nil
}

// deviceArgs legt feste PCI-Plätze fest. Sonst verschiebt sich die
// Netzwerkkarte des Gasts, sobald ein Gerät dazukommt.
func deviceArgs(q35 bool, devices []Device) string {
	args := []string{}
	gpus, usb := 0, false
	for _, d := range devices {
		if d.Kind == "usb" {
			if !usb {
				args = append(args, "-device qemu-xhci,id=orausb,addr=0x18")
				usb = true
			}
			args = append(args, "-device usb-host,bus=orausb.0,hostdevice="+d.nodes[0])
			continue
		}
		bus, slot := "", 0x10+gpus
		if q35 {
			bus = fmt.Sprintf(",bus=oragpu%d", gpus)
			args = append(args, fmt.Sprintf("-device pcie-root-port,id=oragpu%d,chassis=%d,slot=%d,addr=0x%x", gpus, gpus+1, gpus+1, slot))
			slot = 0
		}
		for i, f := range d.functions {
			multi := ""
			if i == 0 && len(d.functions) > 1 {
				multi = ",multifunction=on"
			}
			args = append(args, fmt.Sprintf("-device vfio-pci,host=%s%s,addr=0x%x.%d%s", f, bus, slot, i, multi))
		}
		gpus++
	}
	return strings.Join(args, " ")
}

func (s *Service) dropIn(id string) string {
	return filepath.Join(s.host.units, "oraos-vm@"+id+".service.d", "devices.conf")
}

// Nur unsere Datei löschen. Im selben Verzeichnis können weitere
// Einstellungen des Betreibers liegen.
func (s *Service) removeDeviceRules(id string) error {
	path := s.dropIn(id)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_ = os.Remove(filepath.Dir(path)) // gelingt nur bei leerem Ordner
	return nil
}

// deviceRules ist die Ergänzung zur Unit. DevicePolicy=closed bleibt: Erlaubt
// sind genau diese Gerätedateien, und nach dem Stopp gehören sie wieder root.
func deviceRules(v VM, devices []Device) string {
	if len(devices) == 0 {
		return ""
	}
	b := strings.Builder{}
	b.WriteString("# Von oraOS erzeugt\n[Service]\n")
	nodes, own, gpu := []string{}, []string{}, false
	for _, d := range devices {
		gpu = gpu || d.Kind == "gpu"
		for _, n := range d.nodes {
			if slices.Contains(nodes, n) {
				continue
			}
			nodes = append(nodes, n)
			b.WriteString("DeviceAllow=" + n + " rw\n")
			if filepath.Base(n) != "vfio" {
				own = append(own, n)
			}
		}
	}
	if gpu {
		// VFIO hält den gesamten Arbeitsspeicher des Gasts fest.
		fmt.Fprintf(&b, "LimitMEMLOCK=%dM\n", v.Memory+pinnedMemory)
	}
	b.WriteString("ExecStopPost=-+/usr/bin/chown root:root " + strings.Join(own, " ") + "\n")
	return b.String()
}

func (s *Service) allowDevices(ctx context.Context, v VM, devices []Device) error {
	path := s.dropIn(v.ID)
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return svc.Internal("Die Geräterechte sind nicht lesbar.", err)
	}
	rules := deviceRules(v, devices)
	if rules == string(old) {
		return nil
	}
	write := func(text string) error {
		if text == "" {
			return s.removeDeviceRules(v.ID)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		return save(filepath.Dir(path), filepath.Base(path), []byte(text))
	}
	if err := write(rules); err != nil {
		return svc.Internal("Die Geräterechte konnten nicht gesetzt werden.", err)
	}
	if err := s.host.reload(ctx, s.run); err != nil {
		// Den alten Stand zurücklegen, damit der nächste Start neu lädt.
		return svc.Failed("systemd hat die Geräterechte nicht übernommen. Die VM bleibt aus.", errors.Join(err, write(string(old))))
	}
	return nil
}
