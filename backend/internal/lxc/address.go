package lxc

import (
	"context"
	"errors"
	"net/netip"
	"strings"

	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Start und Wiederherstellung verwenden die gespeicherte Konfiguration,
// nie eine vom Aufrufer mitgeschickte Ersatzadresse.
func (s *Service) checkStoredIP(ctx context.Context, saved, current instance, all []instance, rollback bool) error {
	v := saved.view()
	if rollback && strings.HasPrefix(v.Network, lanPrefix) {
		// Nach einem Karten- oder Subnetzwechsel bleibt die Rückkehr zum
		// gestoppten Stand möglich. Erst nach Korrektur lässt er sich starten.
		if err := checkDuplicate(v.IP, current.Name, all); err != nil {
			return err
		}
		info := hostLANs()
		addr, err := netip.ParseAddr(v.IP)
		if err != nil || !addr.Is4() {
			return svc.Bad("ip", "Die gespeicherte Heimnetzadresse ist ungültig.")
		}
		for _, lan := range info.choices {
			host, _ := netip.ParseAddr(lan.Host)
			if lan.Network == v.Network && netip.PrefixFrom(host, lan.Prefix).Contains(addr) {
				if err := info.validate(v.Network, v.IP, current.Name, nil); err != nil {
					return err
				}
				return s.checkUse(ctx, v.Network, v.IP, current)
			}
		}
		return nil
	}
	if err := validateIP(v.Network, v.IP, current.Name, all); err != nil {
		return err
	}
	return s.checkUse(ctx, v.Network, v.IP, current)
}

// Aufrufer haben das Netz und den Adressbereich bereits geprüft. Die
// Prüfung läuft unter derselben Sperre wie der folgende Incus-Auftrag.
func (s *Service) checkUse(ctx context.Context, network, ip string, current instance) error {
	if ip == "" {
		return nil
	}
	if network == "nat" {
		mac := current.Devices["eth0"]["hwaddr"]
		if mac == "" {
			mac = current.Config["volatile.eth0.hwaddr"]
		}
		// Incus trennt auch auf der gemeinsam genutzten Brücke die
		// Reservierungen des oraos-Projekts vom Standardprojekt.
		path := "/networks/" + bridge + "/leases"
		for _, url := range []string{scoped(path), path} {
			var leases []struct{ Address, Hwaddr string }
			err := s.get(ctx, url, &leases)
			if err != nil || leases == nil {
				return svc.Unavailable("ip_check", "Die Adressen im privaten Netz konnten nicht geprüft werden. Versuche es erneut.", err)
			}
			for _, lease := range leases {
				if lease.Address == ip && (mac == "" || !strings.EqualFold(mac, lease.Hwaddr)) {
					return svc.Conflict("ip", "Diese Adresse ist im privaten Netz bereits vergeben. Wähle eine freie Adresse.")
				}
			}
		}
		return nil
	}
	if iface, ok := strings.CutPrefix(network, lanPrefix); ok {
		return s.checkLANAddress(ctx, iface, ip)
	}
	return nil
}

func (s *Service) checkLANAddress(ctx context.Context, iface, ip string) error {
	cmd, err := sysexec.CheckIPv4(iface, ip)
	if err == nil && s.run != nil {
		var r sysexec.Result
		r, err = s.run.Run(ctx, cmd)
		if err == nil && len(r.Stderr) == 0 && strings.Contains(string(r.Stdout), "Sent 2 probe") {
			return nil
		}
		var exit *sysexec.ExitError
		if errors.As(err, &exit) && exit.Code == 1 && strings.Contains(string(r.Stdout), "Received 1 response") {
			return svc.Conflict("ip", "Diese IP-Adresse ist im Heimnetz bereits belegt. Wähle eine freie Adresse.")
		}
	}
	return svc.Unavailable("ip_check", "Die Adresse im Heimnetz konnte nicht geprüft werden. Prüfe die Netzwerkverbindung und versuche es erneut.", err)
}
