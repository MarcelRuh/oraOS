package lxc

import (
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"

	"oraos/internal/svc"
)

const lanPrefix = "lan:"

type LAN struct {
	Network string `json:"network"`
	Host    string `json:"host"`
	Prefix  int    `json:"prefix"`
	Gateway string `json:"gateway,omitempty"`
}

type lanInfo struct {
	choices  []LAN
	reserved map[string]bool
}

var interfaceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)

func lanPort(i net.Interface) bool {
	if i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 ||
		i.Flags&(net.FlagUp|net.FlagRunning|net.FlagBroadcast) != net.FlagUp|net.FlagRunning|net.FlagBroadcast ||
		!interfaceName.MatchString(i.Name) || i.Name == bridge {
		return false
	}
	for _, prefix := range []string{"veth", "docker", "br-", "incusbr", "lxcbr", "virbr", "lxdbr", "tap"} {
		if strings.HasPrefix(i.Name, prefix) {
			return false
		}
	}
	return true
}

// Auch weitere Adressen des Hosts und Gateways anderer Routen dürfen
// durch die spezifischere /32-Route des Containers nicht verdeckt werden.
func hostLANs() lanInfo {
	info := lanInfo{choices: []LAN{}, reserved: map[string]bool{}}
	routes, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return info
	}
	gw := info.gateways(string(routes))
	ifs, err := net.Interfaces()
	if err != nil {
		return info
	}
	for _, i := range ifs {
		addrs, err := i.Addrs()
		if err != nil {
			return lanInfo{choices: []LAN{}}
		}
		shown := false
		for _, addr := range addrs {
			p, err := netip.ParsePrefix(addr.String())
			if err != nil || !p.Addr().Is4() {
				continue
			}
			info.reserved[p.Addr().String()] = true
			if shown || !lanPort(i) || !p.Addr().IsGlobalUnicast() || p.Bits() < 1 || p.Bits() > 30 || p.Overlaps(subnet) {
				continue
			}
			info.choices = append(info.choices, LAN{lanPrefix + i.Name, p.Addr().String(), p.Bits(), gw[i.Name]})
			shown = true
		}
	}
	return info
}

func (l lanInfo) gateways(routes string) map[string]string {
	gateways := map[string]string{}
	for line := range strings.SplitSeq(routes, "\n") {
		f := strings.Fields(line)
		if len(f) < 8 {
			continue
		}
		v, err := strconv.ParseUint(f[2], 16, 32)
		if err != nil || v == 0 {
			continue
		}
		var b [4]byte
		binary.NativeEndian.PutUint32(b[:], uint32(v))
		ip := netip.AddrFrom4(b).String()
		l.reserved[ip] = true
		if f[1] == "00000000" && f[7] == "00000000" && gateways[f[0]] == "" {
			gateways[f[0]] = ip
		}
	}
	return gateways
}

func (l lanInfo) validate(network, ip, except string, all []instance) error {
	for _, lan := range l.choices {
		if lan.Network != network {
			continue
		}
		addr, err := netip.ParseAddr(ip)
		host, _ := netip.ParseAddr(lan.Host)
		prefix := netip.PrefixFrom(host, lan.Prefix).Masked()
		if err != nil || !addr.Is4() || !prefix.Contains(addr) || addr == prefix.Addr() || !prefix.Contains(addr.Next()) {
			return svc.Bad("ip", "Wähle eine freie IPv4-Adresse im Heimnetz ohne Netz- oder Broadcast-Adresse.")
		}
		if ip == lan.Host || ip == lan.Gateway || l.reserved[ip] {
			return svc.Bad("ip", "Diese Adresse nutzt bereits der Host oder ein Router.")
		}
		return checkDuplicate(ip, except, all)
	}
	return svc.Bad("network", "Das gewählte Heimnetz ist nicht verfügbar. Aktualisiere die Übersicht.")
}

func validateIP(network, ip, except string, all []instance) error {
	if strings.HasPrefix(network, lanPrefix) {
		return hostLANs().validate(network, ip, except, all)
	}
	if network != "nat" || ip == "" {
		return nil
	}
	a, err := netip.ParseAddr(ip)
	if err != nil || !subnet.Contains(a) || a.As4()[3] < 2 || a.As4()[3] > 254 {
		return svc.Bad("ip", "Die Adresse muss zwischen 10.77.70.2 und 10.77.70.254 liegen.")
	}
	if hostLANs().reserved[ip] {
		return svc.Bad("ip", "Diese Adresse nutzt bereits der Host oder ein Router.")
	}
	return checkDuplicate(ip, except, all)
}

// Die Anzeige enthält nur eine Adresse. Für die Vergabe zählen auch die
// private Karte eines LAN-Gasts, weitere Adressen und gestoppte Gäste.
func checkDuplicate(ip, except string, all []instance) error {
	if ip == "" {
		return nil
	}
	for _, x := range all {
		if except != "" && x.Name == except {
			continue
		}
		for _, dev := range x.Devices {
			if dev["ipv4.address"] == ip {
				return svc.Conflict("ip", "Diese Adresse nutzt bereits ein anderer Container.")
			}
		}
		for _, nic := range x.State.Network {
			for _, a := range nic.Addresses {
				if a.Family == "inet" && a.Address == ip {
					return svc.Conflict("ip", "Diese Adresse nutzt bereits ein anderer Container.")
				}
			}
		}
	}
	return nil
}

// eth0 bleibt für DHCP und DNS privat. Die vom Host gesetzte Adresse
// auf lan0 bleibt so beim DHCP-Start der Vorlagen erhalten.
func (q Request) lanDevice() fields {
	return fields{"type": "nic", "name": "lan0", "nictype": "routed",
		"parent": strings.TrimPrefix(q.Network, lanPrefix), "ipv4.address": q.IP,
		"host_name": "vethor" + token()[:9]}
}
