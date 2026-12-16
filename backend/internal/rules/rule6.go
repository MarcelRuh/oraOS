// Package rules prüft Sicherheitsregeln, die sich am Quelltext festmachen
// lassen. Die Prüfungen laufen als normale Go-Tests (make test / make lint).
//
// Regel 6 (ARCHITECTURE.md §4): Das Backend führt Systembefehle nur über eine
// Whitelist fester Befehle mit validierten Parametern aus, ohne Shell.
// Daraus folgen zwei getrennte, maschinell prüfbare Bedingungen:
//
//	(a) Paketgrenze: Prozesse starten (os/exec, os.StartProcess,
//	    syscall.Exec/ForkExec/StartProcess, unix.Exec, execve-Syscalls, cgo)
//	    darf ausschließlich der Paketordner internal/sysexec selbst –
//	    Unterpakete (internal/sysexec/xyz) zählen nicht dazu. Einzige
//	    Ausnahme: die VM-Integrationstests (internal/itest/*_test.go mit
//	    Build-Tag integration). Sie prüfen orad von außen mit eigenen
//	    Werkzeugen (zpool, mkfs.ext4 …) und landen nie im orad-Binary.
//	(b) Shell-Verbot: Kein Go-Code – auch nicht internal/sysexec – enthält den
//	    Namen oder Pfad einer Shell als String (z. B. "/bin/sh", "bash"),
//	    auch nicht aus Literalen zusammengesetzt ("ba" + "sh").
//
// Die Prüfung arbeitet auf dem Syntaxbaum (go/parser), nicht mit grep:
// Kommentare lösen keinen Fehlalarm aus, Import-Aliase werden erkannt.
//
// Sie ist ein Sicherheitsnetz, nicht die eigentliche Sperre: Werte, die erst
// zur Laufzeit entstehen, sieht sie nicht. Maßgeblich ist die
// Laufzeit-Whitelist in internal/sysexec (Phase 1): feste Tabelle
// Programm-ID → absoluter Pfad; Run nimmt nur eine Programm-ID an, keinen
// freien Pfad, und ein Test stellt sicher, dass kein Eintrag eine Shell ist.
package rules

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// SysexecDir ist das einzige Paket (relativ zum Backend-Wurzelordner), das
// Prozesse starten darf – genau dieser Ordner, keine Unterpakete.
const SysexecDir = "internal/sysexec"

// RulesDir ist dieses Prüfpaket selbst (genau dieser Ordner). Es enthält
// Shell-Namen zwangsläufig als Daten (Liste und Testfälle) und ist deshalb vom
// Shell-Verbot (b) ausgenommen – die Paketgrenze (a) gilt für es trotzdem.
const RulesDir = "internal/rules"

// ItestDir enthält die VM-Integrationstests. Deren _test.go-Dateien mit
// Build-Tag integration sind von der Paketgrenze (a) ausgenommen: Sie dürfen
// Werkzeuge als unabhängige Gegenprobe starten, werden aber nie in orad
// gebaut. Das Shell-Verbot (b) gilt für sie trotzdem.
const ItestDir = "internal/itest"

// Violation beschreibt einen Verstoß gegen Regel 6.
type Violation struct {
	File string // Pfad relativ zum geprüften Wurzelordner, mit "/"
	Line int
	Kind string // "paketgrenze" oder "shell"
	What string
}

func (v Violation) String() string {
	return fmt.Sprintf("%s:%d: [%s] %s", v.File, v.Line, v.Kind, v.What)
}

// Shell-Namen, die als String im Code verboten sind.
var shellNames = setOf(strings.Fields("sh bash dash zsh ksh mksh ash csh tcsh fish busybox"))

// Pakete, deren Import außerhalb von sysexec schon allein ein Verstoß ist.
var forbiddenImports = setOf([]string{"os/exec", "C"})

// Bezeichner, deren Verwendung außerhalb von sysexec ein Verstoß ist
// (Paketpfad → Namen).
var forbiddenSelectors = map[string]map[string]bool{
	"os":                    setOf([]string{"StartProcess"}),
	"syscall":               setOf([]string{"Exec", "ForkExec", "StartProcess", "SYS_EXECVE", "SYS_EXECVEAT"}),
	"golang.org/x/sys/unix": setOf([]string{"Exec", "SYS_EXECVE", "SYS_EXECVEAT"}),
}

// CheckRule6 prüft alle .go-Dateien unterhalb von root. Ordner namens
// testdata, vendor oder mit führendem Punkt werden – wie vom Go-Werkzeug –
// übersprungen.
func CheckRule6(root string) ([]Violation, error) {
	var out []Violation
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		mayExec := inPkg(rel, SysexecDir) || isIntegrationTest(rel, f)
		inRules := inPkg(rel, RulesDir)
		out = append(out, checkFile(fset, f, rel, mayExec, inRules)...)
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Line < out[j].Line
	})
	return out, err
}

