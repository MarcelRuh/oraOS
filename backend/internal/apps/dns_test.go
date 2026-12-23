package apps

import (
	"encoding/binary"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/store"
)

func TestDNSPortReinstall(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	ip := netip.MustParseAddr("10.77.70.1")
	e.s.Listening = func() Listeners { return Listeners{{53, "tcp"}: {ip}, {53, "udp"}: {ip}} }
	input := InstallInput{CatalogID: "adguardhome", Pool: "tank"}
	var first map[string]int
	for range 2 {
		cat, err := e.s.Catalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cat {
			if c.ID != "adguardhome" {
				continue
			}
			for _, p := range c.Ports {
				if p.TakenBy != "" || p.Suggested != p.Default {
					t.Fatalf("Port nach Entfernung blockiert: %+v", p)
				}
			}
		}
		e.mustDone(t)(e.s.Install(ctx, admin, input))
		a := e.app(t, input.CatalogID)
		if first != nil && !maps.Equal(a.Ports, first) {
			t.Fatalf("Ports geändert %v → %v", first, a.Ports)
		}
		first = a.Ports
		env, err := os.ReadFile(filepath.Join(e.s.Dir, a.ID, ".env"))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range []string{"DNS='192.168.1.10:53'", "DNS_UDP='192.168.1.10:53'", "WEB='8083'", "SETUP='3000'"} {
			if !strings.Contains(string(env), "ORAOS_PORT_"+entry+"\n") {
				t.Errorf("Bindung fehlt: %s", entry)
			}
		}
		if who := e.s.PortOwner(ctx, 53); who != a.Name {
			t.Fatalf("Eigentümer %q", who)
		}
		e.mustDone(t)(e.s.Remove(ctx, admin, a.ID))
		if who := e.s.PortOwner(ctx, 53); who != "" {
			t.Fatalf("Reservierung bleibt: %s", who)
		}
	}
}

func TestDNSBindingScope(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	local := netip.MustParseAddr("127.0.0.53")
	lan := netip.MustParseAddr("192.168.1.10")
	tcp, udp := PortUse{53, "tcp"}, PortUse{53, "udp"}
	for _, tt := range []struct {
		name        string
		sockets     Listeners
		addresses   []string
		wantBlocked bool
	}{
		{"loopback", Listeners{tcp: {local}, udp: {netip.IPv6Loopback()}}, []string{lan.String()}, false},
		{"LAN belegt", Listeners{tcp: {local, lan}}, []string{lan.String()}, true},
		{"UDP wildcard", Listeners{udp: {local, netip.IPv4Unspecified()}}, []string{lan.String()}, true},
		{"IPv6 wildcard", Listeners{tcp: {local, netip.IPv6Unspecified()}}, []string{lan.String()}, true},
		{"unbekannt", Listeners{tcp: {local, {}}}, []string{lan.String()}, true},
		{"mehrere Netze", Listeners{tcp: {local}}, []string{lan.String(), "192.168.2.10"}, true},
		{"keine private Adresse", Listeners{tcp: {local}}, []string{"203.0.113.1"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e.s.Addresses = func() []string { return tt.addresses }
			e.s.Listening = func() Listeners { return tt.sockets }
			pp, err := e.s.usedPorts(ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			spec := PortSpec{Name: "dns", Fixed: true, Container: 53, Default: 53, Protocol: "tcp"}
			for u := range tt.sockets {
				if pp.free(u) {
					t.Fatal("Port für beliebige Bindung freigegeben")
				}
				if _, blocked := pp.conflict(spec, u); blocked != tt.wantBlocked {
					t.Fatalf("Konflikt %v: %v", u, blocked)
				}
				pp.take(u, "andere App")
				if _, blocked := pp.conflict(spec, u); !blocked {
					t.Fatal("App übergangen")
				}
			}
		})
	}
}

func TestProcAddr(t *testing.T) {
	for _, ip := range []string{"10.77.70.1", "127.0.0.53", "::1", "0.0.0.0", "::"} {
		addr := netip.MustParseAddr(ip)
		b := addr.AsSlice()
		raw := ""
		for i := 0; i < len(b); i += 4 {
			raw += fmt.Sprintf("%08X", binary.NativeEndian.Uint32(b[i:]))
		}
		if got := procAddr(raw); got != addr {
			t.Errorf("%s: %v", raw, got)
		}
	}
}

func TestRemoveMissingComposeWithContainer(t *testing.T) {
	d := &listDocker{list: []listContainer{{project: "oraos-foo", names: "foo", image: "x", state: "running", status: "Up"}}}
	e := newListEnv(t, d, store.App{ID: "foo", State: StateRunning})
	p, _ := e.s.project("foo")
	if err := os.Remove(p.File()); err != nil {
		t.Fatal(err)
	}
	if err := e.s.removeProject(t.Context(), "foo"); err == nil {
		t.Fatal("laufender Container übersehen")
	}
	d.list[0].project = "oraos-foo-2"
	if err := e.s.removeProject(t.Context(), "foo"); err != nil {
		t.Fatal(err)
	}
}
