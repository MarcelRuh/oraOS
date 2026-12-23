package api

import (
	"oraos/internal/lxc"
	"testing"
)

func TestLXCAccess(t *testing.T) {
	e := newEnv(t)
	e.srv.LXC = lxc.New(e.fs, e.st, nil, true)
	const path = "/api/v1/lxc"
	const tty = path + "/gast/terminal"
	e.call("GET", path, nil, 401, nil)
	e.call("GET", tty, nil, 401, nil)
	e.call("GET", path+"/usage", nil, 401, nil)
	e.setup()
	var metrics map[string][]lxc.Usage
	e.call("GET", path+"/usage", nil, 200, &metrics)
	if metrics["items"] == nil || len(metrics["items"]) != 0 {
		t.Fatalf("Verbrauch ohne LXC: %v", metrics)
	}
	var list lxc.List
	e.call("GET", path, nil, 200, &list)
	if list.Available || list.Reason == "" || list.Containers == nil || list.Backups == nil || len(list.Templates) != 4 {
		t.Fatal(list)
	}
	q := map[string]string{"action": "create", "name": "gast"}
	e.call("POST", path, q, 403, nil, noCSRF)
	e.call("POST", path, q, 503, nil)
	e.call("GET", tty, nil, 403, nil, hdr("Origin", "https://andere.invalid"))
	e.call("GET", tty, nil, 403, nil, hdr("Origin", e.ts.URL))
}
