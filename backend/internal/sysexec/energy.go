package sysexec

import (
	"regexp"
	"time"
)

var energyNIC = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,14}$")

func WakeOnLAN(name string, on bool) (Cmd, error) {
	if !energyNIC.MatchString(name) || name == "lo" {
		return Cmd{}, invalid("Ungültige Netzwerkkarte")
	}
	mode := "d"
	if on {
		mode = "g"
	}
	return newCmd(Ethtool, 10*time.Second, "-s", name, "wol", mode)
}

func Standby(disk string, minutes int) (Cmd, error) {
	if _, err := ParseByID(disk); err != nil {
		return Cmd{}, err
	}
	// Bis 240 zählt ATA in fünf Sekunden, danach in halben Stunden.
	value, ok := map[int]string{0: "0", 10: "120", 20: "240", 30: "241", 60: "242"}[minutes]
	if !ok {
		return Cmd{}, invalid("Ungültige Wartezeit")
	}
	return newCmd(Hdparm, 10*time.Second, "-S", value, disk)
}
