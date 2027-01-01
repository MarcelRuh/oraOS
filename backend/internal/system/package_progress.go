package system

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

const packageProgressFile = "packages-progress.json"

// PackageStep beschreibt nur den aktuellen Schritt. Ein Prozentwert von 0
// ist von einem noch unbekannten Fortschritt zu unterscheiden.
type PackageStep struct {
	Stage     string    `json:"stage"`
	Percent   *int      `json:"percent,omitempty"`
	Package   string    `json:"package,omitempty"`
	Action    string    `json:"action,omitempty"`
	Kernel    string    `json:"kernel,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Der bestätigte Plan und der Abschluss bleiben ausschließlich im Paketstatus.
// Nach einem Neustart von orad kann dieselbe Anzeige weitergelesen werden.
func (u *Updater) packageStep(start *PackageStep) *PackageStep {
	if start == nil || start.StartedAt.IsZero() || u.S.Dev {
		return start
	}
	b, err := os.ReadFile(filepath.Join(u.Dir, packageProgressFile))
	var step PackageStep
	if err != nil || json.Unmarshal(b, &step) != nil ||
		!step.StartedAt.Equal(start.StartedAt) || step.UpdatedAt.IsZero() {
		return start
	}
	switch step.Stage {
	case "refresh", "resolve", "download", "install", "verify", "modules":
	default:
		return start
	}
	if step.Percent != nil && (*step.Percent < 0 || *step.Percent > 100) {
		step.Percent = nil
	}
	return &step
}
