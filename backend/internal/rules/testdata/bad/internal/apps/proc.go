// Unzulässig: Prozessstart über os und syscall (mit Alias) außerhalb von sysexec.
package apps

import (
	"os"
	sc "syscall"
)

func start() {
	_, _ = os.StartProcess("/usr/bin/docker", []string{"docker", "ps"}, &os.ProcAttr{})
	_ = sc.Exec("/usr/bin/docker", []string{"docker"}, nil)
}
