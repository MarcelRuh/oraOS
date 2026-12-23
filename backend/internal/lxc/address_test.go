package lxc

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

func expectIPError(t *testing.T, err error, status int, code string) {
	t.Helper()
	var conflict *svc.Error
	if !errors.As(err, &conflict) || conflict.Status != status || conflict.Code != code {
		t.Fatalf("Erwarte %d %s, habe %v", status, code, err)
	}
}

func TestAllIPv4Addresses(t *testing.T) {
	var guest instance
	if err := json.Unmarshal([]byte(`{"name":"web","status":"Running","devices":{"lan0":{"nictype":"routed","parent":"lab0","ipv4.address":"192.168.178.253"}},"state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.77.70.10"},{"family":"inet","address":"10.77.70.11"}]},"lan0":{"addresses":[{"family":"inet","address":"192.168.178.252"}]}}}}`), &guest); err != nil {
		t.Fatal(err)
	}
	all := []instance{guest}
	for _, ip := range []string{"192.168.178.253", "192.168.178.252", "10.77.70.10", "10.77.70.11"} {
		expectIPError(t, checkDuplicate(ip, "db", all), 409, "ip")
		if err := checkDuplicate(ip, "web", all); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPrivateIPAcrossActions(t *testing.T) {
	s := New(nil, nil, nil, false)
	q := Request{Name: "web", Action: "create", Template: "alpine", Cores: 1, Memory: 256, Pool: "local", Network: "nat", IP: "10.77.70.42"}
	guest := func(name string) instance {
		x := instance{Name: name, Type: "container", Status: "Stopped", Devices: devices{}, Config: fields{}}
		q.spec(x.Config, x.Devices)
		return x
	}
	other := guest("other")
	x := guest("web")
	x.Snapshots = append(x.Snapshots, struct {
		Name    string
		Created string `json:"created_at"`
	}{"stand", "2026-01-01"})
	s.http = &http.Client{Transport: stageTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" {
			t.Fatalf("unerwartete Änderung %s", r.URL)
		}
		var meta any
		switch r.URL.Path {
		case "/1.0/projects/oraos":
			meta = object{"description": owner, "config": fields{"features.images": "true", "features.profiles": "true", "features.storage.volumes": "true", "features.networks": "false"}}
		case "/1.0/instances":
			meta = []instance{other, x}
		case "/1.0/instances/web/snapshots/stand":
			meta = guest("stand")
		default:
			t.Fatalf("unerwartete Abfrage %s", r.URL)
		}
		body, _ := json.Marshal(object{"type": "sync", "metadata": meta})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
	})}
	for _, action := range []string{"create", "edit", "start", "restart", "rollback"} {
		req := q
		req.Action = action
		switch action {
		case "create":
			req.Name = "new"
		case "restart":
			x.Status = "Running"
			req.IP = ""
		case "start":
			req.IP = "10.77.70.99"
		case "rollback":
			x.Status = "Stopped"
			req.Preview = true
			req.Target = "stand"
			delete(x.Devices["eth0"], "ipv4.address")
		}
		_, err := s.Action(t.Context(), plans.Actor{}, req)
		expectIPError(t, err, 409, "ip")
	}
	// Fremde Gäste belegen IPs, bleiben aber für Aktionen gesperrt.
	delete(other.Config, managed)
	q.Action = "edit"
	_, err := s.Action(t.Context(), plans.Actor{}, q)
	expectIPError(t, err, 409, "ip")
	_, err = s.Action(t.Context(), plans.Actor{}, Request{Name: other.Name, Action: "start"})
	expectIPError(t, err, 404, "lxc_missing")
	if err := q.validate([]string{"local"}, nil, []instance{guest("web")}); err != nil {
		t.Fatal(err)
	}
	q.IP = ""
	if err := q.validate([]string{"local"}, nil, []instance{other}); err != nil {
		t.Fatal(err)
	}
}

func TestDHCPLeaseOwner(t *testing.T) {
	const ip = "10.77.70.22"
	s := New(nil, nil, nil, false)
	meta := `[{"hostname":"web","address":"10.77.70.22","hwaddr":"02:00:00:00:aa:01","type":"dynamic"}]`
	s.http = &http.Client{Transport: stageTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.Path != "/1.0/networks/oraosbr0/leases" {
			t.Fatalf("unerwartete Anfrage %s", r.URL)
		}
		if r.URL.Query().Get("project") != project {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"type":"sync","metadata":[]}`))}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"type":"sync","metadata":` + meta + `}`))}, nil
	})}
	x := instance{Name: "web", Config: fields{"volatile.eth0.hwaddr": "02:00:00:00:AA:01"}}
	if err := s.checkUse(t.Context(), "nat", ip, x); err != nil {
		t.Fatal(err)
	}
	for _, g := range []instance{{}, {Name: "web", Config: fields{"volatile.eth0.hwaddr": "02:00:00:00:aa:02"}}} {
		expectIPError(t, s.checkUse(t.Context(), "nat", ip, g), 409, "ip")
	}
	meta = "null"
	expectIPError(t, s.checkUse(t.Context(), "nat", ip, x), 503, "ip_check")
}

func TestLANProbe(t *testing.T) {
	const ip = "192.168.178.253"
	cmd, err := sysexec.CheckIPv4("lab0", ip)
	if err != nil {
		t.Fatal(err)
	}
	fake := sysexectest.New()
	s := New(fake, nil, nil, false)
	probe := func() error { return s.checkUse(t.Context(), "lan:lab0", ip, instance{}) }
	fake.On(cmd, sysexectest.Response{Stdout: []byte("Sent 2 probes (2 broadcast(s))\nReceived 0 response(s)\n")}).
		On(cmd, sysexectest.Response{ExitCode: 1, Stdout: []byte("Received 1 response(s)\n")}).
		On(cmd, sysexectest.Response{ExitCode: 1, Stderr: []byte("bus unavailable")}).
		On(cmd, sysexectest.Response{Err: sysexec.ErrTimeout}).
		On(cmd, sysexectest.Response{Stdout: []byte("Sent 0 probes")})
	if err := probe(); err != nil {
		t.Fatal(err)
	}
	expectIPError(t, probe(), 409, "ip")
	for range 3 {
		expectIPError(t, probe(), 503, "ip_check")
	}
}
