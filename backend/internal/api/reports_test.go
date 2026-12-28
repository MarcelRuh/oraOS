package api

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"oraos/internal/files"
	"oraos/internal/storage"
	"oraos/internal/store"
	"oraos/internal/tlsutil"
)

func TestReportsAdminAndPersistence(t *testing.T) {
	e := newEnv(t)
	const path = "/api/v1/system/reports"
	const fleet = "/api/v1/system/fleet"
	e.call("GET", path, nil, 401, nil)
	e.call("GET", fleet, nil, 401, nil)
	e.setup()
	e.srv.Files = &files.Service{Store: e.st, SystemRoot: t.TempDir()}
	e.srv.Folders = &files.FolderJobs{Files: e.srv.Files}
	var r systemReport
	e.call("GET", path, nil, 200, &r)
	if len(r.Disks) == 0 || len(r.Space) != 1 || len(r.Coverage) != 1 || r.Coverage[0].State != "missing" || !r.Preferences.Weekly {
		t.Fatalf("report %#v", r)
	}
	e.call("GET", fleet, nil, 200, nil)
	p := r.Preferences
	p.Weekly = false
	p.Slots["../../tmp"] = "bay"
	e.call("PUT", path, p, 400, nil)
	delete(p.Slots, "../../tmp")
	p.Slots["/dev/disk/by-id/ata-test"] = "Schacht 4"
	e.call("PUT", path, p, 200, nil)
	e.call("PUT", path, p, 409, nil)
	e.call("GET", path, nil, 200, &r)
	if r.Preferences.Weekly || len(r.Preferences.Slots) != 1 {
		t.Fatal(r.Preferences)
	}
	if err := e.srv.reportTick(t.Context()); err != nil {
		t.Fatal(err)
	}
	var h reportHistory
	if e.srv.readReport(t.Context(), historyKey, &h) != nil || len(h.Points) != 1 {
		t.Fatal(h)
	}
}

