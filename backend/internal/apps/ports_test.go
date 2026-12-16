package apps

import (
	"errors"
	"strings"
	"testing"
)

func testManifest() *Manifest {
	return &Manifest{ID: "demo", Name: "Demo", Ports: []PortSpec{
		{Name: "web", Container: 80, Default: 8080, Protocol: "tcp"},
		{Name: "dns", Container: 53, Default: 53, Protocol: "udp", Fixed: true},
	}}
}

func plan(used ...PortUse) *portPlan {
	pp := &portPlan{used: map[PortUse]string{}}
	for _, u := range used {
		pp.used[u] = "Jemand"
	}
	return pp
}

func TestAssignDefaults(t *testing.T) {
	got, err := plan().assign(testManifest(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got["web"] != 8080 || got["dns/udp"] != 53 {
		t.Fatalf("assign = %v", got)
	}
}

func TestAssignSuggestsNextFree(t *testing.T) {
	got, err := plan(PortUse{8080, "tcp"}, PortUse{8081, "tcp"}).assign(testManifest(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got["web"] != 8082 {
		t.Fatalf("web = %d, erwartet 8082", got["web"])
	}
	// Gleicher Port, anderes Protokoll ist frei.
	got, err = plan(PortUse{53, "tcp"}).assign(testManifest(), nil)
	if err != nil || got["dns/udp"] != 53 {
		t.Fatalf("assign = %v, %v", got, err)
	}
}

func TestAssignWanted(t *testing.T) {
	got, err := plan().assign(testManifest(), map[string]int{"web": 9000})
	if err != nil || got["web"] != 9000 {
		t.Fatalf("assign = %v, %v", got, err)
	}
	_, err = plan(PortUse{9000, "tcp"}).assign(testManifest(), map[string]int{"web": 9000})
	var ce *ConflictError
	if !errors.As(err, &ce) || !strings.Contains(ce.Msg, "9001") {
		t.Fatalf("Konflikt mit Vorschlag erwartet: %v", err)
	}
	var ie *InputError
	if _, err := plan().assign(testManifest(), map[string]int{"web": 70000}); !errors.As(err, &ie) {
		t.Fatalf("ungültiger Port: %v", err)
	}
	if _, err := plan().assign(testManifest(), map[string]int{"admin": 9000}); !errors.As(err, &ie) {
		t.Fatalf("unbekannter Port: %v", err)
	}
	if _, err := plan().assign(testManifest(), map[string]int{"dns": 5353}); !errors.As(err, &ie) {
		t.Fatalf("fester Port änderbar: %v", err)
	}
}

func TestAssignFixedTaken(t *testing.T) {
	_, err := plan(PortUse{53, "udp"}).assign(testManifest(), nil)
	var ce *ConflictError
	if !errors.As(err, &ce) || !strings.Contains(ce.Msg, "genau diesen Port") {
		t.Fatalf("Konflikt für festen Port erwartet: %v", err)
	}
}

func TestAssignNoDoubleUse(t *testing.T) {
	m := &Manifest{ID: "x", Name: "X", Ports: []PortSpec{
		{Name: "a", Container: 1, Default: 7000, Protocol: "tcp"},
		{Name: "b", Container: 2, Default: 7000, Protocol: "tcp"},
	}}
	got, err := plan().assign(m, nil)
	if err != nil || got["a"] == got["b"] {
		t.Fatalf("assign = %v, %v", got, err)
	}
}

func TestSuggestSkipsPrivileged(t *testing.T) {
	pp := plan(PortUse{80, "tcp"})
	if p := pp.suggest(80, "tcp"); p < 1024 {
		t.Fatalf("suggest = %d, erwartet ≥ 1024", p)
	}
}

func TestPortHelpers(t *testing.T) {
	if protoOf("dns/udp") != "udp" || protoOf("web") != "tcp" {
		t.Fatal("protoOf")
	}
	if PortName("dns/udp") != "dns" || PortName("web") != "web" {
		t.Fatal("PortName")
	}
	if portKey(PortSpec{Name: "dns", Protocol: "udp"}) != "dns/udp" {
		t.Fatal("portKey")
	}
}
