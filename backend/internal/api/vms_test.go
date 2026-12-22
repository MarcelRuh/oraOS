package api

import (
	"testing"

	"oraos/internal/vms"
)

func TestVMAccess(t *testing.T) {
	e := newEnv(t)
	e.srv.VMs = vms.New(e.fs, e.st, nil, true)
	const path = "/api/v1/vms"
	const console = path + "/0123456789abcdef/console"
	e.call("GET", path, nil, 401, nil)
	e.call("GET", console, nil, 401, nil)
	e.setup()
	var list vms.Overview
	e.call("GET", path, nil, 200, &list)
	if list.Available || list.Reason == "" || list.Items == nil {
		t.Fatalf("Entwicklungsmodus: %+v", list)
	}
	e.call("POST", path, map[string]string{}, 403, nil, noCSRF)
	e.call("POST", path, map[string]string{}, 503, nil)
	e.call("GET", console, nil, 403, nil)
	e.call("GET", console, nil, 403, nil, hdr("Origin", "https://andere.invalid"))
	e.call("GET", console, nil, 403, nil, hdr("Origin", e.ts.URL), hdr("Sec-Fetch-Site", "cross-site"))
	e.call("GET", console, nil, 400, nil, hdr("Origin", e.ts.URL))
}
