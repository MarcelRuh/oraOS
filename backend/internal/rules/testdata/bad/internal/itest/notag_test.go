// Unzulässig: Testdatei ohne Build-Tag integration.
package itest

import "os/exec"

func zpoolStatus() ([]byte, error) { return exec.Command("/usr/sbin/zpool", "status").Output() }
