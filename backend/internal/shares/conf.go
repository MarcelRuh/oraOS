package shares

import "strings"

// datasetMark leitet in jedem Abschnitt die Zeile mit dem Dataset ein. Samba
// überliest sie; confMounts findet darüber den Pfad wieder.
const datasetMark = "   # Ordner: "

// confShare ist eine Freigabe, wie sie in der erzeugten Datei steht – nur das,
// was über den Zugriff entscheidet.
type confShare struct {
	name, dataset, path string
	// readers ist nil, wenn „valid users“ fehlt: Dann lässt Samba jeden
	// hinein (Gastzugang, vor v0.32.1 auch „Alle“).
	readers, writers map[string]bool
}

// parseConf liest die selbst erzeugte Datei (Schlüssel: Name kleingeschrieben,
// Samba unterscheidet nicht).
func parseConf(conf []byte) map[string]confShare {
	out := map[string]confShare{}
	var cur *confShare
	flush := func() {
		if cur != nil {
			out[strings.ToLower(cur.name)] = *cur
		}
	}
	for _, line := range strings.Split(string(conf), "\n") {
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			flush()
			cur = &confShare{name: line[1 : len(line)-1]}
			continue
		}
		if cur == nil {
			continue
		}
		if ds, ok := strings.CutPrefix(line, datasetMark); ok {
			cur.dataset = ds
			continue
		}
		key, val, ok := strings.Cut(strings.TrimSpace(line), " = ")
		if !ok {
			continue
		}
		switch key {
		case "path":
			cur.path = val
		case "valid users":
			cur.readers = set(strings.Fields(val))
		case "write list":
			cur.writers = set(strings.Fields(val))
		}
	}
	flush()
	return out
}

// confMounts liefert die Ordner aus der erzeugten Datei (Dataset → Pfad).
func confMounts(conf []byte) map[string]string {
	out := map[string]string{}
	for _, sh := range parseConf(conf) {
		if sh.dataset != "" && sh.path != "" {
			out[sh.dataset] = sh.path
		}
	}
	return out
}

// shrunk nennt die Freigaben, auf die nach dem Wechsel von before zu after
// jemand weniger darf: entfernt, umbenannt, anderer Ordner, Gastzugang weg
// oder jemand aus einer der Listen gefallen.
func shrunk(before, after []byte) []string {
	var out []string
	now := parseConf(after)
	for key, o := range parseConf(before) {
		n, ok := now[key]
		lost := !ok || n.path != o.path ||
			n.readers != nil && (o.readers == nil || !subset(o.readers, n.readers)) ||
			!subset(o.writers, n.writers)
		if lost {
			out = append(out, o.name)
		}
	}
	return out
}

func subset(a, b map[string]bool) bool {
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}
