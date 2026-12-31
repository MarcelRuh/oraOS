package lxc

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"oraos/internal/single"
)

func TestSingleContainer(t *testing.T) {
	const uuid = "bbbbbbbb-1111-2222-3333-0123456789ab"
	const pool = singlePrefix + uuid
	s := New(nil, nil, nil, false)
	d := &single.VirtualDisk{ID: "single:" + uuid, Root: t.TempDir(), Name: "SSD"}
	s.Single = func() *single.VirtualDisk { return d }
	ctx := t.Context()
	q := Request{Name: "web", Pool: d.ID, Cores: 2, Memory: 512, Network: "br0", Template: "debian"}
	check := func() error { return q.validate(s.pools(ctx), []string{"br0"}, nil) }
	if !slices.Equal(s.pools(ctx), []string{"local", d.ID}) || check() != nil {
		t.Fatalf("pool: %v %v", s.pools(ctx), check())
	}
	q.Disk = 8
	if check() == nil {
		t.Fatal("dir storage with quota")
	}
	q.Disk = 0
	spec := q.spec(fields{}, devices{})
	dev := spec["devices"].(devices)
	if dev["root"]["pool"] != pool || dev["root"]["size"] != "" || (instance{Devices: dev}).view().Pool != d.ID {
		t.Fatalf("devices: %v", dev)
	}
	var created resource
	calls := 0
	s.http = &http.Client{Transport: stageTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		switch {
		case r.Method == "GET" && r.URL.Path == "/1.0/storage-pools/"+pool:
			if created.Name == "" {
				return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
			}
		case r.Method == "POST" && r.URL.Path == "/1.0/storage-pools":
			if err := json.NewDecoder(r.Body).Decode(&created); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatalf("unexpected: %s %s", r.Method, r.URL)
		}
		b, _ := json.Marshal(object{"type": "sync", "metadata": created})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
	})}
	if err := s.setup(ctx, q, true); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(d.Root, "lxc-"+uuid)
	if created.Driver != "dir" || created.Name != pool || created.Description != owner || created.Config["source"] != dir {
		t.Fatal(created)
	}
	if err := s.setup(ctx, q, false); err != nil {
		t.Fatal(err)
	}
	created.Config["source"] = t.TempDir()
	if s.setup(ctx, q, false) == nil {
		t.Fatal("foreign source accepted")
	}
	before := calls
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Fatal(err)
	}
	if s.setup(ctx, q, true) == nil {
		t.Fatal("symlink accepted")
	}
	s.Single = nil
	if check() == nil || s.setup(ctx, q, true) == nil || calls != before {
		t.Fatal("offline disk used")
	}
	if singleID(singlePrefix+"../../DATA") != "" {
		t.Fatal("invalid id")
	}
}
