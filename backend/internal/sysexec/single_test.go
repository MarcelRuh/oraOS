package sysexec

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestSingleCommands(t *testing.T) {
	for _, verify := range []bool{false, true} {
		c := CopySystemData(verify)
		if slices.Contains(c.Args(), "--dry-run") != verify || slices.Contains(c.Args(), "--delete") != verify || slices.Contains(c.Args(), "--checksum") != verify {
			t.Fatal(c)
		}
		b, _ := json.Marshal(c)
		var d Cmd
		if json.Unmarshal(b, &d) == nil {
			t.Fatal("accepted persisted migration command")
		}
	}
	if _, err := newCmd(dataCopy, time.Hour, "--delete", "/DATA/", SingleStage+"/"); err == nil {
		t.Fatal("destructive rsync accepted")
	}
	if _, err := Mke2fsSingle("/dev/sdb", "bad"); err == nil {
		t.Fatal("unsafe device accepted")
	}
}
