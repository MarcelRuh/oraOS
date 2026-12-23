package vms

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"oraos/internal/plans"
	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

const (
	stickID = "usb:0951:1666:1-1"
	cardID  = "gpu:10de:2684:0000:01:00"
)

// fakeHost baut ein kleines /sys: einen freien USB-Stick, eine Tastatur mit
// Treiber, einen Hub und eine vorbereitete Grafikkarte mit Tonfunktion.
type fakeHost struct {
	t    *testing.T
	root string
}

func (h fakeHost) put(path, text string) {
	h.t.Helper()
	path = filepath.Join(h.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		h.t.Fatal(err)
	}
}

func (h fakeHost) link(path, target string) {
	h.t.Helper()
	path = filepath.Join(h.root, path)
	_ = os.Remove(path)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		h.t.Fatal(err)
	}
	if target != "" {
		if err := os.Symlink("../"+target, path); err != nil {
			h.t.Fatal(err)
		}
	}
}

func (h fakeHost) usb(port, class, vendor, product, name, num, driver string) {
	dir := "sys/bus/usb/devices/" + port
	for k, v := range map[string]string{"bDeviceClass": class, "idVendor": vendor, "idProduct": product, "product": name, "busnum": "1", "devnum": num} {
		h.put(dir+"/"+k, v+"\n")
	}
	h.put(dir+":1.0/bInterfaceNumber", "00\n")
	h.link(dir+":1.0/driver", driver)
}

func (h fakeHost) pci(addr, class, group, driver string) {
	dir := "sys/bus/pci/devices/" + addr
	h.put(dir+"/class", class+"\n")
	h.put(dir+"/vendor", "0x10de\n")
	h.put(dir+"/device", "0x2684\n")
	h.link(dir+"/iommu_group", group)
	h.link(dir+"/driver", driver)
	if group != "" {
		h.put("sys/kernel/iommu_groups/"+group+"/devices/"+addr, "")
	}
}

func newHost(t *testing.T) (fakeHost, hostPaths) {
	t.Helper()
	h := fakeHost{t, t.TempDir()}
	h.usb("1-1", "00", "0951", "1666", "Data\x1bTraveler", "4", "")
	h.usb("1-2", "00", "046d", "c31c", "Keyboard", "5", "usbhid")
	h.usb("1-3", "09", "05e3", "0610", "Hub", "6", "")
	h.usb("usb1", "09", "1d6b", "0002", "Root", "1", "hub")
	h.pci("0000:00:01.0", "0x060400", "14", "pcieport")
	h.pci("0000:01:00.0", "0x030000", "14", "vfio-pci")
	h.pci("0000:01:00.1", "0x040300", "14", "vfio-pci")
	h.put("proc/cmdline", "quiet intel_iommu=on\n")
	join := func(p string) string { return filepath.Join(h.root, p) }
	return h, hostPaths{sys: join("sys"), dev: "/dev", cmdline: join("proc/cmdline"), units: join("units"), grant: func(string) error { return nil },
		reload: func(context.Context, sysexec.Runner) error { return nil }}
}

