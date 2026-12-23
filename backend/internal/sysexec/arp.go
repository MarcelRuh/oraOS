package sysexec

import (
	"net/netip"
	"slices"
	"time"
)

// Nur der kurzlebige Prüfdienst benötigt AF_PACKET. Die Einschränkungen
// von orad bleiben erhalten. Auch beim Laden eines gespeicherten Befehls
// sind ausschließlich diese Optionen und zwei geprüfte Werte zulässig.
var arpArgs = []string{
	"--quiet", "--pipe", "--wait", "--collect", "--property=RuntimeMaxSec=5s",
	"--property=NoNewPrivileges=yes", "--property=CapabilityBoundingSet=CAP_NET_RAW",
	"--setenv=LC_ALL=C", "--", "/usr/bin/arping", "-D", "-f", "-c", "2", "-I",
}

func validARPProbe(args []string) bool {
	n := len(arpArgs)
	if len(args) != n+2 || !slices.Equal(args[:n], arpArgs) || args[n] == "lo" || !energyNIC.MatchString(args[n]) {
		return false
	}
	ip, err := netip.ParseAddr(args[n+1])
	return err == nil && ip.Is4() && ip.IsGlobalUnicast()
}

// CheckIPv4 prüft genau eine bereits dem lokalen Netz zugeordnete Adresse.
func CheckIPv4(iface, ip string) (Cmd, error) {
	return newCmd(arpProbe, 9*time.Second, append(slices.Clone(arpArgs), iface, ip)...)
}
