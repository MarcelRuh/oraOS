package api

import (
	"testing"

	"oraos/internal/system"
)

func TestMaintenanceAccess(t *testing.T) {
	e := newEnv(t)
	sys := e.srv.System
	sys.Energy = &system.Energy{S: sys}
	history, err := system.OpenHistory(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	sys.History = history
	const path = "/api/v1/system/"
	for _, q := range []string{"history?days=1", "power/history?days=1", "energy"} {
		e.fail("GET", path+q, nil, 401, "unauthorized")
	}
	e.setup()
	body := map[string]any{"action": "schedule", "time": "17:12"}
	e.fail("POST", path+"energy", body, 403, codeCSRF, noCSRF)
	e.fail("POST", path+"energy", body, 400, "confirm")
	body["confirm"] = true
	e.call("POST", path+"energy", body, 204, nil)
	repair := map[string]string{"service": "orad", "confirm": "orad"}
	e.fail("POST", path+"repair", repair, 403, codeCSRF, noCSRF)
	e.fail("POST", path+"repair", repair, 400, "invalid_service")
	e.fail("GET", path+"history?days=0", nil, 400, "days")
	for _, query := range []string{"days=0", "days=7&days=30", "scope=ram", "days=1&scope=unknown"} {
		e.fail("GET", path+"power/history?"+query, nil, 400, "power_query")
	}
	for _, query := range []string{"days=1&scope=system", "days=7&scope=platform", "days=30&scope=cpu", ""} {
		var series system.PowerHistory
		e.call("GET", path+"power/history?"+query, nil, 200, &series)
		if series.Points == nil || series.Today.KWh != nil || series.Interval <= 0 || series.Until <= series.From {
			t.Fatalf("Leerer Leistungsverlauf: %+v", series)
		}
	}
	var v system.Series
	e.call("GET", path+"history?days=7", nil, 200, &v)
	if len(v.Points) != 0 || v.Points == nil || v.Interval != 3600 {
		t.Fatalf("Leerer Verlauf: %+v", v)
	}
}
