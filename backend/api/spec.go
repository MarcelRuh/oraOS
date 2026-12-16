// Package api enthält den API-Vertrag von orad (OpenAPI 3.1).
//
// openapi.yaml ist die Quelle der Wahrheit; ein Test in internal/api prüft,
// dass jede Route dort beschrieben ist und umgekehrt.
package api

import _ "embed"

// Spec ist openapi.yaml, eingebettet ins Programm (GET /api/v1/openapi.yaml).
//
//go:embed openapi.yaml
var Spec []byte
