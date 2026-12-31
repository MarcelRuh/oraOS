package sysexec

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func TestRaidCommands(t *testing.T) {
	const id = "12345678-1234-4567-89ab-123456789abc"
	for _, tc := range []struct {
		level string
		n     int
		ok    bool
	}{
		{"raid1", 1, false}, {"raid1", 2, true}, {"raid1", 3, false}, {"raid5", 2, false}, {"raid5", 3, true},
		{"raid6", 3, false}, {"raid6", 4, true}, {"raid10", 3, false}, {"raid10", 4, true}, {"raid10", 5, false}, {"raid0", 4, false}, {"raid5", 33, false},
	} {
		var ids []string
		for i := 0; i < tc.n; i++ {
			ids = append(ids, ByIDDir+fmt.Sprintf("ata-A%d", i))
		}
		c, err := MDCreate(id, tc.level, ids)
		if (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
		if !tc.ok {
			continue
		}
		if len(c.Devices()) != tc.n || c.Class() != Destroy || Authorize(context.Background(), c) == nil {
			t.Fatal(c)
		}
		b, _ := json.Marshal(c)
		var back Cmd
		if json.Unmarshal(b, &back) != nil || !back.Equal(c) {
			t.Fatal(c)
		}
		c.args[1] = "/dev/sda"
		if c.validate() == nil {
			t.Fatal("unrestricted device")
		}
	}
	for _, ids := range [][]string{{ByIDDir + "a", ByIDDir + "a"}, {"/dev/sda", ByIDDir + "b"}, {ByIDDir + "a-part1", ByIDDir + "b"}} {
		if _, err := MDCreate(id, "raid1", ids); err == nil {
			t.Fatal(ids)
		}
	}
}
