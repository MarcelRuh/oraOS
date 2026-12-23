package lxc

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestUsageCounters(t *testing.T) {
	s := New(nil, nil, nil, false)
	cfg := fields{managed: "true", "security.privileged": "false", "user.oraos.template": "alpine"}
	nic := func(rx, tx int64) object { return object{"counters": object{"bytes_received": rx, "bytes_sent": tx}} }
	state := object{
		"pid": 251, "cpu": object{"usage": 0}, "memory": object{"usage": 0},
		"network": object{"eth0": nic(100, 50), "lan0": nic(20, 30), "lo": nic(400, 400), "guest": nic(800, 800)},
	}
	running := object{"name": "web", "type": "container", "status": "Running", "config": cfg, "state": state}
	instances := []object{
		running, {"name": "aus", "type": "container", "status": "Stopped", "config": cfg, "state": state},
		{"name": "fremd", "type": "container", "status": "Running", "state": state},
		{"name": "vm", "type": "virtual-machine", "config": cfg, "status": "Running"},
	}
	s.http = &http.Client{Transport: stageTransport(func(r *http.Request) (*http.Response, error) {
		var meta any
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /1.0/projects/oraos":
			meta = object{"description": owner, "config": fields{"features.images": "true", "features.profiles": "true", "features.storage.volumes": "true"}}
		case "GET /1.0/instances?recursion=2&project=oraos":
			meta = instances
		default:
			t.Fatalf("unerwartete Abfrage: %v", r.URL)
		}
		b, err := json.Marshal(object{"type": "sync", "metadata": meta})
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})}
	live := func() Usage {
		t.Helper()
		rows, err := s.Usage(t.Context())
		if err != nil || len(rows) != 2 || rows[0] != (Usage{Name: "aus", State: "Stopped", Template: "alpine"}) || rows[1].Name != "web" {
			t.Fatalf("Einträge: %+v, %v", rows, err)
		}
		return rows[1]
	}
	if v := live(); !v.CPUPending || v.CPUPercent != nil || v.MemoryBytes == nil || *v.MemoryBytes != 0 || v.RxBytes == nil || *v.RxBytes != 100 || v.TxBytes == nil || *v.TxBytes != 50 {
		t.Fatalf("Privat: %+v", v)
	}
	running["devices"] = devices{"lan0": {"nictype": "routed"}}
	if v := live(); v.RxBytes == nil || *v.RxBytes != 120 || v.TxBytes == nil || *v.TxBytes != 80 {
		t.Fatalf("Heimnetz: %+v", v)
	}
	hist, err := s.HistorySample(t.Context())
	if err != nil || len(hist) != 2 || !hist[1].CPUPending || hist[1].MemoryBytes == nil || hist[1].RxBytes != nil || hist[1].ReadBytes != nil {
		t.Fatal(hist, err)
	}
	state["network"] = object{"eth0": nic(100, 50)}
	state["memory"] = object{"usage": -1}
	delete(state, "cpu")
	if v := live(); v.CPUPending || v.CPUPercent != nil || v.MemoryBytes != nil || v.RxBytes != nil || v.TxBytes != nil {
		t.Fatalf("Unvollständige Messung: %+v", v)
	}
}

func TestUsageIntervals(t *testing.T) {
	s := New(nil, nil, nil, false)
	now := time.Now()
	all := []instance{{Name: "eins", Status: "Running", Config: fields{"volatile.uuid": "orig"}}}
	x := &all[0]
	x.State.PID = 13
	x.State.CPU.Usage = new(int64)
	hist := func(at time.Time) *float64 { return s.historyCPU.measure(all, at, 6*time.Minute)[x.Name].percent }
	if hist(now) != nil {
		t.Fatal("Erste Probe")
	}
	live := func(seconds int) Container { return s.usage(all, now.Add(time.Duration(seconds)*time.Second))[0] }
	live(0)
	*x.State.CPU.Usage = int64(time.Second)
	if v := live(2); v.CPU != 50 || v.CPUPending {
		t.Fatal(v)
	}
	if v := live(4); v.CPU != 0 || v.CPUPending || v.CPUUnavailable || !v.RAMUnavailable {
		t.Fatal(v)
	}
	*x.State.CPU.Usage = int64(30 * time.Second)
	if p := hist(now.Add(5 * time.Minute)); p == nil || *p != 10 {
		t.Fatal("Verlauf durch Live-Messung beeinflusst", p)
	}
	if v := live(300); !v.CPUPending {
		t.Fatal("lange Pause", v)
	}
	x.State.PID++
	if v := live(302); !v.CPUPending {
		t.Fatal("Neustart", v)
	}
	x.Config["volatile.uuid"] = "kopie"
	if v := live(304); !v.CPUPending {
		t.Fatal("namensgleicher Ersatz", v)
	}
	*x.State.CPU.Usage = 0
	if v := live(306); !v.CPUPending {
		t.Fatal("zurückgesetzter Zähler", v)
	}
	*x.State.CPU.Usage = -1
	if v := live(308); !v.CPUUnavailable || v.CPUPending {
		t.Fatal("ungültiger Zähler", v)
	}
}

func TestIOBytes(t *testing.T) {
	for _, tc := range []struct {
		name, data  string
		read, write uint64
		ok          bool
	}{
		{"zwei Geräte", "8:0 wbytes=10 rios=7 rbytes=3\n8:1 rbytes=6 wbytes=12\n", 9, 22, true},
		{"Leerlauf", "8:0 rbytes=0 wbytes=0", 0, 0, true},
		{"leer", "", 0, 0, false},
		{"unvollständig", "8:0 rbytes=5 wbytes=4\n8:1 rbytes=9", 0, 0, false},
		{"doppelt", "8:0 rbytes=5 wbytes=4 rbytes=9", 0, 0, false},
		{"negativ", "8:0 rbytes=-1 wbytes=4", 0, 0, false},
		{"Überlauf", "8:0 rbytes=18446744073709551615 wbytes=1\n8:1 rbytes=1 wbytes=0", 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, w := ioBytes(tc.data)
			if (r != nil) != tc.ok || (w != nil) != tc.ok || tc.ok && (*r != tc.read || *w != tc.write) {
				t.Fatalf("gelesen %v, geschrieben %v", r, w)
			}
		})
	}
}
