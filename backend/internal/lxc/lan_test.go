package lxc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"

	"oraos/internal/svc"
)

func TestLANConflict(t *testing.T) {
	err := actionError(errors.New(`Incus-Operation 400: Failed to start device "lan0": IP address "192.168.178.20" in use on parent network "lab0"`))
	var e *svc.Error
	if !errors.As(err, &e) || e.Status != 409 || e.Code != "ip" {
		t.Fatal(err)
	}
}

func TestRollbackAfterLANChange(t *testing.T) {
	snap := instance{Devices: devices{"lan0": fields{"nictype": "routed", "parent": "old", "ipv4.address": "192.168.178.253"}}}
	if err := new(Service).checkStoredIP(context.Background(), snap, instance{Name: "db"}, nil, true); err != nil {
		t.Fatal(err)
	}
	snap.Name = "other"
	if err := new(Service).checkStoredIP(context.Background(), snap, instance{Name: "db"}, []instance{snap}, true); err == nil {
		t.Fatal("Doppelte IP beim Rollback")
	}
}

func TestHomeLAN(t *testing.T) {
	lan := LAN{"lan:enp1s0", "192.168.178.254", 24, "192.168.178.1"}
	info := lanInfo{[]LAN{lan}, map[string]bool{"192.168.178.4": true}}
	guest := instance{Name: "guest", Devices: devices{}, Config: fields{}}
	req := Request{Network: lan.Network, IP: "192.168.178.253", Pool: "local", Cores: 1, Memory: 256}
	req.spec(guest.Config, guest.Devices)
	if err := info.validate(lan.Network, req.IP, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := info.validate(lan.Network, req.IP, "guest", []instance{guest}); err != nil {
		t.Fatal(err)
	}
	if err := info.validate("lan:docker0", req.IP, "", nil); err == nil {
		t.Fatal("Unbekannte Karte akzeptiert")
	}
	for _, ip := range []string{"", "::1", "192.168.178.2/24", "192.168.178.02", "192.168.179.2", "192.168.178.0", "192.168.178.1", "192.168.178.4", "192.168.178.253", "192.168.178.254", "192.168.178.255"} {
		if err := info.validate(lan.Network, ip, "other", []instance{guest}); err == nil {
			t.Errorf("Ungültige oder belegte IP akzeptiert: %q", ip)
		}
	}
	info.choices[0].Prefix = 23
	if err := info.validate(lan.Network, "192.168.178.255", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := info.validate(lan.Network, "192.168.179.255", "", nil); err == nil {
		t.Fatal("Broadcast bei /23 akzeptiert")
	}
}

func TestLANInterfaces(t *testing.T) {
	info := lanInfo{reserved: map[string]bool{}}
	gw := info.gateways("Iface Destination Gateway Flags RefCnt Use Metric Mask\neth0 00000000 01B2A8C0 0003 0 0 0 00000000\neth0 0000010A 02B2A8C0 0003 0 0 0 00FFFFFF")
	if gw["eth0"] != "192.168.178.1" || !info.reserved["192.168.178.2"] {
		t.Fatal(gw, info.reserved)
	}
	for _, name := range []string{"docker0", "vethor123", "oraosbr0", "br-123", "incusbr0", "../eth0", "eth0+", "-o", "tap0"} {
		if lanPort(net.Interface{Name: name, Flags: net.FlagBroadcast | net.FlagUp | net.FlagRunning}) {
			t.Errorf("%q akzeptiert", name)
		}
	}
	if !lanPort(net.Interface{Name: "bond0.20", Flags: net.FlagBroadcast | net.FlagUp | net.FlagRunning}) || lanPort(net.Interface{Name: "eth0", Flags: net.FlagBroadcast | net.FlagUp}) {
		t.Fatal("Aktive und inaktive Karten verwechselt")
	}
}

func TestLANDevice(t *testing.T) {
	x := instance{Name: "guest", Devices: devices{}, Config: fields{}, Status: "Running"}
	q := Request{Network: "lan:eth0", IP: "192.168.178.253", Pool: "local"}
	q.spec(x.Config, x.Devices)
	nic := x.Devices["lan0"]
	if nic["parent"] != "eth0" || nic["nictype"] != "routed" || len(nic["host_name"]) != 15 || !strings.HasPrefix(nic["host_name"], "vethor") || x.Devices["eth0"]["network"] != bridge || x.Devices["eth0"]["ipv4.address"] != "" {
		t.Fatal(x.Devices)
	}
	if err := json.Unmarshal([]byte(`{"state":{"network":{"eth0":{"addresses":[{"family":"inet","scope":"global","address":"10.77.70.8"}]},"lan0":{"addresses":[{"family":"inet","scope":"global","address":"192.168.178.253"}]}}}}`), &x); err != nil {
		t.Fatal(err)
	}
	if v := x.view(); v.Network != q.Network || v.IP != q.IP || v.Address != q.IP {
		t.Fatal(v)
	}
	x.Config["volatile.lan0.hwaddr"] = "mac"
	resetNetwork(x.Devices, x.Config)
	if v := x.view(); v.Network != "nat" || v.IP != "" || x.Devices["lan0"] != nil || x.Config["volatile.lan0.hwaddr"] != "" {
		t.Fatal(x.Devices, x.Config)
	}
	q.spec(x.Config, x.Devices)
	q.Network, q.IP = "br0", ""
	q.spec(x.Config, x.Devices)
	if x.Devices["lan0"] != nil || x.view().Network != "br0" {
		t.Fatal(x.Devices)
	}
}
