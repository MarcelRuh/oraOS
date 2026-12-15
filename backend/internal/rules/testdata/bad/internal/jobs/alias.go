// Unzulässig: os/exec unter Alias, Shell als erstes Wort, cgo.
package jobs

// #include <stdlib.h>
import "C"

import run "os/exec"

func job() *run.Cmd { return run.Command("bash -c true") }
