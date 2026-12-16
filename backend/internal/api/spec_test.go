package api

import (
	"bufio"
	"bytes"
	"slices"
	"strings"
	"testing"

	apispec "oraos/api"
)

// specRoutes liest die Routen aus api/openapi.yaml. Bewusst ohne
// YAML-Bibliothek: Pfade stehen mit 2 Leerzeichen unter "paths:", Methoden
// mit 4 Leerzeichen darunter.
func specRoutes(t *testing.T, spec []byte) []string {
	t.Helper()
	methods := map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true}
	var out []string
	inPaths := false
	path := ""
	sc := bufio.NewScanner(bytes.NewReader(spec))
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \r")
		switch {
		case line == "paths:":
			inPaths = true
			continue
		case !inPaths:
			continue
		case line != "" && !strings.HasPrefix(line, " "):
			inPaths = false // nächster Abschnitt (components:)
			continue
		}
		if p, ok := strings.CutPrefix(line, "  /"); ok && strings.HasSuffix(p, ":") {
			path = "/" + strings.TrimSuffix(p, ":")
			continue
		}
		if m, ok := strings.CutPrefix(line, "    "); ok && !strings.HasPrefix(m, " ") {
			m = strings.TrimSuffix(m, ":")
			if methods[m] {
				if path == "" {
					t.Fatalf("Methode %q ohne Pfad", m)
				}
				out = append(out, strings.ToUpper(m)+" /api/v1"+path)
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// TestSpecMatchesRoutes: Die OpenAPI-Datei ist die Vertragsquelle – jede
// dokumentierte Route existiert, und es gibt keine undokumentierte.
func TestSpecMatchesRoutes(t *testing.T) {
	spec := specRoutes(t, apispec.Spec)
	if len(spec) < 20 {
		t.Fatalf("nur %d Routen in openapi.yaml gefunden – Parser kaputt?", len(spec))
	}
	routes := New(Deps{}).Routes()
	slices.Sort(routes)
	for _, r := range spec {
		if !slices.Contains(routes, r) {
			t.Errorf("dokumentiert, aber nicht umgesetzt: %s", r)
		}
	}
	for _, r := range routes {
		if !slices.Contains(spec, r) {
			t.Errorf("umgesetzt, aber nicht dokumentiert: %s", r)
		}
	}
	if !bytes.Contains(apispec.Spec, []byte("openapi: 3.1")) {
		t.Error("openapi.yaml ist keine OpenAPI-3.1-Datei")
	}
}
