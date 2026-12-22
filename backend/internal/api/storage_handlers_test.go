package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

// Rate und Restzeit stehen nur in der Antwort, wenn sie verlässlich sind;
// sonst fehlen die Felder ganz (nie 0).
func TestPoolsScanRate(t *testing.T) {
	t.Parallel()
	const running = `"start_time":1766100000,"end_time":0,"to_examine":209715200000,"examined":180000000000,"skipped":0,"errors":0,
		"pass_start":1766100000,"scrub_spent_paused":0,"issued_bytes_per_scan":104857600000,"issued":104857600000`
	for _, tc := range []struct {
		name          string
		scan          string
		rate, seconds any // nil = Feld fehlt
	}{
		{"Prüfung läuft", `"function":"SCRUB","state":"SCANNING","processed":0,"scrub_pause":0,` + running, 104857600.0, 1000.0},
		{"Wiederherstellung läuft", `"function":"RESILVER","state":"SCANNING","processed":4096,"scrub_pause":0,` + running, 104857600.0, 1000.0},
		{"Wiederherstellung ohne Schätzung", `"function":"RESILVER","state":"SCANNING","processed":0,"scrub_pause":0,` + running, 104857600.0, nil},
		{"angehalten", `"function":"SCRUB","state":"SCANNING","processed":0,"scrub_pause":1766100500,` + running, nil, nil},
		{"fertig", `"function":"SCRUB","state":"FINISHED","processed":0,"scrub_pause":0,` + running, nil, nil},
		{"ohne Zähler", `"function":"SCRUB","state":"SCANNING","start_time":1766100000,"to_examine":1000,"examined":400`, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			run := sysexectest.New().
				OnFile(sysexec.ZpoolListJSON(), "../zfs/testdata/list_pools.json").
				On(sysexec.ZpoolStatusJSON(), sysexectest.Response{Stdout: []byte(
					`{"output_version":{},"pools":{"tank":{"name":"tank","state":"ONLINE","scan_stats":{` + tc.scan + `},"vdevs":{}}}}`)}).
				On(sysexec.ZfsListAll(), sysexectest.Response{ExitCode: 1})
			s := New(Deps{
				Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
				Run: run,
				Now: func() time.Time { return time.Unix(1766101000, 0) },
			})
			rec := httptest.NewRecorder()
			s.handlePools(rec, httptest.NewRequest(http.MethodGet, "/api/v1/pools", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("Status = %d: %s", rec.Code, rec.Body)
			}
			var body struct {
				Pools []struct {
					Scan map[string]any `json:"scan"`
				} `json:"pools"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if len(body.Pools) != 1 || body.Pools[0].Scan == nil {
				t.Fatalf("Scan fehlt: %s", rec.Body)
			}
			for key, want := range map[string]any{"bytesPerSecond": tc.rate, "remainingSeconds": tc.seconds} {
				if got, ok := body.Pools[0].Scan[key]; ok != (want != nil) || got != want {
					t.Errorf("%s = %v (vorhanden: %v), erwartet %v", key, got, ok, want)
				}
			}
		})
	}
}
