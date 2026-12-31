package api

import (
	"oraos/internal/auth"
	"testing"
)

func TestRaidAPI(t *testing.T) {
	e := newEnv(t)
	const path = "/api/v1/storage/raid"
	e.fail("GET", path, nil, 401, auth.CodeUnauthorized)
	e.setup()
	var v struct {
		Available bool
		Arrays    []any
	}
	e.call("GET", path, nil, 200, &v)
	if v.Available || v.Arrays == nil || len(v.Arrays) != 0 {
		t.Fatal(v)
	}
	body := map[string]any{"action": "raid.create"}
	e.fail("POST", "/api/v1/plans", body, 403, codeCSRF, noCSRF)
	e.call("POST", "/api/v1/plans", body, 400, nil)
	body["raidCreate"] = map[string]any{"name": "Archiv", "level": "raid1", "byIds": []string{e.disk("/dev/sdb"), e.disk("/dev/sdc")}}
	e.call("POST", "/api/v1/plans", body, 503, nil)
}
