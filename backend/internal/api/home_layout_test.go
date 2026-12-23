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
	layout := homeLayout{[]homeWidget{{"vms", "left"}, {"lxc", "right"}, {"network", "hidden"}, {"apps", "left"}, {"system", "full"}}}
	e.fail("PUT", path, layout, http.StatusForbidden, codeCSRF, noCSRF)
	e.call("PUT", path, layout, http.StatusOK, nil)
	check(layout.Widgets)
	for _, bad := range [][]homeWidget{nil, {{"network", "top"}}, {{"unknown", "right"}}, {{"apps", "full"}, {"apps", "right"}}} {
		e.fail("PUT", path, homeLayout{bad}, http.StatusBadRequest, codeBadRequest)
	}
	check(layout.Widgets)
	e.call("PUT", path, homeLayout{[]homeWidget{}}, http.StatusOK, nil)
	check(nil)
}
