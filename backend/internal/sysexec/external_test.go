package sysexec

import (
	"strings"
	"testing"
)

func TestExternalCommands(t *testing.T) {
	const id = "usb-a3456789abcd"
	for _, tc := range []struct{ fs, source string }{
		{"cifs", "//nas/Daten"}, {"nfs4", "host:/data"}, {"ext4", "/dev/disk/by-id/usb-Disk_XYZ-part1"},
	} {
		c, err := ExternalMount(id, tc.fs, tc.source)
		if err != nil || c.Class() != Change {
			t.Fatal(c, err)
		}
		if Authorize(t.Context(), c) == nil {
			t.Fatal("Ohne Freigabe")
		}
		args := c.Args()
		if tc.fs == "cifs" && !strings.Contains(args[3], ",file_mode=0600,dir_mode=0700,serverino,") {
			t.Fatal("SMB: private staging and stable file IDs required")
		}
		args[3] += ",exec"
		if classify(Mount, args) != Destroy {
			t.Fatal("Freie Optionen")
		}
	}
	for _, source := range []string{"/dev/sda1", "/DATA", "//nas/share,exec", "../bad"} {
		if _, err := ExternalMount(id, "ext4", source); err == nil {
			t.Fatal(source)
		}
	}
	if _, err := CloudService("../bad", true); err == nil {
		t.Fatal("Einheitenname")
	}
	if _, err := ExternalUnmount("../bad"); err == nil {
		t.Fatal("Pfad")
	}
}
