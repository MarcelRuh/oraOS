package sysexec

import (
	"slices"
	"testing"
	"time"
)

func TestDCMIReadOnly(t *testing.T) {
	c := DCMIPower()
	if c.Class() != ReadOnly || c.Program() != dcmiTool || !slices.Equal(c.Args(), []string{"-I", "open", "dcmi", "power", "reading"}) {
		t.Fatal(c)
	}
	for _, args := range [][]string{nil, {"-I", "lan", "dcmi", "power", "reading"}, {"-I", "open", "dcmi", "power", "reading", "extra"}} {
		if _, err := newCmd(dcmiTool, 4*time.Second, args...); err == nil || classify(dcmiTool, args) == ReadOnly {
			t.Fatal(args)
		}
	}
}
