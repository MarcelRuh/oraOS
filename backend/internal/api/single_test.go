package api

import (
	"oraos/internal/auth"
	"oraos/internal/single"
	"testing"
)

func TestSingleAPI(t *testing.T) {
	e := newEnv(t)
	const path = "/api/v1/storage/single"
	e.fail("GET", path, nil, 401, auth.CodeUnauthorized)
	e.setup()
	var v single.View
	e.call("GET", path, nil, 200, &v)
	if len(v.Disks) != 0 || v.System.Total == 0 {
		t.Fatal(v)
	}
	body := map[string]string{"byId": "x", "confirm": "SSD"}
	e.fail("POST", path+"/migrate", body, 403, codeCSRF, noCSRF)
	e.call("POST", path+"/migrate", body, 409, nil)
	e.call("POST", "/api/v1/plans", map[string]string{"action": "disk.create"}, 400, nil)
}
