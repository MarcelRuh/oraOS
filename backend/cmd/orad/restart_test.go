package main

import (
	"log/slog"
	"strings"
	"testing"

	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

func TestRestartSelf(t *testing.T) {
	cmd, err := sysexec.SystemctlUnit("restart", "orad")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		code int
		want string
	}{{0, ""}, {-1, "level=WARN"}, {1, "level=ERROR"}} {
		run := sysexectest.New().On(cmd, sysexectest.Response{ExitCode: tc.code})
		var out strings.Builder
		restartSelf(run, slog.New(slog.NewTextHandler(&out, nil)))
		if len(run.Calls()) != 1 || (tc.want == "" && out.Len() != 0) || !strings.Contains(out.String(), tc.want) {
			t.Errorf("systemctl exit %d: calls %v, log %q", tc.code, run.Calls(), out.String())
		}
	}
}
