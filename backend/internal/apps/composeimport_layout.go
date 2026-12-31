package apps

import (
	"path"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	projectLayout = "project"
	packageLayout = "package"
)

// packageMount liefert bereits geprüfte, relative Paketpfade. Für ein normales
// Projekt nur eindeutige Entsprechungen innerhalb des gewählten Ordners prüfen.
// Kein rekursives Suchen nach gleichnamigen Dateien oder fremden Hostpfaden.
func projectSources(packaged, folderName string) []string {
	if rel, ok := strings.CutPrefix(packaged, "data/"); ok {
		return []string{rel}
	}
	if mirror, ok := strings.CutPrefix(packaged, "binds/"); ok {
		options := []string{mirror}
		if _, rel, found := strings.Cut("/"+mirror, "/"+folderName+"/"); found && rel != "" {
			options = append(options, rel)
		}
		return options
	}
	// Benannte Volumes brauchen in beiden Formaten ihre mitgelieferte Kopie.
	return []string{packaged}
}

func (p *composePackage) hasSource(rel string, directory bool) bool {
	f, err := p.sourceFile(rel, unix.O_PATH)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	return err == nil && (fi.IsDir() || !directory && fi.Mode().IsRegular())
}

// Ein Layout muss für das ganze Projekt passen. Nie einzelne fehlende
// Paketordner still aus einem danebenliegenden zweiten Datenbestand ergänzen.
func (p *composePackage) detectLayout(folderName string) error {
	project := slices.Clone(p.Mounts)
	completePackage, completeProject := true, true
	var ambiguous string
	origins := map[string]string{}
	for i, m := range p.Mounts {
		inPackage := p.hasSource(m.Source, m.directory)
		completePackage = completePackage && inPackage
		options := projectSources(m.Source, folderName)
		var match string
		for _, rel := range options {
			found := inPackage
			if rel != m.Source {
				found = p.hasSource(rel, m.directory)
			}
			if !found {
				continue
			}
			if match != "" {
				ambiguous = m.Target
			}
			match = rel
		}
		if match == "" {
			completeProject = false
			if !inPackage {
				paths := strings.Join(options, "“, „")
				if options[0] != m.Source {
					paths += "“ oder „" + m.Source
				}
				return invalidPackage("Daten fehlen oder sind nicht sicher lesbar. Bitte „" + paths + "“ im Importordner prüfen.")
			}
			continue
		}
		// Unterschiedliche absolute Wurzeln dürfen nicht durch Kürzen auf
		// denselben Unterordner abgebildet werden.
		if strings.HasPrefix(m.Source, "binds/") {
			if prev, exists := origins[match]; exists && prev != m.Source {
				ambiguous = m.Target
			}
			origins[match] = m.Source
		}
		project[i].Source = match
	}
	if completeProject && completePackage && !slices.Equal(project, p.Mounts) {
		return invalidPackage("Die Datenzuordnung ist mehrdeutig. Bitte Projekt und Exportpaket in getrennte Ordner legen.")
	}
	// Ohne Bind-Mounts gibt es keinen Hinweis auf ein Datenpaket.
	// Dann nur tatsächlich referenzierte Volumes mitnehmen.
	if completePackage && !completeProject {
		p.Layout = packageLayout
		return nil
	}
	if !completeProject {
		return invalidPackage("Die Struktur ist uneinheitlich. Bitte einen vollständigen Projektordner oder ein vollständiges Exportpaket wählen.")
	}
	if ambiguous != "" {
		return invalidPackage("Die Quelle für „" + ambiguous + "“ ist mehrdeutig. Bitte eindeutige relative Pfade in der Compose-Datei verwenden.")
	}
	p.Layout = projectLayout
	p.Mounts = project
	return nil
}

// Dieselbe Abbildung für Compose, Kopie und Abschlussprüfung verwenden.
func (p *composePackage) destination(rel string) string {
	if p.Layout == projectLayout {
		return "project/" + rel
	}
	return rel
}

func (p *composePackage) copyRoots() []string {
	if p.Layout != projectLayout {
		return []string{"data", "volumes", "binds"}
	}
	// Nur deklarierte Pfade kopieren, auch bei mehreren Diensten und
	// ineinander verschachtelten Einbindungen jeden Teilbaum genau einmal.
	roots := map[string]bool{}
	for _, m := range p.Mounts {
		roots[m.Source] = true
	}
	for rel := range roots {
		for parent := path.Dir(rel); parent != "."; parent = path.Dir(parent) {
			if roots[parent] {
				delete(roots, rel)
				break
			}
		}
	}
	return sortedKeys(roots)
}
