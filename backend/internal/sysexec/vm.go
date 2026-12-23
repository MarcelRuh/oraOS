package sysexec

import (
	"fmt"
	"regexp"
	"strconv"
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

// CPU-Gewichte von VMs und Containern. Beide laufen im selben Bereich
// (system.slice), die Werte sind also untereinander vergleichbar.
const (
	CPUWeightLow    = 25
	CPUWeightNormal = 100
	CPUWeightHigh   = 400
)

var (
	vmQuota  = regexp.MustCompile(`^CPUQuota=([1-9][0-9]{0,5}%)?$`)
	vmWeight = regexp.MustCompile(`^CPUWeight=(25|100|400)$`)
)

// VMLimits setzt CPU-Grenze (Prozent eines Kerns, 0 = keine) und CPU-Gewicht
// einer VM. Wirkt sofort auf eine laufende VM und gilt bis zum Neustart des
// Rechners; danach setzt oraOS die Werte vor dem Start der VM erneut.
func VMLimits(id string, percent, weight int) (Cmd, error) {
	u, err := VMUnit(id)
	if err != nil {
		return Cmd{}, err
	}
	quota := "CPUQuota="
	if percent != 0 {
		quota += strconv.Itoa(percent) + "%"
	}
	w := "CPUWeight=" + strconv.Itoa(weight)
	if !vmQuota.MatchString(quota) || !vmWeight.MatchString(w) {
		return Cmd{}, fmt.Errorf("ungültige CPU-Grenze")
	}
	return newCmd(Systemctl, 30*time.Second, "set-property", "--runtime", u, quota, w)
}

// vmLimits erkennt genau den Aufruf von VMLimits.
func vmLimits(args []string) bool {
	return len(args) == 5 && args[0] == "set-property" && args[1] == "--runtime" && vmUnit.MatchString(args[2]) &&
		vmQuota.MatchString(args[3]) && vmWeight.MatchString(args[4])
}