// inPkg meldet, ob die Datei rel direkt im Paketordner dir liegt.
// Unterordner sind eigene Go-Pakete und bekommen die Ausnahme bewusst nicht.
func inPkg(rel, dir string) bool {
	return path.Dir(rel) == dir
}

// isIntegrationTest meldet, ob rel eine Testdatei direkt in ItestDir ist, die
// nur mit Build-Tag integration gebaut wird (//go:build vor der package-Zeile).
func isIntegrationTest(rel string, f *ast.File) bool {
	if !inPkg(rel, ItestDir) || !strings.HasSuffix(rel, "_test.go") {
		return false
	}
	for _, cg := range f.Comments {
		if cg.Pos() >= f.Package {
			break
		}
		for _, c := range cg.List {
			if !constraint.IsGoBuild(c.Text) {
				continue
			}
			expr, err := constraint.Parse(c.Text)
			if err != nil {
				return false
			}
			// Ohne den Tag integration (alle anderen Tags gesetzt) darf die
			// Datei nicht gebaut werden.
			return !expr.Eval(func(tag string) bool { return tag != "integration" })
		}
	}
	return false
}

// checkFile prüft eine Datei; mayExec nimmt sie von der Paketgrenze (a) aus.
func checkFile(fset *token.FileSet, f *ast.File, rel string, mayExec, inRules bool) []Violation {
	var out []Violation
	add := func(pos token.Pos, kind, what string) {
		out = append(out, Violation{File: rel, Line: fset.Position(pos).Line, Kind: kind, What: what})
	}

	// (a) Paketgrenze – Importe.
	localNames := map[string]string{} // lokaler Name → Paketpfad
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		name := path.Base(p)
		if p == "golang.org/x/sys/unix" {
			name = "unix"
		}
		if imp.Name != nil {
			name = imp.Name.Name
		}
		if mayExec {
			continue
		}
		if forbiddenImports[p] {
			add(imp.Pos(), "paketgrenze", fmt.Sprintf("Import %q nur in %s erlaubt", p, SysexecDir))
			continue
		}
		if _, watched := forbiddenSelectors[p]; watched {
			if name == "." {
				add(imp.Pos(), "paketgrenze", fmt.Sprintf("Punkt-Import von %q ist nicht prüfbar und daher verboten", p))
				continue
			}
			localNames[name] = p
		}
	}

	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			// (a) Paketgrenze – verbotene Funktionen/Konstanten.
			if mayExec {
				return true
			}
			id, ok := x.X.(*ast.Ident)
			if !ok {
				return true
			}
			if p, ok := localNames[id.Name]; ok && forbiddenSelectors[p][x.Sel.Name] {
				add(x.Pos(), "paketgrenze", fmt.Sprintf("%s.%s nur in %s erlaubt", p, x.Sel.Name, SysexecDir))
			}
		case *ast.BinaryExpr:
			// (b) Shell-Verbot – auch zusammengesetzte Konstanten wie
			// "ba" + "sh" oder "/bin/" + "s" + "h". Nur reine String-Literale
			// lassen sich hier sicher auswerten; Werte aus Variablen fängt
			// die Laufzeit-Whitelist in sysexec ab (feste Programmpfade).
			if inRules {
				return true
			}
			if s, ok := foldString(x); ok && IsShell(s) {
				add(x.Pos(), "shell", fmt.Sprintf("Shell %q (zusammengesetzt) ist verboten – Befehle immer direkt als Argumentliste", s))
				return false // Teile nicht noch einmal einzeln melden
			}
		case *ast.BasicLit:
			// (b) Shell-Verbot – gilt überall, auch in sysexec (nur nicht im
			// Prüfpaket selbst, siehe RulesDir).
			if inRules || x.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(x.Value)
			if err != nil {
				return true
			}
			if IsShell(s) {
				add(x.Pos(), "shell", fmt.Sprintf("Shell %q ist verboten – Befehle immer direkt als Argumentliste", s))
			}
		}
		return true
	})
	return out
}

// foldString wertet einen Ausdruck aus, der nur aus String-Literalen, "+"
// und Klammern besteht. ok=false, sobald etwas anderes vorkommt.
func foldString(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(x.Value)
		return s, err == nil
	case *ast.ParenExpr:
		return foldString(x.X)
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return "", false
		}
		l, ok := foldString(x.X)
		if !ok {
			return "", false
		}
		r, ok := foldString(x.Y)
		return l + r, ok
	}
	return "", false
}

// IsShell erkennt "sh", "/bin/sh", "/usr/bin/bash" usw. – auch mit Leerzeichen
// davor/dahinter oder als erstes Wort ("sh -c"). Exportiert, damit die
// Laufzeit-Whitelist in sysexec dieselbe Liste prüfen kann, ohne selbst
// Shell-Namen als Literal zu enthalten.
func IsShell(s string) bool {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return false
	}
	return shellNames[path.Base(fields[0])]
}

func setOf(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, it := range items {
		m[it] = true
	}
	return m
}
