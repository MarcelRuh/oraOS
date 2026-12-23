package sysexec

import (
	"encoding/json"
	"testing"
)

func TestCheckIPv4(t *testing.T) {
	c, err := CheckIPv4("bond0.20", "192.168.178.253")
	if err != nil || c.Class() != ReadOnly || c.Program() != arpProbe {
		t.Fatal(c, err)
	}
	for _, v := range [][2]string{{"-i", "192.168.1.1"}, {"lo", "192.168.1.1"}, {"a/b", "192.168.1.1"}, {"eth0", "--help"}, {"eth0", "127.0.0.1"}, {"eth0", "::1"}, {"eth0", "192.168.1.1/24"}} {
		if _, err := CheckIPv4(v[0], v[1]); err == nil {
			t.Errorf("ungültige Prüfung akzeptiert %v", v)
		}
	}
	for i := range c.args {
		bad := c
		bad.args = c.Args()
		bad.args[i] = "--help"
		data, err := json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		var decoded Cmd
		if bad.Class() == ReadOnly || json.Unmarshal(data, &decoded) == nil {
			t.Fatalf("Manipuliertes Argument %d akzeptiert", i)
		}
	}
}
