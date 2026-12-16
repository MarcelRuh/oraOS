//go:build integration || linux

// Unzulässig: Der Tag macht die Datei nicht von integration abhängig.
package itest

import "os/exec"

func zfsList() ([]byte, error) { return exec.Command("/usr/sbin/zfs", "list").Output() }
