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

const testIfaces = `# Debian-Standard
source /etc/network/interfaces.d/*

auto lo
iface lo inet loopback

allow-hotplug enp1s0
iface enp1s0 inet dhcp
iface enp1s0 inet6 auto
`

func newNetwork(t *testing.T) (*Network, *clock) {
	t.Helper()
	s, _, _, _ := newService(t)
	root := filepath.Dir(s.EtcRoot)
	write(t, root, "etc/network/interfaces", testIfaces)
	write(t, root, "etc/resolv.conf", "nameserver 192.168.1.1\n")
	write(t, root, "sys/class/net/enp1s0/address", "52:54:00:12:34:56\n")
	write(t, root, "sys/class/net/enp1s0/operstate", "up\n")
	write(t, root, "sys/class/net/enp1s0/speed", "1000\n")
	write(t, root, "sys/class/net/enp1s0/device/vendor", "0x8086\n")
	write(t, root, "sys/class/net/docker0/address", "02:42:00:00:00:01\n") // ohne device → keine echte Karte
	write(t, root, "sys/class/net/lo/address", "00:00:00:00:00:00\n")
	write(t, root, "proc/net/route", "Iface Destination Gateway Flags RefCnt Use Metric Mask\nenp1s0 00000000 0101A8C0 0003 0 0 0 00000000\nenp1s0 0001A8C0 00000000 0001 0 0 0 00FFFFFF\n")
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	n := &Network{S: s, Dir: filepath.Join(root, "netdir"), Window: 60 * time.Second, Poll: 2 * time.Millisecond, Now: c.now,
		Addrs: func(string) []string { return []string{"192.168.1.50/24"} }}
	n.Start = SimulateNetwork(n)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	n.Resume(ctx)
	return n, c
}

func static(addr string) NetInput {
	return NetInput{Iface: "enp1s0", Mode: "static", Address: addr, Gateway: "192.168.1.1", DNS: []string{"1.1.1.1", " 9.9.9.9 "}}
}

// waitFor wartet, bis cond true ist (der Wächter läuft im Hintergrund).
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("Zeitüberschreitung: %s", what)
}

func pendingState(n *Network) string {
	v, _ := n.Get(context.Background())
	if v.Pending == nil {
		return ""
	}
	return v.Pending.State
}

func TestNetworkGet(t *testing.T) {
	n, _ := newNetwork(t)
	v, err := n.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Interfaces) != 1 || v.Interfaces[0].Name != "enp1s0" {
		t.Fatalf("Karten: %+v", v.Interfaces)
	}
	i := v.Interfaces[0]
	if i.Mode != "dhcp" || !i.Up || i.SpeedMbps != 1000 || i.MAC != "52:54:00:12:34:56" || len(i.Addresses) != 1 {
		t.Fatalf("Karte: %+v", i)
	}
	if v.Gateway != "192.168.1.1" || len(v.DNS) != 1 || v.DNS[0] != "192.168.1.1" || v.Pending != nil || v.Window != 60 {
		t.Fatalf("Ansicht: %+v", v)
	}
}

