package api

import (
	"net/http"
	"slices"
	"testing"
)

func TestHomeLayout(t *testing.T) {
	const path = "/api/v1/home/layout"
	e := newEnv(t)
	e.fail("GET", path, nil, http.StatusUnauthorized, "unauthorized")
	e.setup()
	check := func(want []homeWidget) {
		t.Helper()
		var got homeLayout
		e.call("GET", path, nil, http.StatusOK, &got)
		if got.Widgets == nil || !slices.Equal(got.Widgets, want) {
			t.Fatalf("Karten = %#v, erwartet %#v", got.Widgets, want)
		}
	}
	check(nil)
	layout := homeLayout{[]homeWidget{{ID: "vms", Position: "left"}, {ID: "lxc", Position: "right"}, {ID: "network", Position: "hidden"}, {ID: "apps", Position: "left"}, {ID: "system", Position: "full"}}}
	e.fail("PUT", path, layout, http.StatusForbidden, codeCSRF, noCSRF)
	e.call("PUT", path, layout, http.StatusOK, nil)
	check(layout.Widgets)
	for _, bad := range [][]homeWidget{nil, {{ID: "network", Position: "top"}}, {{ID: "unknown", Position: "right"}}, {{ID: "apps", Position: "full"}, {ID: "apps", Position: "right"}}} {
		e.fail("PUT", path, homeLayout{bad}, http.StatusBadRequest, codeBadRequest)
	}
	check(layout.Widgets)
	col := 2
	grid := homeLayout{Widgets: []homeWidget{{ID: "system", Position: "left", Column: &col}}}
	e.call("PUT", path, grid, http.StatusOK, nil)
	var saved homeLayout
	e.call("GET", path, nil, http.StatusOK, &saved)
	if len(saved.Widgets) != 1 || saved.Widgets[0].Column == nil || *saved.Widgets[0].Column != col {
		t.Fatalf("Spalte nicht gespeichert: %v", saved)
	}
	e.call("PUT", path, homeLayout{[]homeWidget{}}, http.StatusOK, nil)
	check(nil)
}

func TestHomeLayoutColumns(t *testing.T) {
	at := func(n int) *int { return &n }
	for _, tc := range []struct {
		position string
		column   *int
		want     bool
	}{
		{"left", nil, true}, {"left", at(2), true}, {"left", at(3), false}, {"left", at(-1), false},
		{"right", at(0), true}, {"right", at(1), true}, {"right", at(2), false},
		{"full", at(0), true}, {"full", at(1), false}, {"hidden", at(1), false},
	} {
		l := homeLayout{Widgets: []homeWidget{{ID: "system", Position: tc.position, Column: tc.column}}}
		if l.valid() != tc.want {
			t.Errorf("%s column=%v: valid=%v", tc.position, tc.column, !tc.want)
		}
	}
}
