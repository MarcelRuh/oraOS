//go:build integration

// Zulässig: VM-Integrationstest mit Build-Tag darf Werkzeuge als Gegenprobe starten.
package itest

import "os/exec"

func zpoolList() ([]byte, error) { return exec.Command("/usr/sbin/zpool", "list").Output() }