func TestReportsTrend(t *testing.T) {
	h := reportHistory{Points: map[string][]reportPoint{}}
	v := h.space("pool", 1000, 800, daySeconds)
	if v.Days != nil {
		t.Fatal(v)
	}
	h.space("pool", 1000, 799, daySeconds+4)
	h.space("pool", 1000, 700, 2*daySeconds+4)
	v = h.space("pool", 1000, 599, 3*daySeconds+4)
	if v.Samples != 3 || v.Days == nil || *v.Days != 6 {
		t.Fatal(v)
	}
	if v = h.space("pool", 2000, 1600, 4*daySeconds); v.Days != nil || v.Samples != 1 {
		t.Fatal(v)
	}
	for i := 5; i < 75; i++ {
		v = h.space("pool", 2000, 1600, int64(i*daySeconds))
	}
	if v.Samples != 30 || v.Days != nil {
		t.Fatal(v)
	}
}
func TestReportsBackupEvidence(t *testing.T) {
	h := reportHistory{Since: map[string]int64{}}
	now := int64(100 * daySeconds)
	r := systemReport{At: now, Preferences: reportPreferences{Alerts: true, Weekly: true}}
	p := files.FolderPlan{Enabled: true, Revision: "a", Paths: []string{"/pool/family"}}
	st := files.FolderStatus{BackupRevision: "older", BackupAt: now - 1, Last: "a restore"}
	r.folders(&h, []string{"/pool", "/pool/family2"}, p, st)
	if len(r.Coverage) != 3 || r.Coverage[0].State != "partial" || r.Coverage[1].State != "pending" || r.Coverage[2].State != "missing" {
		t.Fatal(r.Coverage)
	}
	r.At += 27 * 3600
	r.folders(&h, nil, p, st)
	if r.Coverage[3].State != "late" {
		t.Fatal(r.Coverage)
	}
	st.BackupRevision = "a"
	st.BackupAt = r.At
	r.folders(&h, nil, p, st)
	if r.Coverage[4].State != "done" {
		t.Fatal(r.Coverage)
	}
	var n int
	send := func(_, _, msg, _ string) {
		n++
		if strings.Contains(msg, "family") {
			t.Fatal("private path in notification")
		}
	}
	r.Disks = []reportDisk{{Health: "warning", Serial: "test-serial"}}
	r.messages(&h, send)
	r.Disks[0].Health = "ok"
	r.messages(&h, send)
	if len(h.WeeklyDisks) != 1 || h.WeeklyDisks[0].Health != "warning" {
		t.Fatal("weekly snapshot replaced before next run")
	}
	if n != 2 {
		t.Fatal(n)
	}
	r.At += daySeconds
	r.messages(&h, send)
	if n != 3 {
		t.Fatal(n)
	}
	r.At += 7 * daySeconds
	r.messages(&h, send)
	if n != 5 || h.WeeklyDisks[0].Health != "ok" {
		t.Fatal(n)
	}
}
func TestReportsFleetTLS(t *testing.T) {
	var calls atomic.Int32
	remote := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Method != "GET" {
			t.Error("unexpected credentials or method")
		}
		calls.Add(1)
		switch r.URL.Path {
		case "/api/v1/health":
			_, _ = w.Write([]byte(`{"status":"ok","uptimeSeconds":42}`))
		case "/api/v1/version":
			_, _ = w.Write([]byte(`{"version":"0.75.0"}`))
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer remote.Close()
	v := managedServer{Name: "Pi", Fingerprint: tlsutil.Fingerprint(remote.TLS.Certificates[0])}
	for _, addr := range []string{"127.0.0.1:443", "8.8.8.8:443", "169.254.169.254:443", "user@10.0.0.1:443", "10.0.0.1:22", "foo:443", "[::1]:443", "10.0.0.1:443/a"} {
		v.Address = addr
		if v.valid() {
			t.Fatal(addr)
		}
	}
	v.Address = "192.168.10.2:443"
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != v.Address {
			t.Error(addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, remote.Listener.Addr().String())
	}
	if out := v.probe(t.Context(), dial); out.State != "online" || out.Uptime != 42 || out.Version != "0.75.0" {
		t.Fatal(out)
	}
	v.Fingerprint = strings.Repeat("AB:", 31) + "AB"
	if out := v.probe(t.Context(), dial); out.State != "certificate" || calls.Load() != 2 {
		t.Fatal(out, calls.Load())
	}
}

func TestReportsNestedPool(t *testing.T) {
	e := newEnv(t)
	n := 0
	e.srv.Files = &files.Service{Store: e.st, SystemRoot: t.TempDir(), Datasets: func(ctx context.Context) ([]storage.Dataset, error) {
		n++
		return []storage.Dataset{{Name: "tank", Pool: "tank", Mountpoint: "/DATA/tank", UsedBytes: 20000, AvailableBytes: 80000}}, nil
	}}
	r, h, err := e.srv.collectReport(t.Context())
	if err != nil || len(r.Space) != 2 || r.Space[1].Name != "/DATA/tank" || n != 1 {
		t.Fatal(err, r.Space, n)
	}
	v := h.space("/DATA/tank", 100001, 76000, r.At+daySeconds)
	if v.Samples != 2 {
		t.Fatal("metadata drift reset the trend")
	}
}

func TestReportsAppBackup(t *testing.T) {
	e := cryptEnv(t)
	ctx := t.Context()
	if err := e.st.SetSetting(ctx, "backup.schedule", `{"revision":"r1","enabled":true}`); err != nil {
		t.Fatal(err)
	}
	h := reportHistory{Since: map[string]int64{}}
	now := time.Now().Unix() + 60
	add := func(id string) {
		if _, err := e.st.CreateApp(ctx, store.App{ID: id, Name: id, State: "running"}); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(name, state string) {
		t.Helper()
		r := systemReport{At: now}
		e.srv.coverage(ctx, &r, &h)
		for _, v := range r.Coverage {
			if v.Kind == "app" && v.Name == name && v.State == state {
				return
			}
		}
		t.Fatalf("%s expected %s, got %+v", name, state, r.Coverage)
	}
	set := func(raw string) {
		if err := e.st.SetSetting(ctx, "backup.status", strings.ReplaceAll(raw, "$time", strconv.FormatInt(now-1, 10))); err != nil {
			t.Fatal(err)
		}
	}
	add("photos")
	expect("photos", "pending")
	now += 2 * daySeconds
	add("new")
	expect("new", "pending")
	expect("photos", "late")
	set(`{"planRevision":"r1","lastRun":$time,"error":"destination unavailable"}`)
	expect("photos", "failed")
	set(`{"planRevision":"r1","lastRun":$time,"items":[{"app":"photos","ok":true},{"app":"new","ok":false}]}`)
	expect("photos", "done")
	expect("new", "failed")
	set(`{"planRevision":"old","lastRun":$time,"items":[{"app":"photos","ok":true}]}`)
	expect("photos", "late")
}