func find(t *testing.T, list []Device, id string) Device {
	t.Helper()
	for _, d := range list {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("Gerät %s fehlt in %+v", id, list)
	return Device{}
}

func TestScanDevices(t *testing.T) {
	t.Parallel()
	_, host := newHost(t)
	list, err := host.scan()
	if err != nil || len(list) != 3 {
		t.Fatalf("%+v %v", list, err)
	}
	stick := find(t, list, stickID)
	if !stick.Ready || stick.Name != "DataTraveler" || !reflect.DeepEqual(stick.nodes, []string{"/dev/bus/usb/001/004"}) {
		t.Errorf("Stick: %+v", stick)
	}
	if d := find(t, list, "usb:046d:c31c:1-2"); d.Ready || !strings.Contains(d.Reason, "usbhid") {
		t.Errorf("Tastatur: %+v", d)
	}
	card := find(t, list, cardID)
	if !card.Ready || !reflect.DeepEqual(card.nodes, []string{"/dev/vfio/vfio", "/dev/vfio/14"}) || len(card.functions) != 2 {
		t.Errorf("Karte: %+v", card)
	}
}

func TestUnsafeDevices(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		id     string
		change func(fakeHost)
		reason string
	}{
		"USB schon geöffnet":    {stickID, func(h fakeHost) { h.link("sys/bus/usb/devices/1-1:1.0/driver", "usbfs") }, "benutzt das Gerät gerade"},
		"USB inaktiv":           {stickID, func(h fakeHost) { _ = os.RemoveAll(filepath.Join(h.root, "sys/bus/usb/devices/1-1:1.0")) }, "nicht aktiv"},
		"Bildschirm des Hosts":  {cardID, func(h fakeHost) { h.put("sys/bus/pci/devices/0000:01:00.0/boot_vga", "1\n") }, "Bildschirm"},
		"keine IOMMU":           {cardID, func(h fakeHost) { h.link("sys/bus/pci/devices/0000:01:00.0/iommu_group", "") }, "IOMMU ist nicht aktiv"},
		"Host-Treiber":          {cardID, func(h fakeHost) { h.link("sys/bus/pci/devices/0000:01:00.0/driver", "nouveau") }, "nouveau"},
		"Ton nicht vorbereitet": {cardID, func(h fakeHost) { h.link("sys/bus/pci/devices/0000:01:00.1/driver", "snd_hda_intel") }, "snd_hda_intel"},
		"ohne Treiber":          {cardID, func(h fakeHost) { h.link("sys/bus/pci/devices/0000:01:00.0/driver", "") }, "keiner"},
		"fremdes Gerät":         {cardID, func(h fakeHost) { h.pci("0000:02:00.0", "0x010802", "14", "vfio-pci") }, "derselben IOMMU-Gruppe"},
		"ACS-Override":          {cardID, func(h fakeHost) { h.put("proc/cmdline", "pcie_acs_override=downstream") }, "pcie_acs_override"},
		"noiommu":               {cardID, func(h fakeHost) { h.put("sys/module/vfio/parameters/enable_unsafe_noiommu_mode", "Y\n") }, "noiommu"},
		"unsichere Interrupts":  {cardID, func(h fakeHost) { h.put("sys/module/vfio_iommu_type1/parameters/allow_unsafe_interrupts", "Y\n") }, "Interrupts"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, host := newHost(t)
			tc.change(h)
			list, err := host.scan()
			if err != nil {
				t.Fatal(err)
			}
			if d := find(t, list, tc.id); d.Ready || !strings.Contains(d.Reason, tc.reason) {
				t.Errorf("%+v", d)
			}
			_, err = usable(list, tc.id, true)
			wantCode(t, err, "vm_device_unsafe")
		})
	}
}

func TestDeviceIDs(t *testing.T) {
	t.Parallel()
	var c Config
	if err := json.Unmarshal([]byte(`{"devices":["`+stickID+`","`+cardID+`"]}`), &c); err != nil {
		t.Fatal(err)
	}
	if got := c.Devices.list(); !reflect.DeepEqual(got, []string{cardID, stickID}) {
		t.Fatal(got)
	}
	b, _ := json.Marshal(c)
	if !strings.Contains(string(b), `"devices":["`+cardID+`","`+stickID+`"]`) {
		t.Fatalf("%s", b)
	}
	if b, _ := json.Marshal(Config{}); strings.Contains(string(b), "devices") {
		t.Fatalf("%s", b)
	}
	for _, bad := range [][]string{
		{"usb:0951:1666:1-1 rw"}, {"usb:0951:1666:1-1\nDeviceAllow=/dev/sda"}, {"gpu:10de:2684:0000:01:00.0"},
		{stickID, stickID}, {"../../dev/sda"}, {""},
		{"usb:0951:1666:1-1", "usb:0951:1666:1-2", "usb:0951:1666:1-3", "usb:0951:1666:1-4", "usb:0951:1666:1-5"},
	} {
		if _, err := newDeviceIDs(bad); err == nil {
			t.Errorf("%q angenommen", bad)
		}
	}
}

