package sysexec

import (
	"fmt"
	"regexp"
	"time"
)

// Nur zufällige Kennungen von oraOS, keine Namen oder Unit-Muster vom Client.
var vmID = regexp.MustCompile("^[0-9a-f]{16}$")
var vmUnit = regexp.MustCompile("^oraos-vm@[0-9a-f]{16}[.]service$")

func VMUnit(id string) (string, error) {
	if !vmID.MatchString(id) {
		return "", fmt.Errorf("ungültige VM-Kennung")
	}
	return "oraos-vm@" + id + ".service", nil
}

// VMStatus fragt alle Instanzen in einem Aufruf ab. Die InvocationID
// unterscheidet zwei unmittelbar aufeinanderfolgende Starts derselben VM.
func VMStatus(ids ...string) (Cmd, error) {
	if len(ids) == 0 {
		return Cmd{}, fmt.Errorf("VM-Kennung fehlt")
	}
	args := []string{"show", "--property=Id,LoadState,ActiveState,InvocationID"}
	for _, id := range ids {
		u, err := VMUnit(id)
		if err != nil {
			return Cmd{}, err
		}
		args = append(args, u)
	}
	return newCmd(Systemctl, 10*time.Second, args...)
}

func VMCommand(id, action string) (Cmd, error) {
	u, err := VMUnit(id)
	if err != nil {
		return Cmd{}, err
	}
	if action != "start" && action != "stop" {
		return Cmd{}, fmt.Errorf("ungültige VM-Aktion")
	}
	return newCmd(Systemctl, 30*time.Second, action, u)
}

// VMReload lässt systemd geänderte Geräterechte einer VM-Instanz einlesen.
// Laufende Dienste bleiben davon unberührt.
func VMReload() (Cmd, error) {
	return newCmd(Systemctl, 30*time.Second, "daemon-reload")
}
