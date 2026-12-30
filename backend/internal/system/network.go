package system

// Netzwerk: Netzwerkkarten anzeigen und die IPv4-Einstellungen mehrerer Karten
// ändern (automatisch per DHCP oder feste Adresse) – mit Rollback-Guard.
//
// Ablauf beim Ändern:
//
//  1. orad prüft die Eingabe, erzeugt die neue /etc/network/interfaces und
//     legt sie mit einem Merker (pending.json) in Dir ab.
//  2. oraos-network@apply.service (eigene Unit, orad ist dafür zu stark
//     eingeschränkt) sichert die alte Datei, setzt die neue ein und startet
//     nur die geänderten Karten neu. Das Ergebnis steht danach in Dir/result.
//  3. Ab dann läuft eine Frist (NetConfirmWindow). Nur wer die Oberfläche
//     über die neue Adresse erreicht, kann mit dem Einmal-Code bestätigen.
//  4. Ohne Bestätigung startet orad oraos-network@rollback.service: die alte
//     Einstellung kommt zurück. Das passiert auch nach einem Neustart von
//     orad oder des Geräts, solange der Merker noch da ist.

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

const (
	// NetworkDir ist der Arbeitsordner, den sich orad und oraos-network teilen.
	NetworkDir = "/var/lib/oraos/network"
	// NetConfirmWindow ist die Frist für die Bestätigung nach dem Umstellen.
	NetConfirmWindow = 60 * time.Second
	// netStepTimeout begrenzt Umstellen und Zurücksetzen (das Skript selbst).
	netStepTimeout = 2 * time.Minute

	keyNetLast = "network.last"

	netApplying = "applying" // Skript stellt um
	netWaiting  = "waiting"  // umgestellt, wartet auf Bestätigung
	netRollback = "rollback" // Skript setzt zurück
)

