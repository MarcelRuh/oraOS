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
	grid := homeLayout{Widgets: []homeWidget{{ID: "system", Position: "left", Column: &col, Row: new(0), Height: new(20)}}}
	e.call("PUT", path, grid, http.StatusOK, nil)
	var saved homeLayout
	e.call("GET", path, nil, http.StatusOK, &saved)
	if len(saved.Widgets) != 1 || saved.Widgets[0].Column == nil || *saved.Widgets[0].Column != col || saved.Widgets[0].Row == nil || *saved.Widgets[0].Row != 0 || saved.Widgets[0].Height == nil || *saved.Widgets[0].Height != 20 {
		t.Fatalf("Spalte nicht gespeichert: %v", saved)
	}
	for _, bounds := range [][2]int{{0, 11}, {-1, 12}, {10000, 12}, {9999, 201}} {
		grid.Widgets[0].Row, grid.Widgets[0].Height = new(bounds[0]), new(bounds[1])
		e.fail("PUT", path, grid, http.StatusBadRequest, codeBadRequest)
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

func TestWorkspaces(t *testing.T) {
	const layoutPath, base = "/api/v1/home/layout", "/api/v1/home/workspaces"
	e := newEnv(t)
	e.fail("GET", base, nil, http.StatusUnauthorized, "unauthorized")
	e.setup()
	name := func(v string) map[string]string { return map[string]string{"name": v} }
	cards := func(id string) []homeWidget { return []homeWidget{{ID: id, Position: "full"}} }
	check := func(workspace, card string) {
		t.Helper()
		var got homeLayoutDTO
		e.call("GET", layoutPath, nil, http.StatusOK, &got)
		if got.Workspace != workspace || len(got.Widgets) != 1 || got.Widgets[0].ID != card {
			t.Fatalf("%+v, erwartet %s mit %s", got, workspace, card)
		}
	}
	var v workspacesDTO
	e.call("GET", base, nil, http.StatusOK, &v)
	if v.Active != "" || v.Items == nil || len(v.Items) != 0 {
		t.Fatalf("%+v", v)
	}
	e.call("PUT", layoutPath, homeLayout{cards("apps")}, http.StatusOK, nil)
	check("", "apps")

	e.fail("POST", base, name("Medien"), http.StatusForbidden, codeCSRF, noCSRF)
	for _, bad := range []string{"", "  ", "a\tb", "12345678901234567890123456789012345678901"} {
		e.fail("POST", base, name(bad), http.StatusBadRequest, codeBadRequest)
	}
	e.fail("POST", base, name("standard"), http.StatusConflict, "workspace_name_taken")
	e.call("POST", base, name(" Medien "), http.StatusOK, &v)
	if len(v.Items) != 2 || v.Items[0] != (workspaceDTO{ID: "default"}) || v.Items[1].Name != "Medien" || v.Active != v.Items[1].ID {
		t.Fatalf("%+v", v)
	}
	media := v.Active
	check(media, "apps") // Kopie der bisherigen Anordnung
	e.fail("POST", base, name("medien"), http.StatusConflict, "workspace_name_taken")

	// Ein anderes Gerät hat umgeschaltet: Gespeichert wird trotzdem im genannten Profil.
	e.call("POST", base+"/default/activate", nil, http.StatusOK, &v)
	e.call("PUT", layoutPath, homeLayoutDTO{homeLayout{cards("vms")}, media}, http.StatusOK, nil)
	check("default", "apps")
	e.call("PUT", layoutPath, homeLayout{cards("network")}, http.StatusOK, nil)
	check("default", "network")
	e.call("POST", base+"/"+media+"/activate", nil, http.StatusOK, nil)
	check(media, "vms")

	// Beim Anlegen gilt die im Tab sichtbare Vorlage, auch wenn ein zweiter
	// Tab zwischenzeitlich das aktive Profil gewechselt hat.
	e.fail("POST", base, map[string]string{"name": "Kopie", "source": "weg"}, http.StatusNotFound, codeNotFound)
	e.call("POST", base, map[string]string{"name": "Kopie", "source": "default"}, http.StatusOK, &v)
	check(v.Active, "network")
	e.call("DELETE", base+"/"+v.Active, nil, http.StatusOK, nil)
	e.call("POST", base+"/"+media+"/activate", nil, http.StatusOK, nil)
	check(media, "vms")

	e.call("PUT", base+"/default", name("Alltag"), http.StatusOK, nil)
	e.call("PUT", base+"/"+media, name("Standard"), http.StatusOK, &v)
	if v.Items[0].Name != "Alltag" || v.Items[1].Name != "Standard" {
		t.Fatalf("%+v", v)
	}
	e.fail("DELETE", base+"/default", nil, http.StatusConflict, "workspace_default")
	e.call("DELETE", base+"/"+media, nil, http.StatusOK, &v)
	if v.Active != "default" || len(v.Items) != 1 {
		t.Fatalf("%+v", v)
	}
	check("default", "network")
	e.fail("PUT", layoutPath, homeLayoutDTO{homeLayout{cards("vms")}, media}, http.StatusConflict, "workspace_gone")
	e.fail("DELETE", base+"/"+media, nil, http.StatusNotFound, codeNotFound)
	e.fail("PUT", base+"/"+media, name("X"), http.StatusNotFound, codeNotFound)
	e.fail("POST", base+"/"+media+"/activate", nil, http.StatusNotFound, codeNotFound)

	for i := range maxWorkspaces - 1 {
		e.call("POST", base, name(string(rune('A'+i))), http.StatusOK, nil)
	}
	e.fail("POST", base, name("Zuviel"), http.StatusConflict, "workspace_limit")
	// Unlesbare Profile: Die frühere Anordnung gilt wieder.
	if err := e.st.SetSetting(t.Context(), "home.workspaces.1", "kaputt"); err != nil {
		t.Fatal(err)
	}
	check("", "apps")
}
