package system

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const twoIfaces = testIfaces + "allow-hotplug enp2s0\niface enp2s0 inet dhcp\niface enp2s0 inet6 auto\n"

func twoCards(t *testing.T) (*Network, *clock) {
	t.Helper()
	n, c := newNetwork(t)
	write(t, filepath.Dir(n.S.EtcRoot), "sys/class/net/enp2s0/device/vendor", "x")
	write(t, n.S.EtcRoot, "network/interfaces", twoIfaces)
	n.Addrs = func(name string) []string {
		if name == "enp1s0" {
			return []string{"192.168.178.50/24"}
		}
		return nil
	}
	return n, c
}

func TestNetworkAdditionalLocal(t *testing.T) {
	n, _ := twoCards(t)
	_, _, actor, _ := newService(t)
	main := NetInput{Iface: "enp1s0", Mode: "static", Address: "192.168.178.254/24", Gateway: "192.168.178.1", DNS: []string{"192.168.178.1"}}
	write(t, n.S.EtcRoot, "network/interfaces", rewriteInterfaces(twoIfaces, main.Iface, main))
	local := NetInput{Iface: "enp2s0", Mode: "static", Address: "192.168.178.253/24", LocalOnly: true}
	res, err := n.Apply(context.Background(), actor, local)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(n.dir("resolv.new")); !os.IsNotExist(err) {
		t.Fatal("DNS einer anderen Karte überschrieben")
	}
	if readTrim(n.dir("iface")) != "enp2s0" {
		t.Fatal("Hauptkarte unnötig neu gestartet")
	}
	if _, err = n.Confirm(context.Background(), actor, res.Token); err != nil {
		t.Fatal(err)
	}
}

func TestNetworkBatch(t *testing.T) {
	n, c := twoCards(t)
	ctx := context.Background()
	_, _, actor, _ := newService(t)
	main := NetInput{Iface: "enp1s0", Mode: "static", Address: "192.168.178.254/24", Gateway: "192.168.178.1", DNS: []string{"192.168.178.1"}}
	local := NetInput{Iface: "enp2s0", Mode: "static", Address: "192.168.178.253/24", LocalOnly: true}
	res, err := n.Apply(ctx, actor, local, main)
	if err != nil {
		t.Fatal(err)
	}
	if res.Pending == nil || len(res.Pending.Changes) != 2 || res.GatewayIface != "enp1s0" || readTrim(n.dir("iface")) != "enp2s0\nenp1s0" {
		t.Fatalf("unvollständige Umstellung: %+v", res)
	}
	next := readTrimRaw(n.etc("network/interfaces"))
	if strings.Count(next, "gateway") != 1 || !strings.Contains(next, "oraos-local 192.168.178.0/24") || strings.Count(next, "inet6 auto") != 2 || !strings.Contains(readTrim(n.dir("resolv.new")), "nameserver 192.168.178.1") {
		t.Fatal(next)
	}
	waitFor(t, "gemeinsame Frist", func() bool { return pendingState(n) == netWaiting })
	c.set(c.now().Add(61 * time.Second))
	if _, err := n.Confirm(ctx, actor, res.Token); err == nil {
		t.Fatal("zu spät bestätigt")
	}
	waitFor(t, "beide Karten zurückgesetzt", func() bool { return pendingState(n) == "" })
	if got := readTrimRaw(n.etc("network/interfaces")); got != twoIfaces {
		t.Fatal(got)
	}
	res, err = n.Apply(ctx, actor, main, local)
	if err != nil {
		t.Fatal(err)
	}
	v, err := n.Confirm(ctx, actor, res.Token)
	if err != nil || v.Last == nil || v.Last.Result != "confirmed" || !strings.Contains(v.Last.Iface, "enp2s0") {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := n.Apply(ctx, actor, main, local); status(err) != http.StatusBadRequest {
		t.Fatalf("unverändert: %v", err)
	}
	main.Address, local.Address = local.Address, main.Address
	if _, _, err := n.planChanges(next, []NetInput{main, local}); err != nil {
		t.Fatalf("Adressentausch: %v", err)
	}
	local.Address = "192.168.178.252/24"
	_, changes, err := n.planChanges(next, []NetInput{local})
	if err != nil || len(changes) != 1 {
		t.Fatalf("Nebenkartentausch: %v", err)
	}
}

func TestNetworkBatchRejectsConflictsBeforeWrite(t *testing.T) {
	n, _ := twoCards(t)
	_, _, actor, _ := newService(t)
	main := NetInput{Iface: "enp1s0", Mode: "static", Address: "192.168.178.254/24", Gateway: "192.168.178.1"}
	local := NetInput{Iface: "enp2s0", Mode: "static", Address: "192.168.178.253/24", LocalOnly: true}
	for label, bad := range map[string]NetInput{
		"gleiche Karte":     main,
		"gleiche IP":        {Iface: "enp2s0", Mode: "static", Address: "192.168.178.254/16", LocalOnly: true},
		"Gateway als IP":    {Iface: "enp2s0", Mode: "static", Address: "192.168.178.1/24", LocalOnly: true},
		"zweites Gateway":   {Iface: "enp2s0", Mode: "static", Address: local.Address, Gateway: main.Gateway},
		"lokal mit DNS":     {Iface: "enp2s0", Mode: "static", Address: local.Address, DNS: []string{main.Gateway}, LocalOnly: true},
		"lokal mit Gateway": {Iface: "enp2s0", Mode: "static", Address: local.Address, Gateway: main.Gateway, LocalOnly: true},
		"lokal mit DHCP":    {Iface: "enp2s0", Mode: "dhcp", LocalOnly: true},
		"virtuell":          {Iface: "docker0", Mode: "dhcp"},
	} {
		if _, err := n.Apply(context.Background(), actor, main, bad); status(err) != http.StatusBadRequest {
			t.Errorf("%s: %v", label, err)
		}
	}
	local.Address = "192.168.1.1/24"
	if _, err := n.Apply(context.Background(), actor, NetInput{Iface: "enp1s0", Mode: "dhcp"}, local); err == nil {
		t.Fatal("Gateway der unveränderten DHCP-Karte als lokale Adresse zugelassen")
	}
	local.Address = "192.168.178.50/24"
	if _, err := n.Apply(context.Background(), actor, local); err == nil {
		t.Error("aktive DHCP-Adresse übersehen")
	}
	local.Address = main.Address
	if _, _, err := n.planChanges(rewriteInterfaces(twoIfaces, main.Iface, main), []NetInput{local}); err == nil {
		t.Error("konfigurierte Adresse übersehen")
	}
	if _, _, err := n.planChanges(twoIfaces+"iface enp2s0 inet manual\n", []NetInput{main, local}); status(err) != http.StatusConflict {
		t.Errorf("manuell: %v", err)
	}
	if _, ok := n.marker(); ok || readTrimRaw(n.etc("network/interfaces")) != twoIfaces {
		t.Fatal("Teiländerung")
	}
}
