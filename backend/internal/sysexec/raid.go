package sysexec

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

const Mdadm Program = "mdadm"

var mdUUIDArg = regexp.MustCompile("^--uuid=[a-f0-9]{8}(:[a-f0-9]{8}){3}$")

// The create target is a new array name, never an existing physical device.
func mdTarget(hex string) string { return "/dev/md/ora-" + hex[:12] }
func mdUUID(id string) string {
	h := strings.ReplaceAll(id, "-", "")
	return h[:8] + ":" + h[8:16] + ":" + h[16:24] + ":" + h[24:]
}
func MDPath(id string) string {
	if !ValidUUID(id) {
		return ""
	}
	return ByIDDir + "md-uuid-" + mdUUID(id)
}
func MDCreate(id, level string, ids []string) (Cmd, error) {
	if !ValidUUID(id) {
		return Cmd{}, invalid("RAID-ID")
	}
	args := []string{"--create", mdTarget(strings.ReplaceAll(id, "-", "")), "--metadata=1.2", "--uuid=" + mdUUID(id), "--level=" + level, "--raid-devices=" + strconv.Itoa(len(ids)), "--run"}
	return newCmd(Mdadm, 5*time.Minute, append(args, ids...)...)
}

func validMDArgs(a []string) bool {
	n := len(a) - 7
	if n < 2 || n > 32 || a[0] != "--create" || a[2] != "--metadata=1.2" || !mdUUIDArg.MatchString(a[3]) ||
		a[1] != mdTarget(strings.ReplaceAll(a[3][7:], ":", "")) || a[5] != "--raid-devices="+strconv.Itoa(n) || a[6] != "--run" {
		return false
	}
	seen := map[string]bool{}
	for _, id := range a[7:] {
		if _, err := ParseByID(id); err != nil || seen[id] {
			return false
		}
		seen[id] = true
	}
	switch a[4] {
	case "--level=raid1":
		return n == 2
	case "--level=raid5":
		return n >= 3
	case "--level=raid6":
		return n >= 4
	case "--level=raid10":
		return n >= 4 && n%2 == 0
	}
	return false
}
func Mke2fsMD(id, fsid string) (Cmd, error) {
	if !ValidUUID(id) || !ValidUUID(fsid) {
		return Cmd{}, invalid("UUID")
	}
	return newCmd(Mke2fs, 15*time.Minute, "-t", "ext4", "-q", "-m", "1", "-U", fsid, MDPath(id))
}
