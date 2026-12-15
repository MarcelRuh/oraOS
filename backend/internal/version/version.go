// Package version enthält die Build-Informationen von orad.
//
// Die Werte werden beim Bauen per -ldflags gesetzt (siehe Makefile), z. B.:
//
//	go build -ldflags "-X oraos/internal/version.Version=0.1.0"
package version

import "runtime"

// Diese Variablen werden vom Build-System überschrieben.
var (
	Version   = "0.0.0-dev"
	Commit    = "unknown"
	BuildDate = "unknown"
)

// Info fasst die Build-Informationen für API und Log zusammen.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"buildDate"`
	GoVersion string `json:"goVersion"`
}

// Get liefert die aktuellen Build-Informationen.
func Get() Info {
	return Info{
		Version:   Version,
		Commit:    Commit,
		BuildDate: BuildDate,
		GoVersion: runtime.Version(),
	}
}
