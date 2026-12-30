package system

import (
	"slices"
	"strings"

	"oraos/internal/svc"
)

func (n *Network) addrs(name string) []string {
	if n.Addrs != nil {
		return n.Addrs(name)
	}
	return kernelAddrs(name)
}

// planChanges prüft zuerst den Endzustand aller Karten. Beim Adresstausch
// werden beide alten Adressen frei, bevor die neuen aktiviert werden.
func (n *Network) planChanges(conf string, requested []NetInput) (string, []NetInput, error) {
	nics := n.nics()
	current := parseInterfaces(conf)
	seen := make(map[string]bool)
	var changes []NetInput
	for _, raw := range requested {
		name := raw.Iface
		if !slices.Contains(nics, name) {
			return "", nil, svc.Bad("invalid_iface", "Diese Netzwerkkarte gibt es nicht.")
		}
		if seen[name] {
			return "", nil, svc.Bad("duplicate_iface", "Jede Netzwerkkarte darf nur einmal vorkommen.")
		}
		seen[name] = true
		st := current[name]
		if st.mode == "other" {
			return "", nil, svc.Conflict("network_manual", "Diese Karte ist von Hand eingerichtet (z. B. als Bridge oder VLAN) – bitte dort ändern.")
		}
		in, err := validateNet(raw)
		if err != nil {
			return "", nil, err
		}
		if st.mode == in.Mode && st.address == in.Address && st.gateway == in.Gateway && slices.Equal(st.dns, in.DNS) && st.localOnly == in.LocalOnly {
			continue
		}
		changes = append(changes, in)
	}
	if len(changes) == 0 {
		return "", nil, svc.Bad("unchanged", "Die Einstellung ist schon so.")
	}
	// Die aktuelle Adresse einer unveränderten DHCP-Karte ist ebenfalls belegt.
	used := make(map[string]bool)
	gateways := make(map[string]bool)
	active, router := defaultRoute(n.S.proc("net/route"))
	changed := func(name string) bool {
		return slices.ContainsFunc(changes, func(in NetInput) bool { return in.Iface == name })
	}
	for _, name := range nics {
		if changed(name) {
			continue
		}
		st := current[name]
		for _, cidr := range append([]string{st.address}, n.addrs(name)...) {
			ip, _, _ := strings.Cut(cidr, "/")
			used[ip] = true
		}
		if st.gateway != "" {
			gateways[st.gateway] = true
		}
	}
	next := conf
	for _, in := range changes {
		if in.Mode == "static" {
			ip, _, _ := strings.Cut(in.Address, "/")
			if used[ip] {
				return "", nil, svc.Bad("duplicate_address", "Diese IP-Adresse ist bereits auf einer anderen Karte vergeben.")
			}
			if in.Gateway != "" {
				if len(gateways) > 0 {
					return "", nil, svc.Bad("duplicate_gateway", "Bitte nur auf einer Karte ein festes Standardgateway einrichten.")
				}
				gateways[in.Gateway] = true
			}
			if ip == router && !changed(active) {
				return "", nil, svc.Bad("invalid_gateway", "Die Adresse des Routers darf keine Karte verwenden.")
			}
			used[ip] = true
		}
		next = rewriteInterfaces(next, in.Iface, in)
	}
	for gateway := range gateways {
		if used[gateway] {
			return "", nil, svc.Bad("invalid_gateway", "Die Adresse des Gateways darf keine Karte verwenden.")
		}
	}
	return next, changes, nil
}

func namesOf(changes []NetInput, sep string) string {
	names := make([]string, len(changes))
	for i, in := range changes {
		names[i] = in.Iface
	}
	return strings.Join(names, sep)
}

func (m netMarker) names() string {
	if len(m.Changes) == 0 {
		return m.Iface // Ältere pending.json
	}
	return namesOf(m.Changes, ", ")
}
