package svc

import "crypto/rand"

// InitialPlanRevision gilt auch für gespeicherte Pläne ohne Revisionsfeld.
const InitialPlanRevision = "0"

// NextPlanRevision wird unter der Schreibsperre des jeweiligen Sicherungsplans
// aufgerufen. Ältere Clients senden keine Revision. Auch ihre Änderungen
// müssen eine neue Kennung erhalten, unabhängig von Uhrzeit und Laufstatus.
func NextPlanRevision(expected, current string) (string, error) {
	if expected != "" && expected != current {
		return "", Conflict("backup_plan_changed", "Der Sicherungsplan wurde inzwischen geändert. Bitte den aktuellen Plan neu laden.")
	}
	return rand.Text(), nil
}
