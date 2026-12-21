package apps

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Ports, die oraOS selbst braucht (SSH, Samba, rpcbind, mDNS). Die Ports der
// Weboberfläche kommen über Reserved/SetReserved, weil sie sich ändern lassen
// (z. B. damit ein Reverse-Proxy 80/443 übernehmen kann).
var systemPorts = []PortUse{
	{22, "tcp"}, {111, "tcp"}, {111, "udp"},
	{139, "tcp"}, {445, "tcp"}, {137, "udp"}, {138, "udp"}, {5353, "udp"},
}

// ListeningPorts liest die belegten Ports aus /proc/net.
func ListeningPorts() map[PortUse]bool {
	out := map[PortUse]bool{}
	for _, f := range []struct{ file, proto, state string }{
		{"/proc/net/tcp", "tcp", "0A"}, {"/proc/net/tcp6", "tcp", "0A"},
		{"/proc/net/udp", "udp", "07"}, {"/proc/net/udp6", "udp", "07"},
	} {
		readProcNet(f.file, f.proto, f.state, out)
	}
	return out
}

func readProcNet(file, proto, state string, out map[PortUse]bool) {
	fh, err := os.Open(file)
	if err != nil {
		return
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	sc.Scan() // Kopfzeile
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 || f[3] != state {
			continue
		}
		_, port, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		if p, err := strconv.ParseUint(port, 16, 16); err == nil && p > 0 {
			out[PortUse{int(p), proto}] = true
		}
	}
}

// portPlan ordnet den Ports einer App Host-Ports zu.
type portPlan struct {
	used map[PortUse]string // belegt → von wem
}

// usedPorts sammelt alle belegten Ports (System, andere Apps, Rechner).
// Die App selbst (self) zählt nicht mit.
func (s *Service) usedPorts(ctx context.Context, self string) (*portPlan, error) {
	pp := &portPlan{used: map[PortUse]string{}}
	for _, p := range systemPorts {
		pp.used[p] = "oraOS"
	}
	for _, p := range s.reservedPorts() {
		pp.used[p] = "oraOS"
	}
	listening := map[PortUse]bool{}
	if s.Listening != nil {
		listening = s.Listening()
	}
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	own := map[PortUse]bool{}
	for _, a := range all {
		for name, port := range a.Ports {
			pu := PortUse{port, protoOf(name)}
			if a.ID == self {
				own[pu] = true
				continue
			}
			pp.used[pu] = a.Name
		}
	}
	for p := range listening {
		if _, ok := pp.used[p]; !ok && !own[p] {
			pp.used[p] = "ein anderes Programm"
		}
	}
	return pp, nil
}

// SetReserved ersetzt die Ports, die orad selbst nutzt (nach einem Wechsel
// der Ports der Weboberfläche).
func (s *Service) SetReserved(ports []PortUse) {
	s.resMu.Lock()
	defer s.resMu.Unlock()
	s.reserved = append([]PortUse(nil), ports...)
	s.resSet = true
}

func (s *Service) reservedPorts() []PortUse {
	s.resMu.RLock()
	defer s.resMu.RUnlock()
	if s.resSet {
		return s.reserved
	}
	return s.Reserved
}

// PortOwner nennt die installierte App, die den TCP-Port auf dem Rechner
// belegt ("" = keine). Für den Wechsel der Ports der Weboberfläche.
func (s *Service) PortOwner(ctx context.Context, port int) string {
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return ""
	}
	for _, a := range all {
		for name, p := range a.Ports {
			if p == port && protoOf(name) == "tcp" {
				return a.Name
			}
		}
	}
	return ""
}

// Ports werden in der Datenbank als name → Port gespeichert. Der Name trägt
// bei UDP die Endung "/udp", damit die Belegung stimmt.
func protoOf(name string) string {
	if strings.HasSuffix(name, "/udp") {
		return "udp"
	}
	return "tcp"
}

func portKey(p PortSpec) string {
	if p.Protocol == "udp" {
		return p.Name + "/udp"
	}
	return p.Name
}

// PortName liefert den Namen ohne Protokoll-Endung.
func PortName(key string) string { return strings.TrimSuffix(key, "/udp") }

