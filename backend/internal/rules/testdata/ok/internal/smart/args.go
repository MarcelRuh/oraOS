// Zulässig: "-c" allein ist kein Shell-Aufruf (smartctl -c = Fähigkeiten),
// und das Wort sh in einem Kommentar zählt nicht.
package smart

import "os"

var capsArgs = []string{"-c", "--json"}

func shellFreeText() string { return "shell-frei" }

func pid() int { return os.Getpid() }
