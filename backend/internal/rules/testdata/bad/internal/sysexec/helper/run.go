// Unzulässig: Unterpaket von sysexec – die Ausnahme gilt nur für den
// Paketordner selbst.
package helper

import "os/exec"

func run() error { return exec.Command("/usr/sbin/zpool", "list").Run() }
