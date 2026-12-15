// Unzulässig: os/exec außerhalb von sysexec.
package disks

import "os/exec"

func lsblk() ([]byte, error) { return exec.Command("/usr/bin/lsblk", "-J").Output() }