func TestNetworkValidate(t *testing.T) {
	bad := map[string]NetInput{
		"Modus":           {Mode: "ppp"},
		"ohne Präfix":     {Mode: "static", Address: "192.168.1.20", Gateway: "192.168.1.1"},
		"IPv6":            {Mode: "static", Address: "fd00::5/64", Gateway: "fd00::1"},
		"/31":             {Mode: "static", Address: "192.168.1.20/31", Gateway: "192.168.1.21"},
		"/4":              {Mode: "static", Address: "10.0.0.5/4", Gateway: "10.0.0.1"},
		"Netzadresse":     {Mode: "static", Address: "192.168.1.0/24", Gateway: "192.168.1.1"},
		"Broadcast":       {Mode: "static", Address: "192.168.1.255/24", Gateway: "192.168.1.1"},
		"Loopback":        {Mode: "static", Address: "127.0.0.5/8", Gateway: "127.0.0.1"},
		"Link-Local":      {Mode: "static", Address: "169.254.3.4/16", Gateway: "169.254.0.1"},
		"Multicast":       {Mode: "static", Address: "224.0.0.5/24", Gateway: "224.0.0.1"},
		"Gateway fehlt":   {Mode: "static", Address: "192.168.1.20/24"},
		"Gateway fremd":   {Mode: "static", Address: "192.168.1.20/24", Gateway: "192.168.2.1"},
		"Gateway gleich":  {Mode: "static", Address: "192.168.1.20/24", Gateway: "192.168.1.20"},
		"DNS ungültig":    {Mode: "static", Address: "192.168.1.20/24", Gateway: "192.168.1.1", DNS: []string{"dns.example"}},
		"DNS zu viele":    {Mode: "static", Address: "192.168.1.20/24", Gateway: "192.168.1.1", DNS: []string{"1.1.1.1", "1.0.0.1", "9.9.9.9", "8.8.8.8"}},
		"Zeilenumbruch":   {Mode: "static", Address: "192.168.1.20/24\n\tup rm -rf /", Gateway: "192.168.1.1"},
		"DNS Einschleuse": {Mode: "static", Address: "192.168.1.20/24", Gateway: "192.168.1.1", DNS: []string{"1.1.1.1\n\tpre-up reboot"}},
	}
	for name, in := range bad {
		if _, err := validateNet(in); status(err) != http.StatusBadRequest {
			t.Errorf("%s: erwartet 400, bekam %v", name, err)
		}
	}
	got, err := validateNet(NetInput{Mode: "static", Address: " 10.0.0.5/8 ", Gateway: "10.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Address != "10.0.0.5/8" || len(got.DNS) != 1 || got.DNS[0] != "10.0.0.1" {
		t.Fatalf("normalisiert: %+v", got)
	}
}

func TestRewriteInterfaces(t *testing.T) {
	in, _ := validateNet(static("192.168.1.20/24"))
	in.Iface = "enp1s0"
	out := rewriteInterfaces(testIfaces, "enp1s0", in)
	want := "allow-hotplug enp1s0\niface enp1s0 inet static\n\taddress 192.168.1.20/24\n\tgateway 192.168.1.1\n\tdns-nameservers 1.1.1.1 9.9.9.9\niface enp1s0 inet6 auto\n"
	if !strings.HasSuffix(out, want) || !strings.Contains(out, "iface lo inet loopback") || strings.Count(out, "allow-hotplug enp1s0") != 1 {
		t.Fatalf("umgeschrieben:\n%s", out)
	}
	// Und zurück auf DHCP – IPv6 bleibt.
	back := rewriteInterfaces(out, "enp1s0", NetInput{Mode: "dhcp"})
	if back != testIfaces {
		t.Fatalf("zurück:\n%s", back)
	}
	// Karte ohne Abschnitt: wird angehängt und aktiviert.
	added := rewriteInterfaces("auto lo\niface lo inet loopback\n", "enp2s0", NetInput{Mode: "dhcp"})
	if added != "auto lo\niface lo inet loopback\n\nauto enp2s0\niface enp2s0 inet dhcp\n" {
		t.Fatalf("angehängt:\n%s", added)
	}
	// Alte Schreibweise mit netmask wird gelesen.
	st := parseInterfaces("iface eth0 inet static\n  address 10.1.2.3\n  netmask 255.255.0.0\n  gateway 10.1.0.1\n")["eth0"]
	if st.mode != "static" || st.address != "10.1.2.3/16" || st.gateway != "10.1.0.1" {
		t.Fatalf("netmask: %+v", st)
	}
}

func TestNetworkApplyConfirm(t *testing.T) {
	n, _ := newNetwork(t)
	ctx := context.Background()
	_, _, actor, _ := newService(t)
	res, err := n.Apply(ctx, actor, static("192.168.1.20/24"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Token) != 48 || res.Pending == nil {
		t.Fatalf("Antwort: %+v", res)
	}
	conf, _ := os.ReadFile(n.etc("network/interfaces"))
	if !strings.Contains(string(conf), "address 192.168.1.20/24") {
		t.Fatalf("nicht umgestellt:\n%s", conf)
	}
	// Zweite Umstellung, solange eine läuft: Konflikt.
	if _, err := n.Apply(ctx, actor, static("192.168.1.21/24")); status(err) != http.StatusConflict {
		t.Fatalf("Konflikt erwartet: %v", err)
	}
	if _, err := n.Confirm(ctx, actor, "falsch"); status(err) != http.StatusForbidden {
		t.Fatalf("falscher Code: %v", err)
	}
	waitFor(t, "waiting", func() bool { return pendingState(n) == netWaiting })
	v, err := n.Confirm(ctx, actor, res.Token)
	if err != nil {
		t.Fatal(err)
	}
	if v.Pending != nil || v.Last == nil || v.Last.Result != "confirmed" || v.Interfaces[0].Mode != "static" {
		t.Fatalf("nach Bestätigung: %+v", v)
	}
	if _, err := os.Stat(n.dir("interfaces.bak")); !os.IsNotExist(err) {
		t.Fatalf("Sicherung sollte weg sein: %v", err)
	}
	if prev, err := os.ReadFile(n.dir("interfaces.prev")); err != nil || !strings.Contains(string(prev), "inet dhcp") {
		t.Fatalf("vorherige Einstellung fehlt: %v %s", err, prev)
	}
	if _, err := n.Confirm(ctx, actor, res.Token); status(err) != http.StatusConflict {
		t.Fatalf("doppelt bestätigt: %v", err)
	}
	// Gleiche Einstellung nochmal: nichts zu tun.
	if _, err := n.Apply(ctx, actor, static("192.168.1.20/24")); status(err) != http.StatusBadRequest {
		t.Fatalf("unverändert: %v", err)
	}
}

func TestNetworkRollback(t *testing.T) {
	n, c := newNetwork(t)
	ctx := context.Background()
	_, _, actor, _ := newService(t)
	res, err := n.Apply(ctx, actor, static("192.168.1.20/24"))
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "waiting", func() bool { return pendingState(n) == netWaiting })
	c.set(c.now().Add(61 * time.Second))
	waitFor(t, "zurückgesetzt", func() bool {
		v, _ := n.Get(ctx)
		return v.Pending == nil && v.Last != nil
	})
	v, _ := n.Get(ctx)
	if v.Last.Result != "rolledBack" {
		t.Fatalf("Ergebnis: %+v", v.Last)
	}
	conf, _ := os.ReadFile(n.etc("network/interfaces"))
	if string(conf) != testIfaces {
		t.Fatalf("nicht zurückgesetzt:\n%s", conf)
	}
	if _, err := n.Confirm(ctx, actor, res.Token); status(err) != http.StatusConflict {
		t.Fatalf("Bestätigung nach Ablauf: %v", err)
	}
}

func TestNetworkResumeAfterRestart(t *testing.T) {
	n, c := newNetwork(t)
	_, _, actor, _ := newService(t)
	gctx, stop := context.WithCancel(context.Background())
	n.Resume(gctx) // eigener Kontext, damit wir „orad beenden“ können
	if _, err := n.Apply(context.Background(), actor, static("192.168.1.20/24")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "waiting", func() bool { return pendingState(n) == netWaiting })
	stop() // orad endet, Merker bleibt liegen
	waitFor(t, "Wächter beendet", func() bool { n.mu.Lock(); defer n.mu.Unlock(); return !n.guarding })

	// „Neustart“: neues Network auf denselben Dateien, Frist längst vorbei.
	c.set(c.now().Add(10 * time.Minute))
	n2 := &Network{S: n.S, Dir: n.Dir, EtcRoot: n.EtcRoot, Window: n.Window, Poll: n.Poll, Now: c.now, Addrs: n.Addrs}
	n2.Start = SimulateNetwork(n2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n2.Resume(ctx)
	waitFor(t, "zurückgesetzt nach Neustart", func() bool {
		v, _ := n2.Get(ctx)
		return v.Pending == nil && v.Last != nil && v.Last.Result == "rolledBack"
	})
	conf, _ := os.ReadFile(n2.etc("network/interfaces"))
	if string(conf) != testIfaces {
		t.Fatalf("nicht zurückgesetzt:\n%s", conf)
	}
}

func TestNetworkApplyFailed(t *testing.T) {
	n, _ := newNetwork(t)
	_, _, actor, _ := newService(t)
	n.Start = func(_ context.Context, action string) error {
		return os.WriteFile(n.dir("result"), []byte("failed 1\n"), 0o644)
	}
	if _, err := n.Apply(context.Background(), actor, static("192.168.1.20/24")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "fehlgeschlagen", func() bool {
		v, _ := n.Get(context.Background())
		return v.Pending == nil && v.Last != nil && v.Last.Result == "failed"
	})
}

func TestNetworkGuards(t *testing.T) {
	n, _ := newNetwork(t)
	ctx := context.Background()
	_, _, actor, _ := newService(t)
	if _, err := n.Apply(ctx, actor, NetInput{Iface: "docker0", Mode: "dhcp"}); status(err) != http.StatusBadRequest {
		t.Fatalf("docker0: %v", err)
	}
	if _, err := n.Apply(ctx, actor, NetInput{Iface: "../x", Mode: "dhcp"}); status(err) != http.StatusBadRequest {
		t.Fatalf("Pfad: %v", err)
	}
	user := actor
	user.Admin = false
	if _, err := n.Apply(ctx, user, static("192.168.1.20/24")); status(err) != http.StatusForbidden {
		t.Fatalf("kein Admin: %v", err)
	}
	// Von Hand eingerichtete Karte (Bridge-Methode „manual“) bleibt unberührt.
	write(t, filepath.Dir(n.S.EtcRoot), "etc/network/interfaces", "auto enp1s0\niface enp1s0 inet manual\n")
	if _, err := n.Apply(ctx, actor, static("192.168.1.20/24")); status(err) != http.StatusConflict {
		t.Fatalf("manual: %v", err)
	}
}
