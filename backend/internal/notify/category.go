package notify

import "slices"

// Themen, nach denen ein Benachrichtigungsweg filtern kann. Die Zuordnung
// geschieht hier und nicht in der Oberfläche.
const (
	Backups = "backup"
	Storage = "storage"
	Apps    = "apps"
	Updates = "update"
	System  = "system"
)

// Categories nennt alle Themen in der Reihenfolge der Oberfläche.
func Categories() []string { return []string{Backups, Storage, Apps, Updates, System} }

// Category ordnet die Quelle einer Meldung einem Thema zu. Eine unbekannte
// Quelle zählt als System, damit keine Meldung ohne Thema bleibt.
func Category(source string) string {
	switch source {
	case Backups, Storage, Apps, Updates:
		return source
	case "zfs":
		return Storage
	}
	return System
}

// effective liefert die wirksamen Themen. Fehlt der Filter oder enthält er
// nichts Bekanntes, gelten alle: Lieber eine Meldung zu viel als eine verloren.
func effective(stored []string) []string {
	out := []string{}
	for _, c := range Categories() {
		if slices.Contains(stored, c) {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return Categories()
	}
	return out
}

// chosen prüft die Auswahl. nil = bisherigen Filter behalten; alle Themen
// werden als „kein Filter“ gespeichert, damit spätere Themen dazugehören.
func chosen(in, old []string) ([]string, error) {
	if in == nil {
		return old, nil
	}
	if len(in) == 0 {
		return nil, bad("invalid_categories", "Bitte mindestens ein Thema auswählen.")
	}
	for i, c := range in {
		if !slices.Contains(Categories(), c) || slices.Contains(in[:i], c) {
			return nil, bad("invalid_categories", "Bitte gültige Themen auswählen.")
		}
	}
	if len(in) == len(Categories()) {
		return nil, nil
	}
	return effective(in), nil
}
