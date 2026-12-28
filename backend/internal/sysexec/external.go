package sysexec

import (
	"regexp"
	"strings"
	"time"
)

const ExternalRoot = "/mnt/oraos/"
const ExternalConfig = "/var/lib/oraos/external/"
const externalIDPattern = `[a-z][a-z0-9_-]{0,30}-[0-9a-f]{12}`

var (
	externalID = regexp.MustCompile("^" + externalIDPattern + "$")
	cloudUnit  = regexp.MustCompile(`^oraos-cloud@` + externalIDPattern + `\.service$`)
	smbSource  = regexp.MustCompile(`^//[a-zA-Z0-9][a-zA-Z0-9.-]*/[a-zA-Z0-9_][a-zA-Z0-9_. $-]*$`)
	nfsSource  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*:/([a-zA-Z0-9_.-]+/)*[a-zA-Z0-9_.-]*$`)
)

func externalTarget(target string) bool {
	id, ok := strings.CutPrefix(target, ExternalRoot)
	return ok && externalID.MatchString(id)
}

func externalOptions(id, fs, source string) string {
	const opts = "nosuid,nodev,noexec"
	if strings.Contains(source, "..") || len(source) > 512 {
		return ""
	}
	switch fs {
	case "cifs":
		if smbSource.MatchString(source) {
			return opts + ",vers=3,file_mode=0600,dir_mode=0700,serverino,credentials=" + ExternalConfig + id + "/smb"
		}
	case "nfs4":
		if nfsSource.MatchString(source) {
			return opts + ",retry=0"
		}
	case "ext4", "exfat", "xfs", "vfat", "ntfs3":
		if _, err := ParseByID(source); err == nil || isPart(source) {
			return opts
		}
	}
	return ""
}

func externalMountArgs(args []string) bool {
	if len(args) != 6 || args[0] != "-t" || args[2] != "-o" || !externalTarget(args[5]) {
		return false
	}
	opts := externalOptions(strings.TrimPrefix(args[5], ExternalRoot), args[1], args[4])
	return opts != "" && args[3] == opts
}

func ExternalMount(id, fs, source string) (Cmd, error) {
	opts := externalOptions(id, fs, source)
	if !externalID.MatchString(id) || opts == "" {
		return Cmd{}, invalid("Ungültiges externes Laufwerk")
	}
	return newCmd(Mount, 45*time.Second, "-t", fs, "-o", opts, source, ExternalRoot+id)
}

func ExternalUnmount(id string) (Cmd, error) {
	if !externalID.MatchString(id) {
		return Cmd{}, invalid("Ungültiger Einhängepunkt")
	}
	return newCmd(Umount, 30*time.Second, "--", ExternalRoot+id)
}

func CloudService(id string, start bool) (Cmd, error) {
	if !externalID.MatchString(id) {
		return Cmd{}, invalid("Ungültiger Cloud-Speicher")
	}
	action := "stop"
	if start {
		action = "start"
	}
	return newCmd(Systemctl, 60*time.Second, action, "oraos-cloud@"+id+".service")
}

// Das WebDAV-Passwort darf weder im Prozessnamen noch im Protokoll stehen.
func Obscure(password string) Cmd {
	c := mustCmd(Rclone, 10*time.Second, "obscure", "-")
	c.stdin = []byte(password + "\n")
	return c
}
