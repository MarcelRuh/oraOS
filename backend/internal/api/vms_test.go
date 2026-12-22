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
	const guest = path + "/0123456789abcdef"
	e.call("GET", guest+"/snapshots", nil, 401, nil)
	e.setup()
	var list vms.Overview
	e.call("GET", path, nil, 200, &list)
	e.call("GET", guest+"/snapshots", nil, 503, nil)
	e.call("PUT", guest, map[string]any{}, 403, nil, noCSRF)
	e.call("PUT", guest, map[string]any{}, 400, nil)
	e.call("POST", guest+"/snapshots", map[string]string{"name": "Debian"}, 403, nil, noCSRF)
	e.call("POST", guest+"/snapshots", map[string]string{"name": "Debian"}, 503, nil)
	if list.Available || list.Reason == "" || list.Items == nil || list.LANInterfaces == nil {
		t.Fatalf("Entwicklungsmodus: %+v", list)
	}
	e.call("POST", path, map[string]string{}, 403, nil, noCSRF)
	e.call("POST", path, map[string]string{}, 503, nil)
	e.call("GET", console, nil, 403, nil)
	e.call("GET", console, nil, 403, nil, hdr("Origin", "https://andere.invalid"))
	e.call("GET", console, nil, 403, nil, hdr("Origin", e.ts.URL), hdr("Sec-Fetch-Site", "cross-site"))
	e.call("GET", console, nil, 400, nil, hdr("Origin", e.ts.URL))
}
