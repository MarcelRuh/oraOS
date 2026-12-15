// Zulässig: sysexec darf os/exec nutzen, solange keine Shell im Spiel ist.
package sysexec

import (
	"context"
	"os/exec"
)

func zpoolStatus(ctx context.Context) ([]byte, error) {
	return exec.CommandContext(ctx, "/usr/sbin/zpool", "status", "-j").Output()
}