var nicName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$`)

// NetIface ist eine Netzwerkkarte mit Live-Zustand und Einstellung.
type NetIface struct {
	Name      string   `json:"name"`
	MAC       string   `json:"mac"`
	Up        bool     `json:"up"`
	SpeedMbps int      `json:"speedMbps,omitempty"`
	Addresses []string `json:"addresses"`
	// Mode: dhcp, static oder other (von Hand eingerichtet, hier nicht änderbar).
	Mode    string   `json:"mode"`
	Address string   `json:"address,omitempty"`
	Gateway string   `json:"gateway,omitempty"`
	DNS     []string `json:"dns"`
}

// NetPending beschreibt eine laufende Umstellung.
type NetPending struct {
	Changes []NetInput `json:"changes,omitempty"`
	Iface   string     `json:"iface"`
	Mode    string     `json:"mode"`
	Address string     `json:"address,omitempty"`
	State   string     `json:"state"`
	// Deadline (Unix-Sekunden): Ende der Bestätigungsfrist bzw. des Schritts.
	Deadline int64 `json:"deadline"`
}

// NetLast ist das Ergebnis der letzten Umstellung.
type NetLast struct {
	// Result: confirmed, rolledBack oder failed.
	Result  string `json:"result"`
	Iface   string `json:"iface"`
	At      int64  `json:"at"`
	Message string `json:"message"`
}

// NetView ist die Antwort von GET /system/network.
type NetView struct {
	GatewayIface string `json:"gatewayIface,omitempty"`
	// Supported: das Gerät nutzt /etc/network/interfaces (ifupdown, Debian-
	// Standard). Sonst wird das Netzwerk anders verwaltet und ist hier nur lesbar.
	Supported  bool        `json:"supported"`
	Interfaces []NetIface  `json:"interfaces"`
	Gateway    string      `json:"gateway,omitempty"`
	DNS        []string    `json:"dns"`
	Pending    *NetPending `json:"pending,omitempty"`
	Last       *NetLast    `json:"last,omitempty"`
	// Window ist die Bestätigungsfrist in Sekunden.
	Window int `json:"window"`
}

// NetInput ist der Inhalt von PUT /system/network.
type NetInput struct {
	LocalOnly bool     `json:"localOnly,omitempty"`
	Iface     string   `json:"iface"`
	Mode      string   `json:"mode"`
	Address   string   `json:"address,omitempty"`
	Gateway   string   `json:"gateway,omitempty"`
	DNS       []string `json:"dns,omitempty"`
}

// NetApplied ist die Antwort auf eine gestartete Umstellung. Token gibt es
// nur hier – damit bestätigt die Oberfläche über die neue Adresse.
type NetApplied struct {
	NetView
	Token string `json:"token"`
}

// netMarker ist pending.json (nur orad liest und schreibt ihn).
type netMarker struct {
	NetPending
	TokenHash string `json:"tokenHash"`
	Since     int64  `json:"since"`
}

// Network verwaltet die Netzwerkeinstellung.
type Network struct {
	S *Service
	// Dir ist der gemeinsame Arbeitsordner (Standard NetworkDir).
	Dir string
	// EtcRoot und SysRoot (Standard: die des Service) – im Entwicklungsmodus
	// zeigen sie auf ein Spielzeug-System.
	EtcRoot, SysRoot string
	// Start startet das Hilfsskript ("apply" oder "rollback"). Standard:
	// systemctl start oraos-network@<action>.service.
	Start func(ctx context.Context, action string) error
	// Addrs liefert die aktuellen Adressen einer Karte (CIDR). Standard: Kernel.
	Addrs func(name string) []string
	// Window ist die Bestätigungsfrist (Standard NetConfirmWindow).
	Window time.Duration
	// Poll ist der Prüfabstand des Wächters (Standard 1 s).
	Poll time.Duration
	// Now ist austauschbar für Tests.
	Now func() time.Time

	mu       sync.Mutex
	guarding bool
	base     context.Context
}

func (n *Network) now() time.Time {
	if n.Now != nil {
		return n.Now()
	}
	return time.Now()
}

func (n *Network) dir(p string) string { return filepath.Join(or(n.Dir, NetworkDir), p) }
func (n *Network) etc(p string) string {
	if n.EtcRoot != "" {
		return filepath.Join(n.EtcRoot, p)
	}
	return n.S.etc(p)
}
func (n *Network) sys(p string) string {
	if n.SysRoot != "" {
		return filepath.Join(n.SysRoot, p)
	}
	return n.S.sys(p)
}

func (n *Network) window() time.Duration {
	if n.Window > 0 {
		return n.Window
	}
	return NetConfirmWindow
}

func (n *Network) start(ctx context.Context, action string) error {
	if n.Start != nil {
		return n.Start(ctx, action)
	}
	c, err := sysexec.SystemctlUnit("start", "oraos-network@"+action+".service")
	if err != nil {
		return err
	}
	_, err = svc.Do(ctx, n.S.Run, "system.network", c)
	return err
}

// ---- Lesen ----

// Get liefert Karten, aktuelle Einstellung und eine laufende Umstellung.
func (n *Network) Get(ctx context.Context) (NetView, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.view(ctx)
}

func (n *Network) view(ctx context.Context) (NetView, error) {
	v := NetView{Interfaces: []NetIface{}, DNS: []string{}, Window: int(n.window() / time.Second)}
	conf, err := os.ReadFile(n.etc("network/interfaces"))
	v.Supported = err == nil
	stanzas := parseInterfaces(string(conf))
	for _, name := range n.nics() {
		ifc := NetIface{Name: name, Mode: "other", Addresses: []string{}, DNS: []string{}}
		ifc.MAC = readTrim(n.sys("class/net/" + name + "/address"))
		ifc.Up = readTrim(n.sys("class/net/"+name+"/operstate")) == "up"
		if sp, err := strconv.Atoi(readTrim(n.sys("class/net/" + name + "/speed"))); err == nil && sp > 0 {
			ifc.SpeedMbps = sp
		}
		if st, ok := stanzas[name]; ok {
			ifc.Mode, ifc.Address, ifc.Gateway = st.mode, st.address, st.gateway
			if st.dns != nil {
				ifc.DNS = st.dns
			}
		}
		ifc.Addresses = append(ifc.Addresses, n.addrs(name)...)
		v.Interfaces = append(v.Interfaces, ifc)
	}
	v.GatewayIface, v.Gateway = defaultRoute(n.S.proc("net/route"))
	v.DNS = resolvers(n.etc("resolv.conf"))
	if m, ok := n.marker(); ok {
		p := m.NetPending
		v.Pending = &p
	}
	if raw, ok, err := n.S.Store.Setting(ctx, keyNetLast); err != nil {
		return v, err
	} else if ok {
		var l NetLast
		if json.Unmarshal([]byte(raw), &l) == nil && l.Result != "" {
			v.Last = &l
		}
	}
	return v, nil
}

// nics listet die echten Netzwerkkarten (mit Gerät, ohne Docker/Bridges).
func (n *Network) nics() []string {
	ents, err := os.ReadDir(n.sys("class/net"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		name := e.Name()
		if !nicName.MatchString(name) || name == "lo" {
			continue
		}
		if _, err := os.Stat(n.sys("class/net/" + name + "/device")); err != nil {
			continue
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func kernelAddrs(name string) []string {
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return nil
	}
	addrs, _ := ifc.Addrs()
	var out []string
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLinkLocalUnicast() {
			out = append(out, ipn.String())
		}
	}
	return out
}

// defaultRoute liest die aktive IPv4-Standardroute mit der kleinsten Metrik.
// Bei mehreren Karten müssen Gateway und DNS von derselben Karte stammen.
func defaultRoute(path string) (iface, gateway string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	var best uint64
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 8 || fs[1] != "00000000" || fs[7] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(fs[3], 16, 32)
		if err != nil || flags&1 == 0 { // RTF_UP
			continue
		}
		metric, err := strconv.ParseUint(fs[6], 10, 32)
		if err != nil || (iface != "" && metric >= best) {
			continue
		}
		v, err := strconv.ParseUint(fs[2], 16, 32)
		if err != nil {
			continue
		}
		iface, best, gateway = fs[0], metric, ""
		if v != 0 {
			// Little-Endian wie im Kernel auf AMD64 und ARM64.
			gateway = netip.AddrFrom4([4]byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}).String()
		}
	}
	return iface, gateway
}

func resolvers(path string) []string {
	out := []string{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		fs := strings.Fields(l)
		if len(fs) >= 2 && fs[0] == "nameserver" {
			if a, err := netip.ParseAddr(fs[1]); err == nil {
				out = append(out, a.String())
			}
		}
	}
	return out
}

// ---- /etc/network/interfaces ----

type stanza struct {
	localOnly              bool
	mode, address, gateway string
	dns                    []string
}

// Schlüsselwörter, mit denen in ifupdown ein neuer Abschnitt beginnt.
func topKeyword(w string) bool {
	switch w {
	case "iface", "mapping", "auto", "source", "source-directory", "rename":
		return true
	}
	return strings.HasPrefix(w, "allow-")
}

// parseInterfaces liest die IPv4-Abschnitte (iface X inet …) je Karte.
func parseInterfaces(conf string) map[string]stanza {
	out := map[string]stanza{}
	var cur string
	var st stanza
	var netmask string
	flush := func() {
		if cur == "" {
			return
		}
		if st.mode == "static" && st.address != "" && !strings.Contains(st.address, "/") && netmask != "" {
			if m, err := netip.ParseAddr(netmask); err == nil && m.Is4() {
				b := m.As4()
				bits := 0
				for _, x := range b {
					for i := 7; i >= 0; i-- {
						if x&(1<<i) != 0 {
							bits++
						}
					}
				}
				st.address += "/" + strconv.Itoa(bits)
			}
		}
		if _, exists := out[cur]; exists {
			st.mode = "other"
		}
		out[cur] = st
		cur, st, netmask = "", stanza{}, ""
	}
	for _, l := range strings.Split(conf, "\n") {
		fs := strings.Fields(l)
		if len(fs) == 0 || strings.HasPrefix(fs[0], "#") {
			continue
		}
		if topKeyword(fs[0]) {
			flush()
			if fs[0] == "iface" && len(fs) >= 4 && fs[2] == "inet" {
				cur = fs[1]
				switch fs[3] {
				case "dhcp", "static":
					st.mode = fs[3]
				default:
					st.mode = "other"
				}
			}
			continue
		}
		if cur == "" || len(fs) < 2 {
			continue
		}
		switch fs[0] {
		case "address":
			st.address = fs[1]
		case "netmask":
			netmask = fs[1]
		case "gateway":
			st.gateway = fs[1]
		case "oraos-local":
			st.localOnly = true
		case "dns-nameservers":
			st.dns = append(st.dns, fs[1:]...)
		}
	}
	flush()
	return out
}

// rewriteInterfaces ersetzt den IPv4-Abschnitt einer Karte (alles andere,
// z. B. inet6 und Kommentare, bleibt). Fehlt er, wird er angehängt.
func rewriteInterfaces(conf, iface string, in NetInput) string {
	block := []string{"iface " + iface + " inet " + in.Mode}
	if in.Mode == "static" {
		block = append(block, "\taddress "+in.Address)
		if in.LocalOnly {
			pfx, _ := netip.ParsePrefix(in.Address)
			block = append(block, "\toraos-local "+pfx.Masked().String())
		} else if in.Gateway != "" {
			block = append(block, "\tgateway "+in.Gateway)
		}
		if len(in.DNS) > 0 {
			block = append(block, "\tdns-nameservers "+strings.Join(in.DNS, " "))
		}
	}
	lines := strings.Split(strings.TrimRight(conf, "\n"), "\n")
	start, end := -1, -1
	declared := false
	for i, l := range lines {
		fs := strings.Fields(l)
		if len(fs) >= 2 && (fs[0] == "auto" || strings.HasPrefix(fs[0], "allow-")) && slices.Contains(fs[1:], iface) {
			declared = true
		}
		if start < 0 && len(fs) >= 3 && fs[0] == "iface" && fs[1] == iface && fs[2] == "inet" {
			start, end = i, len(lines)
			for j := i + 1; j < len(lines); j++ {
				g := strings.Fields(lines[j])
				if len(g) > 0 && topKeyword(g[0]) {
					end = j
					break
				}
			}
			// Leerzeilen und Kommentare vor dem nächsten Abschnitt bleiben stehen.
			for end > i+1 {
				g := strings.Fields(lines[end-1])
				if len(g) == 0 || strings.HasPrefix(g[0], "#") {
					end--
					continue
				}
				break
			}
		}
	}
	var out []string
	if start >= 0 {
		out = append(out, lines[:start]...)
		if !declared {
			out = append(out, "auto "+iface)
		}
		out = append(out, block...)
		out = append(out, lines[end:]...)
	} else {
		out = append(out, lines...)
		out = append(out, "")
		if !declared {
			out = append(out, "auto "+iface)
		}
		out = append(out, block...)
	}
	return strings.Join(out, "\n") + "\n"
}

// validate prüft und normalisiert die Eingabe.
func validateNet(in NetInput) (NetInput, error) {
	out := NetInput{Iface: in.Iface, Mode: in.Mode}
	if in.LocalOnly && (in.Mode != "static" || in.Gateway != "" || len(in.DNS) > 0) {
		return out, svc.Bad("invalid_local", "Lokale Karten benötigen eine feste Adresse ohne Gateway und DNS.")
	}
	switch in.Mode {
	case "dhcp":
		return out, nil
	case "static":
	default:
		return out, svc.Bad("invalid_mode", "Bitte „Automatisch (DHCP)“ oder „Feste Adresse“ wählen.")
	}
	addr := strings.TrimSpace(in.Address)
	pfx, err := netip.ParsePrefix(addr)
	if err != nil || !pfx.Addr().Is4() {
		return out, svc.Bad("invalid_address", "Bitte die Adresse mit Präfix angeben, z. B. 192.168.1.20/24.")
	}
	if pfx.Bits() < 8 || pfx.Bits() > 30 {
		return out, svc.Bad("invalid_address", "Das Präfix muss zwischen /8 und /30 liegen (üblich ist /24).")
	}
	ip := pfx.Addr()
	if ip.IsLoopback() || ip.IsMulticast() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return out, svc.Bad("invalid_address", "Diese Adresse kann das Gerät nicht verwenden.")
	}
	network, bcast := pfx.Masked().Addr(), broadcast(pfx)
	if ip == network || ip == bcast {
		return out, svc.Bad("invalid_address", "Das ist die Netz- oder Broadcast-Adresse – bitte eine Adresse dazwischen wählen.")
	}
	if in.LocalOnly {
		out.LocalOnly = true
		out.Address = pfx.String()
		return out, nil
	}
	gw, err := netip.ParseAddr(strings.TrimSpace(in.Gateway))
	if err != nil || !gw.Is4() {
		return out, svc.Bad("invalid_gateway", "Bitte das Gateway (meist der Router, z. B. 192.168.1.1) angeben.")
	}
	if !pfx.Masked().Contains(gw) || gw == network || gw == bcast {
		return out, svc.Bad("invalid_gateway", "Das Gateway muss im selben Netz wie die Adresse liegen.")
	}
	if gw == ip {
		return out, svc.Bad("invalid_gateway", "Gateway und Adresse dürfen nicht gleich sein.")
	}
	var dns []string
	for _, d := range in.DNS {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		a, err := netip.ParseAddr(d)
		if err != nil || a.Zone() != "" || a.IsUnspecified() || a.IsMulticast() {
			return out, svc.Bad("invalid_dns", fmt.Sprintf("„%s“ ist keine gültige DNS-Server-Adresse.", trimForMsg(d)))
		}
		if !slices.Contains(dns, a.String()) {
			dns = append(dns, a.String())
		}
	}
	if len(dns) > 3 {
		return out, svc.Bad("invalid_dns", "Höchstens drei DNS-Server angeben.")
	}
	if len(dns) == 0 {
		dns = []string{gw.String()} // der Router beantwortet DNS fast immer
	}
	out.Address, out.Gateway, out.DNS = netip.PrefixFrom(ip, pfx.Bits()).String(), gw.String(), dns
	return out, nil
}

func trimForMsg(s string) string {
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}

func broadcast(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	host := uint32(1)<<(32-p.Bits()) - 1
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	v |= host
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// ---- Umstellen ----

// Apply prüft die Eingabe und startet die Umstellung. Die alte Einstellung
// kommt zurück, wenn niemand innerhalb der Frist bestätigt.
func (n *Network) Apply(ctx context.Context, actor plans.Actor, in NetInput, additional ...NetInput) (NetApplied, error) {
	if !actor.Admin {
		return NetApplied{}, svc.Forbidden("forbidden", "Nur Administratoren dürfen das Netzwerk ändern.")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, ok := n.marker(); ok {
		return NetApplied{}, svc.Conflict("network_pending", "Eine Umstellung läuft bereits – bitte erst bestätigen oder abwarten.")
	}
	cur, err := os.ReadFile(n.etc("network/interfaces"))
	if errors.Is(err, os.ErrNotExist) {
		return NetApplied{}, svc.Conflict("network_unsupported", "Das Netzwerk dieses Geräts wird nicht über /etc/network/interfaces verwaltet – hier nicht änderbar.")
	} else if err != nil {
		return NetApplied{}, fmt.Errorf("network/interfaces lesen: %w", err)
	}
	next, changes, err := n.planChanges(string(cur), append([]NetInput{in}, additional...))
	if err != nil {
		return NetApplied{}, err
	}
	in = changes[0]

	tok := make([]byte, 24)
	if _, err := rand.Read(tok); err != nil {
		return NetApplied{}, err
	}
	token := hex.EncodeToString(tok)
	sum := sha256.Sum256([]byte(token))
	now := n.now()

	if err := os.MkdirAll(n.dir(""), 0o700); err != nil {
		return NetApplied{}, err
	}
	for _, f := range []string{"result", "interfaces.bak", "resolv.bak", "resolv.new"} {
		_ = os.Remove(n.dir(f))
	}
	files := map[string]string{"interfaces.new": next, "iface": namesOf(changes, "\n") + "\n"}
	for _, change := range changes {
		if change.Gateway == "" {
			continue
		}
		var b strings.Builder
		b.WriteString("# angelegt von oraOS (Einstellungen → Netzwerk)\n")
		for _, d := range change.DNS {
			b.WriteString("nameserver " + d + "\n")
		}
		files["resolv.new"] = b.String()
	}
	for name, content := range files {
		if err := writeAtomic(n.dir(name), []byte(content), 0o644); err != nil {
			return NetApplied{}, err
		}
	}
	m := netMarker{
		NetPending: NetPending{Changes: changes, Iface: in.Iface, Mode: in.Mode, Address: in.Address, State: netApplying,
			Deadline: now.Add(netStepTimeout).Unix()},
		TokenHash: hex.EncodeToString(sum[:]),
		Since:     now.Unix(),
	}
	if err := n.saveMarker(m); err != nil {
		return NetApplied{}, err
	}
	if err := n.start(ctx, "apply"); err != nil {
		n.clear()
		return NetApplied{}, fmt.Errorf("Umstellung starten: %w", err)
	}
	_ = svc.Audit(ctx, n.S.Store, n.S.log(), actor, "system.network", "started", map[string]any{
		"iface": m.names(), "changes": changes,
	})
	n.guard()
	svc.Publish(n.S.Events, "network", map[string]any{"state": netApplying})
	v, err := n.view(ctx)
	return NetApplied{NetView: v, Token: token}, err
}

// Confirm übernimmt die neue Einstellung endgültig. Der Code ist der Beweis,
// dass die Oberfläche über die neue Adresse erreichbar ist.
func (n *Network) Confirm(ctx context.Context, actor plans.Actor, token string) (NetView, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	m, ok := n.marker()
	if !ok {
		return NetView{}, svc.Conflict("network_not_pending", "Es gibt nichts zu bestätigen – die Frist ist vielleicht schon abgelaufen.")
	}
	sum := sha256.Sum256([]byte(token))
	want, _ := hex.DecodeString(m.TokenHash)
	if len(token) == 0 || subtle.ConstantTimeCompare(sum[:], want) != 1 {
		return NetView{}, svc.Forbidden("invalid_token", "Der Bestätigungscode passt nicht.")
	}
	// Das Ergebnis des Skripts kann schneller da sein als der Wächter.
	if m.State == netApplying {
		if res, at := n.result(); res == "applied" {
			m.Deadline = at.Add(n.window()).Unix()
			m.State = netWaiting
		}
	}
	if m.State != netWaiting {
		return NetView{}, svc.Conflict("network_busy", "Die Umstellung ist noch nicht fertig – bitte einen Moment warten.")
	}
	if n.now().Unix() > m.Deadline {
		return NetView{}, svc.Conflict("network_expired", "Bestätigungsfrist abgelaufen. Die vorherige Einstellung wird wiederhergestellt.")
	}
	// Die Einstellung davor bleibt als interfaces.prev liegen – für den
	// Notfall an der Konsole (siehe „oraos-network reset“).
	_ = os.Rename(n.dir("interfaces.bak"), n.dir("interfaces.prev"))
	n.clear()
	n.setLast(ctx, NetLast{Result: "confirmed", Iface: m.names(), At: n.now().Unix(), Message: "Neue Einstellung bestätigt und übernommen."})
	_ = svc.Audit(ctx, n.S.Store, n.S.log(), actor, "system.network", "confirmed", map[string]any{"iface": m.names(), "address": m.Address})
	svc.Publish(n.S.Events, "network", map[string]any{"result": "confirmed"})
	return n.view(ctx)
}

// Resume nimmt eine unterbrochene Umstellung wieder auf (beim Start von
// orad). ctx begrenzt alle späteren Hintergrundschritte.
func (n *Network) Resume(ctx context.Context) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.base = ctx
	if _, ok := n.marker(); ok {
		n.S.log().Warn("Unbestätigte Netzwerk-Umstellung gefunden – Wächter läuft weiter")
		n.guard()
	}
}

// guard startet den Wächter (falls nicht schon aktiv). n.mu ist gesperrt.
func (n *Network) guard() {
	if n.guarding {
		return
	}
	n.guarding = true
	ctx := n.base
	if ctx == nil {
		ctx = context.Background()
	}
	poll := n.Poll
	if poll <= 0 {
		poll = time.Second
	}
	go func() {
		t := time.NewTicker(poll)
		defer t.Stop()
		for {
			if !n.step(ctx) {
				return
			}
			select {
			case <-ctx.Done():
				n.mu.Lock()
				n.guarding = false
				n.mu.Unlock()
				return
			case <-t.C:
			}
		}
	}()
}

// step prüft einmal den Zustand; false beendet den Wächter.
func (n *Network) step(ctx context.Context) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	m, ok := n.marker()
	if !ok {
		n.guarding = false
		return false
	}
	now := n.now()
	res, at := n.result()
	switch m.State {
	case netApplying:
		switch res {
		case "applied":
			m.State = netWaiting
			m.Deadline = at.Add(n.window()).Unix()
			_ = n.saveMarker(m)
			svc.Publish(n.S.Events, "network", map[string]any{"state": netWaiting})
			return true
		case "restore-failed":
			n.finish(ctx, m, "failed", "Das Zurücksetzen hat nicht geklappt. Bitte am Gerät prüfen (Bildschirm/Tastatur).")
			return false
		case "failed", "restored":
			n.finish(ctx, m, "failed", "Die neue Einstellung ließ sich nicht aktivieren – die alte ist wieder aktiv.")
			return false
		}
		if now.Unix() > m.Deadline {
			n.rollback(ctx, m, "Die Umstellung hat nicht rechtzeitig geantwortet.")
		}
	case netWaiting:
		if now.Unix() > m.Deadline {
			n.rollback(ctx, m, "")
		}
	case netRollback:
		if res == "restored" {
			n.finish(ctx, m, "rolledBack", "Nicht bestätigt – die vorherige Einstellung ist wieder aktiv.")
			return false
		}
		if res == "failed" || now.Unix() > m.Deadline {
			n.finish(ctx, m, "failed", "Das Zurücksetzen hat nicht geklappt. Bitte am Gerät prüfen (Bildschirm/Tastatur).")
			return false
		}
	default:
		n.clear()
		n.guarding = false
		return false
	}
	return true
}

func (n *Network) rollback(ctx context.Context, m netMarker, why string) {
	_ = os.Remove(n.dir("result"))
	m.State = netRollback
	m.Deadline = n.now().Add(netStepTimeout).Unix()
	_ = n.saveMarker(m)
	n.S.log().Warn("Netzwerk-Umstellung nicht bestätigt – setze zurück", "iface", m.Iface, "grund", why)
	if err := n.start(ctx, "rollback"); err != nil {
		n.S.log().Error("Zurücksetzen konnte nicht gestartet werden", "err", err)
	}
	svc.Publish(n.S.Events, "network", map[string]any{"state": netRollback})
}

// finish schließt die Umstellung ab (n.mu ist gesperrt).
func (n *Network) finish(ctx context.Context, m netMarker, result, msg string) {
	n.clear()
	n.guarding = false
	n.setLast(ctx, NetLast{Result: result, Iface: m.names(), At: n.now().Unix(), Message: msg})
	_ = svc.Audit(ctx, n.S.Store, n.S.log(), SystemActor, "system.network", result, map[string]any{"iface": m.names()})
	svc.Publish(n.S.Events, "network", map[string]any{"result": result})
}

func (n *Network) setLast(ctx context.Context, l NetLast) {
	raw, _ := json.Marshal(l)
	if err := n.S.Store.SetSetting(context.WithoutCancel(ctx), keyNetLast, string(raw)); err != nil {
		n.S.log().Warn("Netzwerk-Ergebnis nicht gespeichert", "err", err)
	}
}

func (n *Network) marker() (netMarker, bool) {
	var m netMarker
	b, err := os.ReadFile(n.dir("pending.json"))
	if err != nil || json.Unmarshal(b, &m) != nil || m.Iface == "" {
		return m, false
	}
	return m, true
}

func (n *Network) saveMarker(m netMarker) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return writeAtomic(n.dir("pending.json"), raw, 0o600)
}

// clear entfernt Merker und Arbeitsdateien (die Sicherung inklusive).
func (n *Network) clear() {
	for _, f := range []string{"pending.json", "result", "iface", "interfaces.new", "resolv.new", "interfaces.bak", "resolv.bak", "resolv.bak.missing"} {
		_ = os.Remove(n.dir(f))
	}
}

// result liest Dir/result ("applied|failed|restored <unix>").
func (n *Network) result() (string, time.Time) {
	fs := strings.Fields(readTrim(n.dir("result")))
	if len(fs) == 0 {
		return "", time.Time{}
	}
	at := n.now()
	if len(fs) > 1 {
		if u, err := strconv.ParseInt(fs[1], 10, 64); err == nil {
			at = time.Unix(u, 0)
		}
	}
	return fs[0], at
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// ---- Entwicklungsmodus ----

// SimulateNetwork liefert ein Start, das die Schritte des Skripts nur in
// Dateien nachspielt (Entwicklungsmodus und Tests – ändert nichts am Netz).
func SimulateNetwork(n *Network) func(ctx context.Context, action string) error {
	return func(_ context.Context, action string) error {
		ifaces := n.etc("network/interfaces")
		switch action {
		case "apply":
			old, err := os.ReadFile(ifaces)
			if err != nil {
				return err
			}
			next, err := os.ReadFile(n.dir("interfaces.new"))
			if err != nil {
				return err
			}
			if err := writeAtomic(n.dir("interfaces.bak"), old, 0o644); err != nil {
				return err
			}
			if err := writeAtomic(ifaces, next, 0o644); err != nil {
				return err
			}
			return writeAtomic(n.dir("result"), fmt.Appendf(nil, "applied %d\n", n.now().Unix()), 0o644)
		case "rollback":
			if old, err := os.ReadFile(n.dir("interfaces.bak")); err == nil {
				if err := writeAtomic(ifaces, old, 0o644); err != nil {
					return err
				}
			}
			return writeAtomic(n.dir("result"), fmt.Appendf(nil, "restored %d\n", n.now().Unix()), 0o644)
		}
		return errors.New("unbekannte Aktion")
	}
}

// DevNetwork richtet ein Spielzeug-Netzwerk unter root ein (Entwicklungs-
// modus): zwei Karten mit DHCP. Nichts davon berührt das echte Netz.
func DevNetwork(n *Network, root string) error {
	n.Dir = filepath.Join(root, "state")
	n.EtcRoot = filepath.Join(root, "etc")
	n.SysRoot = filepath.Join(root, "sys")
	// resolv.conf wie hinter einer typischen Fritz!Box: IPv4 und zwei IPv6-Server.
	seed := map[string]string{
		"etc/network/interfaces":             "# Spielzeug-Netzwerk (Entwicklungsmodus)\nsource /etc/network/interfaces.d/*\n\nauto lo\niface lo inet loopback\n\nallow-hotplug enp1s0\niface enp1s0 inet dhcp\n\nallow-hotplug enp2s0\niface enp2s0 inet dhcp\n",
		"etc/resolv.conf":                    "nameserver 192.168.178.1\nnameserver fdec:3921:ca4d:0:de39:6fff:fedf:9b73\nnameserver 2001:db8:343a:f601:de39:6fff:fedf:9b73\n",
		"sys/class/net/enp2s0/address":       "52:54:00:4f:72:62\n",
		"sys/class/net/enp2s0/device/vendor": "0x8086\n",
		"sys/class/net/enp2s0/operstate":     "up\n",
		"sys/class/net/enp1s0/address":       "52:54:00:4f:72:61\n",
		"sys/class/net/enp1s0/operstate":     "up\n",
		"sys/class/net/enp1s0/speed":         "1000\n",
		"sys/class/net/enp1s0/device/vendor": "0x8086\n",
	}
	for rel, content := range seed {
		p := filepath.Join(root, rel)
		if _, err := os.Stat(p); err == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return err
		}
	}
	n.Start = SimulateNetwork(n)
	n.Addrs = func(name string) []string {
		st := parseInterfaces(readTrimRaw(n.etc("network/interfaces")))[name]
		if st.mode == "static" && st.address != "" {
			return []string{st.address}
		}
		if name == "enp2s0" {
			return []string{"192.168.178.51/24"}
		}
		return []string{"192.168.178.50/24", "fdec:3921:ca4d:0:5054:ff:fe4f:7261/64", "2001:db8:343a:f601:5054:ff:fe4f:7261/64"}
	}
	return nil
}

func readTrimRaw(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}
