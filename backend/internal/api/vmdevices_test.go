package api

import (
	"testing"

	"oraos/internal/files"
	"oraos/internal/vms"
)

func TestVMDevicesAccess(t *testing.T) {
	e := newEnv(t)
	e.srv.VMs = vms.New(e.fs, e.st, &files.Service{SystemRoot: t.TempDir()}, true)
	const guest = "/api/v1/vms/0123456789abcdef"
	devices, clone := map[string]any{"devices": []string{}}, map[string]any{"name": "Kopie"}
	e.call("GET", "/api/v1/vms/devices", nil, 401, nil)
	e.call("PUT", guest+"/devices", devices, 401, nil)
	e.call("POST", guest+"/clone", clone, 401, nil)
	e.setup()
	e.call("PUT", guest+"/devices", devices, 403, nil, noCSRF)
	e.call("POST", guest+"/clone", clone, 403, nil, noCSRF)
	e.fail("GET", "/api/v1/vms/devices", nil, 503, "vm_unavailable")
	e.call("PUT", guest+"/devices", map[string]any{"devices": "sda"}, 400, nil)
	for method, path := range map[string]string{"PUT": "/devices", "POST": "/clone"} {
		body := devices
		if method == "POST" {
			body = clone
		}
		if res := e.req(method, guest+path, body); res.StatusCode < 400 {
			t.Errorf("%s %s im Entwicklungsmodus: %d", method, path, res.StatusCode)
		}
	}
}
