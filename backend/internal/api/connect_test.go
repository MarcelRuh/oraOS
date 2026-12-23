package api

import (
	"oraos/internal/apps"
	"oraos/internal/external"
	"oraos/internal/gateway"
	"testing"
)

func TestConnectionsAPI(t *testing.T) {
	e := newEnv(t)
	e.srv.External = external.New(e.fs, e.fs.Scanner(true), nil, true)
	e.srv.Gateway = gateway.New(t.TempDir(), "127.0.0.1", &apps.Service{Store: e.st}, e.st)
	defer e.srv.Gateway.Close()
	const storage = "/api/v1/storage/external"
	const domains = "/api/v1/system/domains"
	for _, p := range []string{storage, domains} {
		e.call("GET", p, nil, 401, nil)
	}
	e.setup()
	for _, p := range []string{storage, domains} {
		e.call("POST", p, map[string]any{}, 403, nil, noCSRF)
	}
	var ext external.View
	e.call("GET", storage, nil, 200, &ext)
	if !ext.Disabled || ext.Entries == nil || ext.USB == nil {
		t.Fatalf("Unerwartete Laufwerke: %+v", ext)
	}
	e.call("POST", storage, map[string]any{"action": "connect"}, 403, nil)
	var view gateway.View
	e.call("GET", domains, nil, 200, &view)
	if view.Running || view.Port < 1024 || view.Routes == nil || view.Targets == nil {
		t.Fatalf("Unerwarteter Proxy: %+v", view)
	}
	e.call("POST", domains, map[string]any{"action": "save", "input": gateway.Input{Host: "localhost", Mode: "local", Port: 9443}}, 400, nil)
}
