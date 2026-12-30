package sysexec

import (
	"slices"
	"time"
)

const (
	SingleRoot          = "/srv/oraos-disk"
	SingleStage         = SingleRoot + "/.oraos/.incoming"
	SingleData          = SingleRoot + "/.oraos/Data"
	ReturnDir           = "/.oraos-return"
	ReturnStage         = ReturnDir + "/.incoming"
	dataCopy    Program = "rsync"
)

// Mke2fsSingle is destructive. A single -F allows an unpartitioned whole
// device, never the second -F that would override the mounted-device check.
func Mke2fsSingle(id, uuid string) (Cmd, error) {
	if _, err := ParseByID(id); err != nil {
		return Cmd{}, err
	}
	if !ValidUUID(uuid) {
		return Cmd{}, invalid("UUID")
	}
	return newCmd(Mke2fs, 15*time.Minute, "-t", "ext4", "-F", "-q", "-m", "1", "-L", "oraos-data", "-U", uuid, id)
}

func dataArgs(verify, back bool) []string {
	a := []string{"-aHAXSx", "--numeric-ids"}
	if verify {
		// A read-only second pass. Also report files that only exist at the destination.
		a = append(a, "--dry-run", "--checksum", "--itemize-changes", "--delete")
	}
	if back {
		return append(a, "--", SingleData+"/", ReturnStage+"/")
	}
	return append(a, "--", "/DATA/", SingleStage+"/")
}

func CopySystemData(verify bool) Cmd {
	return mustCmd(dataCopy, 24*time.Hour, dataArgs(verify, false)...)
}

func ReturnSystemData(verify bool) Cmd {
	return mustCmd(dataCopy, 24*time.Hour, dataArgs(verify, true)...)
}

func validDataArgs(args []string) bool {
	for _, back := range []bool{false, true} {
		if slices.Equal(args, dataArgs(false, back)) || slices.Equal(args, dataArgs(true, back)) {
			return true
		}
	}
	return false
}