func deviceSetup(t *testing.T) (*Service, *sysexectest.Fake, fakeHost, VM) {
	t.Helper()
	s, run, c := setup(t)
	h, host := newHost(t)
	s.host = host
	probe := s.probe
	s.probe = func() Overview { o := probe(); o.KVM = true; return o }
	fixture(t, s, c)
	run.On(stopped(t), status("inactive", ""))
	return s, run, h, VM{ID: testID, Config: c}
}

func admin() plans.Actor { return plans.Actor{UserID: 1, UserName: "chef", Admin: true} }

func TestSetDevices(t *testing.T) {
	s, run, h, _ := deviceSetup(t)
	ctx := context.Background()
	_, err := s.SetDevices(ctx, plans.Actor{UserName: "gast"}, testID, []string{stickID})
	if err == nil {
		t.Fatal("ohne Adminrechte zugewiesen")
	}
	for _, tc := range []struct{ id, code string }{
		{"usb:046d:c31c:1-2", "vm_device_unsafe"}, {"usb:0951:1666:1-9", "vm_device_missing"}, {"sda", "vm_device"},
	} {
		_, err := s.SetDevices(ctx, admin(), testID, []string{tc.id})
		wantCode(t, err, tc.code)
	}
	v, err := s.SetDevices(ctx, admin(), testID, []string{stickID, cardID})
	if err != nil || len(v.Devices.list()) != 2 {
		t.Fatalf("%+v %v", v, err)
	}
	list, err := s.Devices()
	if err != nil || find(t, list.Items, stickID).VM != testID || !list.IOMMU || !list.KVM {
		t.Fatalf("%+v %v", list, err)
	}
	// Ein zweiter Gast bekommt dasselbe Gerät nicht.
	const second = "fedcba9876543210"
	c := v.Config
	c.Name, c.Devices = "Zweite", ""
	if err := os.Mkdir(filepath.Join(s.dir, second), 0700); err != nil {
		t.Fatal(err)
	}
	if err := config(filepath.Join(s.dir, second), c); err != nil {
		t.Fatal(err)
	}
	cmd, _ := sysexec.VMStatus(second)
	run.On(cmd, sysexectest.Response{Stdout: []byte(strings.ReplaceAll(string(status("inactive", "").Stdout), testID, second))})
	_, err = s.SetDevices(ctx, admin(), second, []string{stickID})
	wantCode(t, err, "vm_device_taken")
	// Fehlt der Stick, bleibt die übrige Auswahl trotzdem änderbar.
	if err := os.RemoveAll(filepath.Join(h.root, "sys/bus/usb/devices/1-1")); err != nil {
		t.Fatal(err)
	}
	if v, err = s.SetDevices(ctx, admin(), testID, []string{stickID}); err != nil || v.Devices != stickID {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err = s.SetDevices(ctx, admin(), testID, nil); err != nil || v.Devices != "" {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestCreateRejectsDevices(t *testing.T) {
	s, _, c := setup(t)
	c.Devices = stickID
	_, err := s.Create(context.Background(), admin(), c)
	wantCode(t, err, "vm_device")
}

func TestPrepareDevices(t *testing.T) {
	s, _, _, v := deviceSetup(t)
	granted := []string{}
	s.host.grant = func(n string) error { granted = append(granted, n); return nil }
	reloads, reloadErr := 0, error(nil)
	s.host.reload = func(context.Context, sysexec.Runner) error { reloads++; return reloadErr }
	ctx, h := context.Background(), s.probe()

	if args, err := s.prepareDevices(ctx, v, h); err != nil || args != "" || reloads != 0 {
		t.Fatalf("ohne Geräte: %q %v", args, err)
	}
	v.Devices, _ = newDeviceIDs([]string{stickID, cardID})
	reloadErr = errors.New("systemd antwortet nicht")
	if _, err := s.prepareDevices(ctx, v, h); err == nil {
		t.Fatal("ohne geladene Rechte gestartet")
	}
	if _, err := os.Stat(s.dropIn(v.ID)); !os.IsNotExist(err) || len(granted) != 0 {
		t.Fatalf("Rechte blieben zurück: %v %v", err, granted)
	}
	reloadErr = nil
	before := reloads
	args, err := s.prepareDevices(ctx, v, h)
	if err != nil {
		t.Fatal(err)
	}
	want := "-device vfio-pci,host=0000:01:00.0,addr=0x10.0,multifunction=on -device vfio-pci,host=0000:01:00.1,addr=0x10.1" +
		" -device qemu-xhci,id=orausb,addr=0x18 -device usb-host,bus=orausb.0,hostdevice=/dev/bus/usb/001/004"
	if args != want {
		t.Errorf("Argumente:\n%s", args)
	}
	if !reflect.DeepEqual(granted, []string{"/dev/vfio/14", "/dev/bus/usb/001/004"}) {
		t.Errorf("Rechte: %v", granted)
	}
	b, err := os.ReadFile(s.dropIn(v.ID))
	rules := "# Von oraOS erzeugt\n[Service]\nDeviceAllow=/dev/vfio/vfio rw\nDeviceAllow=/dev/vfio/14 rw\nDeviceAllow=/dev/bus/usb/001/004 rw\n" +
		"LimitMEMLOCK=1536M\nExecStopPost=-+/usr/bin/chown root:root /dev/vfio/14 /dev/bus/usb/001/004\n"
	if err != nil || string(b) != rules {
		t.Errorf("Unit-Ergänzung: %v\n%s", err, b)
	}
	if _, err := s.prepareDevices(ctx, v, h); err != nil || reloads != before+1 {
		t.Errorf("unnötig neu geladen: %v, %d", err, reloads-before)
	}
	v.Devices = ""
	if _, err := s.prepareDevices(ctx, v, h); err != nil || reloads != before+2 {
		t.Errorf("Rechte nicht zurückgenommen: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(s.dropIn(v.ID))); !os.IsNotExist(err) {
		t.Errorf("Unit-Ergänzung blieb zurück: %v", err)
	}
}

func TestDeviceCleanupPreservesOtherUnits(t *testing.T) {
	for _, deleteVM := range []bool{false, true} {
		s, _, _, v := deviceSetup(t)
		s.host.reload = func(context.Context, sysexec.Runner) error { return nil }
		path := s.dropIn(v.ID)
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		other := filepath.Join(dir, "limits.conf")
		for _, name := range []string{path, other} {
			if err := os.WriteFile(name, []byte("[Service]\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}
		var err error
		if deleteVM {
			err = s.remove(v.ID)
		} else {
			err = s.allowDevices(context.Background(), v, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("Geräterechte blieben zurück: %v", err)
		}
		if _, err := os.Stat(other); err != nil {
			t.Errorf("Fremde Unit-Ergänzung entfernt (VM gelöscht: %t): %v", deleteVM, err)
		}
	}
}

func TestPrepareDevicesOhneKVM(t *testing.T) {
	s, _, _, v := deviceSetup(t)
	s.host.reload = func(context.Context, sysexec.Runner) error {
		t.Error("systemd trotz Ablehnung neu geladen")
		return nil
	}
	v.Devices = cardID
	_, err := s.prepareDevices(context.Background(), v, Overview{Available: true})
	wantCode(t, err, "vm_device_unsafe")
}

// Ohne Einstufung als Änderung verweigert sysexec das Neuladen und keine VM
// mit Geräten startet.
func TestReloadUnits(t *testing.T) {
	run := sysexectest.New()
	reload, err := sysexec.VMReload()
	if err != nil {
		t.Fatal(err)
	}
	run.On(reload, sysexectest.Response{})
	if err := reloadUnits(context.Background(), run); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceArgsWindows(t *testing.T) {
	t.Parallel()
	got := deviceArgs(true, []Device{{Kind: "gpu", functions: []string{"0000:01:00.0", "0000:01:00.1"}}, {Kind: "gpu", functions: []string{"0000:02:00.0"}}})
	want := "-device pcie-root-port,id=oragpu0,chassis=1,slot=1,addr=0x10" +
		" -device vfio-pci,host=0000:01:00.0,bus=oragpu0,addr=0x0.0,multifunction=on -device vfio-pci,host=0000:01:00.1,bus=oragpu0,addr=0x0.1" +
		" -device pcie-root-port,id=oragpu1,chassis=2,slot=2,addr=0x11 -device vfio-pci,host=0000:02:00.0,bus=oragpu1,addr=0x0.0"
	if got != want {
		t.Errorf("%s", got)
	}
}
