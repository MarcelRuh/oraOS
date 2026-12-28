package sysexec

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExternalLUKS(t *testing.T) {
	const id = "luks-01234567890-0123456789ab"
	const dev = "/dev/disk/by-id/usb-Disk_XYZ-part1"
	const key = "TEST-RECOVERY-PHRASE"
	check := func(cmd Cmd, err error) {
		t.Helper()
		if err != nil || cmd.Class() != Change || Authorize(t.Context(), cmd) == nil {
			t.Fatal(cmd, err)
		}
		data, err := json.Marshal(cmd)
		if err != nil || strings.Contains(cmd.String()+string(data), key) {
			t.Fatal("secret or serialization", err)
		}
		if cmd.prog != Umount && json.Unmarshal(data, new(Cmd)) == nil {
			t.Fatal("replay")
		}
	}
	check(LUKSOpen(dev, id, key))
	check(LUKSMount(id))
	check(ExternalUnmount(id))
	check(LUKSClose(id))
	for _, a := range [][3]string{{"/dev/sda", id, key}, {dev, "../../test", key}, {dev, id, ""}, {dev, id, "a\nb"}} {
		if _, err := LUKSOpen(a[0], a[1], a[2]); err == nil {
			t.Fatal("invalid")
		}
	}
	if _, err := newCmd(Cryptsetup, 0, "luksFormat", dev); err == nil {
		t.Fatal("format")
	}
}
