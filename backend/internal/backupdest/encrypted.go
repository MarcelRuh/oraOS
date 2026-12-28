package backupdest

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"
)

var luksUUID = regexp.MustCompile("^CRYPT-LUKS2-[0-9a-fA-F]{32}-.+$")

// Check the actual filesystem pinned by the job, not a label or a mount path.
func Encrypted(f *os.File) bool {
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil {
		return false
	}
	uuid, err := os.ReadFile(fmt.Sprintf("/sys/dev/block/%d:%d/dm/uuid", unix.Major(st.Dev), unix.Minor(st.Dev)))
	return err == nil && luksUUID.MatchString(strings.TrimSpace(string(uuid)))
}
