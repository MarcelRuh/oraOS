// Unzulässig – auch in sysexec: Shell-Aufruf.
package sysexec

import "os/exec"

func viaShell(cmd string) *exec.Cmd { return exec.Command("/bin/sh", "-c", cmd) }
