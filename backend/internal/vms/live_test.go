package vms

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"oraos/internal/svc"
)

func TestWaitLive(t *testing.T) {
	gone := svc.Conflict("vm_changed", "weg")
	for name, tt := range map[string]struct {
		jobs []string
		want string
	}{
		"fertig":      {[]string{`[{"id":"oraos-backup-0","status":"running"},{"id":"fremd","status":"running"}]`, `[{"id":"oraos-backup-0","status":"concluded"}]`}, ""},
		"fehler":      {[]string{`[{"id":"oraos-backup-0","status":"concluded","error":"No space left"}]`}, "No space left"},
		"verschwand":  {[]string{`[]`}, errLiveGone.Error()},
		"vm beendete": {nil, "weg"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, err := os.MkdirTemp("/tmp", "ovm")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(dir)
			l, err := net.Listen("unix", dir+"/qmp")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			var n atomic.Int64
			go func() {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					if tt.jobs == nil {
						c.Close()
						continue
					}
					fmt.Fprintln(c, `{"QMP":{}}`)
					dec := json.NewDecoder(c)
					var raw json.RawMessage
					for dec.Decode(&raw) == nil {
						if strings.Contains(string(raw), "query-jobs") {
							i := min(int(n.Add(1))-1, len(tt.jobs)-1)
							fmt.Fprintln(c, `{"event":"JOB_STATUS_CHANGE"}`)
							fmt.Fprintln(c, `{"return":`+tt.jobs[i]+`}`)
						} else {
							fmt.Fprintln(c, `{"return":{}}`)
						}
					}
					_ = c.Close()
				}
			}()
			err = waitLive(t.Context(), dir+"/qmp", 1, func() error { return gone })
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("%v, erwartet %q", err, tt.want)
			}
		})
	}
}