func (pp *portPlan) free(p PortUse) bool {
	_, taken := pp.used[p]
	return !taken
}

// suggest sucht ab start den nächsten freien Port.
func (pp *portPlan) suggest(start int, proto string) int {
	for p := start; p <= 65535; p++ {
		if p >= 1024 || p == start {
			if pp.free(PortUse{p, proto}) {
				return p
			}
		}
	}
	for p := 1024; p < start; p++ {
		if pp.free(PortUse{p, proto}) {
			return p
		}
	}
	return 0
}

func (pp *portPlan) take(p PortUse, who string) { pp.used[p] = who }

// assign verteilt die Ports. wanted sind Wünsche (Name → Port).
func (pp *portPlan) assign(m *Manifest, wanted map[string]int) (map[string]int, error) {
	out := map[string]int{}
	for name := range wanted {
		found := false
		for _, p := range m.Ports {
			if p.Name == name {
				found = true
			}
		}
		if !found {
			return nil, &InputError{Msg: fmt.Sprintf("Die App hat keinen Port „%s“.", safeName(name))}
		}
	}
	for _, p := range m.Ports {
		want, asked := wanted[p.Name]
		if p.Fixed {
			if asked && want != p.Default {
				return nil, &InputError{Msg: fmt.Sprintf("Der Port „%s“ lässt sich bei dieser App nicht ändern.", p.Name)}
			}
			want, asked = p.Default, true
		}
		if asked {
			if !validPort(want) {
				return nil, &InputError{Msg: "Ports müssen zwischen 1 und 65535 liegen."}
			}
			pu := PortUse{want, p.Protocol}
			if who, taken := pp.used[pu]; taken {
				msg := fmt.Sprintf("Port %d ist schon belegt (%s).", want, who)
				if !p.Fixed {
					if alt := pp.suggest(want+1, p.Protocol); alt > 0 {
						msg += fmt.Sprintf(" Frei wäre z. B. %d.", alt)
					}
				} else {
					msg += " Diese App braucht genau diesen Port."
				}
				return nil, &ConflictError{Msg: msg}
			}
			pp.take(pu, m.Name)
			out[portKey(p)] = want
			continue
		}
		got := pp.suggest(p.Default, p.Protocol)
		if got == 0 {
			return nil, &ConflictError{Msg: "Es ist kein Port mehr frei."}
		}
		pp.take(PortUse{got, p.Protocol}, m.Name)
		out[portKey(p)] = got
	}
	return out, nil
}

// extraPrefix kennzeichnet zusätzliche Ports, die im Formular zu einer App
// aus dem Katalog hinzugefügt wurden („extra-8080“, „extra-53/udp“).
const extraPrefix = "extra-"

// extraKey ist der Schlüssel eines zusätzlichen Ports.
func extraKey(port int, proto string) string {
	k := extraPrefix + strconv.Itoa(port)
	if proto == "udp" {
		k += "/udp"
	}
	return k
}

// extraPorts liefert die zusätzlichen Ports einer App.
func extraPorts(ports map[string]int) map[string]int {
	out := map[string]int{}
	for k, v := range ports {
		if strings.HasPrefix(k, extraPrefix) {
			out[k] = v
		}
	}
	return out
}

// assignAll verteilt die Ports aus dem Katalog und behält die zusätzlichen.
func (pp *portPlan) assignAll(m *Manifest, wanted, extra map[string]int) (map[string]int, error) {
	for _, k := range sortedKeys(extra) {
		port := extra[k]
		if !validPort(port) {
			return nil, &InputError{Msg: "Ports müssen zwischen 1 und 65535 liegen."}
		}
		pu := PortUse{port, protoOf(k)}
		if who, taken := pp.used[pu]; taken {
			return nil, &ConflictError{Msg: fmt.Sprintf("Port %d ist schon belegt (%s).", port, who)}
		}
		pp.take(pu, m.Name)
	}
	out, err := pp.assign(m, wanted)
	if err != nil {
		return nil, err
	}
	for k, v := range extra {
		out[k] = v
	}
	return out, nil
}

// InputError ist eine ungültige Eingabe (HTTP 400).
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// ConflictError ist ein Konflikt (HTTP 409).
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }
