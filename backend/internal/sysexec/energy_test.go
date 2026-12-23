package sysexec

import "testing"

func TestEnergyCommands(t *testing.T) {
	const disk = "/dev/disk/by-id/ata-SATA_X"
	for _, tc := range []struct {
		p    Program
		args []string
		want Class
	}{
		{Ethtool, []string{"-s", "enp0s3", "wol", "g"}, Change},
		{Ethtool, []string{"-s", "enp0s3", "wol", "d"}, Change},
		{Ethtool, []string{"-s", "-h", "wol", "d"}, Destroy},
		{Ethtool, []string{"-s", "lo", "wol", "g"}, Destroy},
		{Ethtool, []string{"-s", "enp0s3", "wol", "g", "autoneg", "off"}, Destroy},
		{Hdparm, []string{"-S", "240", disk}, Change},
		{Hdparm, []string{"-S", "1", disk}, Destroy},
		{Hdparm, []string{"-S", "120", "/dev/sda"}, Destroy},
		{Hdparm, []string{"-S", "120", disk, "-y"}, Destroy},
	} {
		if got := classify(tc.p, tc.args); got != tc.want {
			t.Errorf("%v %v: %v", tc.p, tc.args, got)
		}
	}
}
