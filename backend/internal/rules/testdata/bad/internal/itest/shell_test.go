//go:build integration

// Unzulässig: Das Shell-Verbot gilt auch für Integrationstests.
package itest

import "os/exec"

func viaShell() error { return exec.Command("/bin/sh", "-c", "true").Run() }
