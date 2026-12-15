// Unzulässig: Punkt-Import und execve-Syscall über x/sys/unix.
package netcfg

import (
	. "syscall"

	"golang.org/x/sys/unix"
)

var _ = Getpid

func raw() { _, _, _ = unix.Syscall(unix.SYS_EXECVE, 0, 0, 0) }
