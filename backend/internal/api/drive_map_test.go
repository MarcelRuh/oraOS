package api

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"testing"

	"oraos/internal/storage"
	"oraos/internal/sysexec"
)

func TestForecast(t *testing.T) {
	const now = 100 * daySeconds
	points := func(days, perDay int) *reportHistory {
		h := &reportHistory{Points: map[string][]reportPoint{}}
		for i := days; i > 0; i-- {
			h.Points["/tank"] = append(h.Points["/tank"], reportPoint{int64(now - i*daySeconds), uint64(500 + i*perDay), 1000})
		}
		return h
	}
	for _, c := range []struct {
		name         string
		days, perDay int
		free         uint64
		state        string
		reliable     bool
		left         int
	}{
		{"ohne Messreihe", 0, 0, 500, "collecting", false, 0},
		{"ein Tag", 1, 10, 500, "collecting", false, 0},
		{"wächst, kurz", 3, 10, 500, "growing", false, 50},
		{"wächst, belastbar", 14, 10, 500, "growing", true, 50},
		{"gleich", 14, 0, 500, "stable", true, 0},
		{"wird leerer", 14, -10, 500, "stable", true, 0},
		{"voll", 14, 10, 0, "full", true, 0},
	} {
		f := points(c.days, c.perDay).forecast("tank", "/tank", 1000, c.free, now)
		left := 0
		if f.Days != nil {
			left = *f.Days
		}
		if f.State != c.state || f.Reliable != c.reliable || left != c.left || f.Samples != c.days+1 || len(f.Points) != c.days+1 || f.SpanDays != c.days {
			t.Errorf("%s: %+v (noch %d Tage)", c.name, f, left)
		}
		if last := f.Points[len(f.Points)-1]; last.UsedBytes != 1000-c.free {
			t.Errorf("%s: letzter Messpunkt %+v", c.name, last)
		}
	}
}

func TestDriveMapAPI(t *testing.T) {
	const url = "/api/v1/storage/drive-map"
	e := newEnv(t)
	e.srv.Storage = &storage.Service{Store: e.st, Run: e.fs, Disks: e.fs.Scanner(false), SMART: e.srv.SMART}
	e.fail("GET", url, nil, http.StatusUnauthorized, "unauthorized")
	e.setup()
	b, _ := sysexec.ParseByID(e.disk("/dev/sdb"))
	c, _ := sysexec.ParseByID(e.disk("/dev/sdc"))
	cmd, err := sysexec.ZpoolCreate("tank", []sysexec.Vdev{{Kind: sysexec.VdevMirror, Disks: []sysexec.ByID{b, c}}}, sysexec.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	permit := sysexec.WithPermit(t.Context(), sysexec.Permit{PlanID: "test", Op: "pool.create",
		Check: func(context.Context, sysexec.Cmd) error { return nil }})
	if _, err := e.fs.Run(permit, cmd); err != nil {
		t.Fatal(err)
	}
	var got driveMapDTO
	e.call("GET", url, nil, http.StatusOK, &got)
	if len(got.Disks) < 3 || len(got.Pools) != 1 || got.Pools[0].Name != "tank" || got.Pools[0].State != "collecting" || len(got.Pools[0].Points) != 1 {
		t.Fatalf("%+v", got)
	}
	// Eine unlesbare Messreihe verhindert die Übersicht nicht, die Anfrage speichert nichts.
	if err := e.st.SetSetting(t.Context(), historyKey, "kaputt"); err != nil {
		t.Fatal(err)
	}
	e.call("GET", url, nil, http.StatusOK, &got)
	if raw, _, _ := e.st.Setting(t.Context(), historyKey); raw != "kaputt" {
		t.Fatalf("Messreihe verändert: %s", raw)
	}

	id := path.Base(string(b))
	look := storage.DriveLook{Name: "Links", Color: "blue", Icon: "star"}
	e.fail("PUT", url+"/"+id, look, http.StatusForbidden, codeCSRF, noCSRF)
	e.fail("PUT", url+"/sdb", look, http.StatusNotFound, "disk_unknown")
	e.fail("PUT", url+"/..%2f..%2fsdb", look, http.StatusBadRequest, "invalid_disk")
	e.fail("PUT", url+"/"+id, storage.DriveLook{Color: "rot"}, http.StatusBadRequest, "invalid_look")
	e.fail("PUT", url+"/"+id, map[string]any{"name": "x", "color": "", "icon": "", "extra": 1}, http.StatusBadRequest, codeBadRequest)
	var saved storage.DriveLook
	e.call("PUT", url+"/"+id, look, http.StatusOK, &saved)
	if saved != look {
		t.Fatalf("%+v", saved)
	}
	var raw map[string][]map[string]json.RawMessage
	e.call("GET", url, nil, http.StatusOK, &raw)
	found := false
	for _, d := range raw["disks"] {
		found = found || string(d["look"]) == `{"name":"Links","color":"blue","icon":"star"}`
	}
	if !found {
		t.Fatalf("Darstellung fehlt: %v", raw["disks"])
	}
}
