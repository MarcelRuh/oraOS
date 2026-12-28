package sysexec

import (
	"strings"
	"testing"
)

func TestTrialCommands(t *testing.T) {
	dir := "/DATA/AppData/.oraos-restore-test/data/config"
	for app := range trialApps {
		cmd, e := TrialStart(app, dir)
		if e != nil || cmd.Class() != Change {
			t.Fatal(e)
		}
		if classify(Docker, append(cmd.args, "--extra")) != Destroy {
			t.Fatal("extra argument")
		}
		for _, param := range []string{"--network=none", "--read-only", "--cap-drop=ALL", "--pull=never"} {
			if !strings.Contains(strings.Join(cmd.args, " "), param) {
				t.Fatal(param)
			}
		}
		stop, err := ContainerAction(strings.Repeat("a", 64), "stop")
		if err != nil || stop.Class() != Change {
			t.Fatal(err)
		}
		probe, e := TrialProbe(app, strings.Repeat("a", 64))
		if e != nil || probe.Class() != Change {
			t.Fatal(e)
		}
	}
	if _, e := TrialStart("custom", dir); e == nil {
		t.Fatal("custom")
	}
	if _, e := TrialStart("radarr", "/etc"); e == nil {
		t.Fatal("invalid source")
	}
	if _, e := TrialProbe("sonarr", "usercontainer"); e == nil {
		t.Fatal("invalid id")
	}
	if ZpoolDiscover().Class() != ReadOnly || classify(Zpool, []string{"import", "other"}) != Destroy {
		t.Fatal("discovery")
	}
}
