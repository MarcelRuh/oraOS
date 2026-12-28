package sysexec

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// Never accept a device, mount point or cryptsetup flags from the browser.
var luksID = regexp.MustCompile("^luks-[a-f0-9]{11}-[a-f0-9]{12}$")
var openArgs = []string{"open", "--type", "luks2", "--disable-external-tokens", "--batch-mode", "--key-file=-"}

func luksArgs(args []string) bool {
	if len(args) == 2 && args[0] == "close" {
		return luksID.MatchString(args[1])
	}
	if len(args) != len(openArgs)+2 || !slices.Equal(args[:len(openArgs)], openArgs) || !luksID.MatchString(args[len(args)-1]) {
		return false
	}
	dev := args[len(openArgs)]
	_, err := ParseByID(dev)
	return err == nil || isPart(dev)
}
func LUKSOpen(dev, id, key string) (Cmd, error) {
	if key == "" || len(key) > 1024 || strings.ContainsAny(key, "\x00\r\n") {
		return Cmd{}, invalid("Ungültiger Schlüssel")
	}
	c, err := newCmd(Cryptsetup, 90*time.Second, append(slices.Clone(openArgs), dev, id)...)
	if err == nil {
		c.stdin = []byte(key)
	}
	return c, err
}
func LUKSClose(id string) (Cmd, error) { return newCmd(Cryptsetup, time.Minute, "close", id) }

func luksMountArgs(args []string) bool {
	if len(args) != 6 {
		return false
	}
	id := strings.TrimPrefix(args[5], ExternalRoot)
	return luksID.MatchString(id) && slices.Equal(args, []string{"-t", "ext4", "-o", "nosuid,nodev,noexec", "/dev/mapper/" + id, ExternalRoot + id})
}
func LUKSMount(id string) (Cmd, error) {
	if !luksID.MatchString(id) {
		return Cmd{}, invalid("Ungültiges LUKS-Ziel")
	}
	return newCmd(Mount, time.Minute, "-t", "ext4", "-o", "nosuid,nodev,noexec", "/dev/mapper/"+id, ExternalRoot+id)
}
