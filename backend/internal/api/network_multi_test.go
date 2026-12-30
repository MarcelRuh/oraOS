package api

import (
	"context"
	"net/http"
	"testing"

	"oraos/internal/system"
)

func TestNetworkBatchAPI(t *testing.T) {
	e := newEnv(t)
	n := &system.Network{S: e.srv.System}
	if err := system.DevNetwork(n, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n.Resume(ctx)
	e.srv.Network = n
	e.setup()
	const path = "/api/v1/system/network"
	in := map[string]any{"iface": "enp1s0", "mode": "static", "address": "192.168.178.254/24", "gateway": "192.168.178.1"}
	secondary := map[string]any{"iface": "enp2s0", "mode": "static", "address": "192.168.178.254/24", "localOnly": true}
	in["additional"] = []any{secondary}
	e.call("PUT", path, in, http.StatusBadRequest, nil)
	secondary["address"] = "192.168.178.253/24"
	var start system.NetApplied
	e.call("PUT", path, in, http.StatusAccepted, &start)
	if start.Token == "" || start.Pending == nil || len(start.Pending.Changes) != 2 || !start.Pending.Changes[1].LocalOnly {
		t.Fatal("unvollständige Umstellung")
	}
	e.call("POST", path+"/confirm", map[string]string{"token": start.Token}, http.StatusOK, nil, hdr("X-CSRF-Token", e.preToken()))
	var view system.NetView
	e.call("GET", path, nil, http.StatusOK, &view)
	if view.Pending != nil || len(view.Interfaces) != 2 || view.Interfaces[0].Address != in["address"] || view.Interfaces[1].Address != secondary["address"] || view.Interfaces[1].Gateway != "" || len(view.Interfaces[1].DNS) != 0 {
		t.Fatalf("Karten: %+v", view.Interfaces)
	}
}
