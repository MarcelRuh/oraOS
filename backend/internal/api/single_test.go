package api

import (
	"testing"

	"oraos/internal/auth"
	"oraos/internal/plans"
	"oraos/internal/single"
)

func TestSingleAPI(t *testing.T) {
	e := newEnv(t)
	const path = "/api/v1/storage/single"
	e.fail("GET", path, nil, 401, auth.CodeUnauthorized)
	e.call("POST", path+"/return", nil, 401, nil)
	e.setup()
	var v single.View
	e.call("GET", path, nil, 200, &v)
	if len(v.Disks) != 0 || v.System.Total == 0 {
		t.Fatal(v)
	}
	body := map[string]string{"byId": "x", "confirm": "SSD"}
	e.fail("POST", path+"/migrate", body, 403, codeCSRF, noCSRF)
	e.call("POST", path+"/migrate", body, 409, nil)
	e.fail("POST", path+"/return", body, 403, codeCSRF, noCSRF)
	e.call("POST", path+"/return", body, 409, nil)
	e.call("POST", "/api/v1/plans", map[string]string{"action": "disk.create"}, 400, nil)
}

func TestSingleWipeAPI(t *testing.T) {
	e := newEnv(t)
	e.srv.Plans.Single = &single.Manager{Dir: t.TempDir()}
	e.setup()
	const path = "/api/v1/plans"
	disk := map[string]any{"byId": e.disk("/dev/sdd"), "name": "SSD"}
	request := map[string]any{"action": plans.ActionDiskCreate, "diskCreate": disk}
	e.fail("POST", path, request, 409, plans.CodeDataAppeared)
	disk["wipe"] = true
	e.fail("POST", path, request, 403, codeCSRF, noCSRF)
	var pv plans.Preview
	e.call("POST", path, request, 201, &pv)
	if pv.ConfirmText != "WD-DDD444" || pv.ConfirmKind != "serial" || len(pv.Commands) != 3 {
		t.Fatal(pv)
	}
	execute := path + "/" + pv.ID + "/execute"
	e.fail("POST", execute, map[string]string{"confirm": pv.ConfirmText}, 403, codeCSRF, noCSRF)
	e.fail("POST", execute, map[string]string{"confirm": "SSD"}, 400, plans.CodeConfirmMismatch)
	disk["byId"] = e.disk("/dev/sda")
	e.fail("POST", path, request, 409, plans.CodeDiskNotAvailable)
}
