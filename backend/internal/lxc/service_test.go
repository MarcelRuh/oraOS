package lxc

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLimitsAndNetwork(t *testing.T) {
	q := Request{Cores: 1, Memory: 128, Disk: 2, Pool: "tank", Network: "nat", IP: "10.77.70.254", Daily: true, Auto: true}
	valid := func(r Request) bool { return r.validate([]string{"local", "tank"}, []string{"lan0"}, nil) == nil }
	if !valid(q) {
		t.Fatal(q)
	}
	for _, change := range []func(*Request){
		func(r *Request) { r.Cores = 0 }, func(r *Request) { r.Memory = 127 }, func(r *Request) { r.Disk = 1 }, func(r *Request) { r.Pool = "local" },
		func(r *Request) { r.Network = "lan0" }, func(r *Request) { r.IP = "10.77.70.1" }, func(r *Request) { r.IP = "10.77.70.255" },
		func(r *Request) { r.IP = "192.168.1.1" }, func(r *Request) { r.IP = "::1" }, func(r *Request) { r.IP = ""; r.Network = "docker0" },
	} {
		bad := q
		change(&bad)
		if valid(bad) {
			t.Errorf("Angaben akzeptiert: %+v", bad)
		}
	}
	var x = instance{Name: "gast", Type: "container", Config: fields{}, Devices: devices{}}
	q.spec(x.Config, x.Devices)
	v := x.view()
	if !x.owned() || x.Config["security.nesting"] != "false" || x.Config["security.idmap.isolated"] != "true" || v.Disk != 2 || v.Memory != 128 || v.Cores != 1 || v.IP != q.IP || v.Network != "nat" || !v.Auto || !v.Daily {
		t.Fatal(x)
	}
	resetNetwork(x.Devices, x.Config)
	if v = x.view(); v.IP != "" || v.Auto || v.Daily {
		t.Fatal(v)
	}
	q.Network = "lan0"
	q.IP = ""
	q.Pool = "local"
	q.Disk = 0
	q.spec(x.Config, x.Devices)
	if v = x.view(); !valid(q) || v.Network != "lan0" || v.Pool != "local" || v.Disk != 0 {
		t.Fatal(v)
	}
	x.Config["security.privileged"] = "true"
	if x.owned() {
		t.Fatal("Privilegierter Container übernommen")
	}
}

func TestConfirmBoundOnce(t *testing.T) {
	s := New(nil, nil, nil, false)
	for action := range warnings {
		q := Request{Action: action, Name: "gast", Target: "stand"}
		if _, err := s.confirm(q, 11, "id"); err == nil {
			t.Fatal(action)
		}
		preview := func() {
			q.Preview = true
			q.Confirm = ""
			r, err := s.confirm(q, 11, "id")
			if err != nil || r.OK || r.Confirm == "" || r.Warning == "" {
				t.Fatal(action, r, err)
			}
			q.Preview = false
			q.Confirm = r.Confirm
		}
		preview()
		if _, err := s.confirm(q, 12, "id"); err == nil {
			t.Fatal("andere Sitzung")
		}
		if _, err := s.confirm(q, 11, "neu"); err == nil {
			t.Fatal("anderer Container")
		}
		preview()
		other := q
		other.Target = "zweiter"
		if _, err := s.confirm(other, 11, "id"); err == nil {
			t.Fatal("anderes Ziel")
		}
		preview()
		if result, err := s.confirm(q, 11, "id"); err != nil || !result.OK {
			t.Fatal(action, err)
		}
		if _, err := s.confirm(q, 11, "id"); err == nil {
			t.Fatal("wiederholte Bestätigung")
		}
	}
}

func TestUsage(t *testing.T) {
	s := New(nil, nil, nil, false)
	now := time.Now()
	v := []instance{{Name: "eins", Status: "Running"}}
	v[0].State.Memory.Usage = new(int64(128))
	v[0].State.CPU.Usage = new(int64)
	if c := s.usage(v, now)[0]; !c.CPUPending || c.CPU != 0 || c.RAM != 128 {
		t.Fatal(c)
	}
	*v[0].State.CPU.Usage = int64(3 * time.Second)
	if c := s.usage(v, now.Add(2*time.Second))[0]; c.CPUPending || c.CPU != 150 {
		t.Fatal(c)
	}
	v[0].Status = "Stopped"
	if c := s.usage(v, now.Add(3*time.Second))[0]; c.CPUPending || c.CPU != 0 || c.RAM != 0 {
		t.Fatal(c)
	}
}

func TestRetention(t *testing.T) {
	now := time.Date(2026, 1, 1, 3, 0, 0, 0, time.FixedZone("Test", 3600))
	x := instance{Name: "eins", Config: fields{"volatile.uuid": "neu"}}
	var history []manifest
	for i := range 10 {
		m := manifest{Backup: Backup{ID: fmt.Sprint(i), Name: "eins", Created: now.AddDate(0, 0, -1-i)}, Auto: i != 7, Instance: "neu"}
		if i == 8 {
			m.Instance = "alt"
		}
		history = append(history, m)
	}
	if old, due := retention(history, x, now); !due || !slices.Equal(old, []string{"6", "9"}) {
		t.Fatal(old, due)
	}
	history[0].Created = now.Add(-3 * time.Hour).UTC()
	if old, due := retention(history, x, now); due || len(old) != 0 {
		t.Fatal(old, due)
	}
}

func TestCorruptBackup(t *testing.T) {
	s := New(nil, nil, nil, false)
	s.dir = t.TempDir()
	id := token()
	dir := filepath.Join(s.dir, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(manifest{Backup: Backup{ID: id, Name: "eins", Size: 3}, Pool: "oraos-local", SHA256: strings.Repeat("0", 64)})
	for name, data := range map[string][]byte{"info.json": b, "backup.tar.gz": []byte("bad")} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.manifest("../" + id); err == nil {
		t.Fatal("Pfad angenommen")
	}
	_, run, err := s.prepareBackup(t.Context(), Request{Action: "restore", Name: id, Target: "zwei"})
	if err != nil {
		t.Fatal(err)
	}
	s.http = nil // Fehler muss vor jedem Importversuch erkannt werden.
	if err = run(); err == nil {
		t.Fatal("beschädigtes Archiv angenommen")
	}
}

type foreignProject struct{ t *testing.T }

func (m foreignProject) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != "GET" || r.URL.Path != "/1.0/projects/oraos" {
		m.t.Errorf("unerwartete Anfrage %s %s", r.Method, r.URL)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"type":"sync","metadata":{"name":"oraos","description":"fremd"}}`))}, nil
}

func TestNoTakeover(t *testing.T) {
	s := New(nil, nil, nil, false)
	s.http = &http.Client{Transport: foreignProject{t}}
	if err := s.project(t.Context(), true); err == nil {
		t.Fatal("Fremdes Projekt übernommen")
	}
	for _, q := range []Request{{Action: "delete", Name: "../gast"}, {Action: "create", Name: "gast", Template: "https://example.invalid"}, {Action: "delete-template", Name: "debian"}} {
		if _, _, err := s.prepare(t.Context(), q); err == nil {
			t.Fatal(q)
		}
	}
}
