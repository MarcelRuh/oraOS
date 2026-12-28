package sysexec

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// An archive supplies neither the executable nor the Docker options.
// Keep this allowlist in sync with the shipped single-service templates.
var trialApps = map[string]struct{ binary, port string }{
	"radarr":   {"/app/radarr/bin/Radarr", "7878"},
	"sonarr":   {"/app/sonarr/bin/Sonarr", "8989"},
	"prowlarr": {"/app/prowlarr/bin/Prowlarr", "9696"},
}

const trialPrefix = "type=bind,src="
const trialSuffix = ",dst=/config,bind-recursive=disabled"

var fullID = regexp.MustCompile("^[0-9a-f]{64}$")

func trialArgs(app, dir string) []string {
	a, ok := trialApps[app]
	if !ok || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !strings.HasSuffix(dir, "/.oraos-restore-test/data/config") || strings.ContainsAny(dir, ",\"\r\n\x00") {
		return nil
	}
	return []string{"run", "--detach", "--rm", "--pull=never", "--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--user=65532:65532", "--pids-limit=128", "--memory=512m", "--cpus=1", "--stop-timeout=3", "--log-driver=none", "--tmpfs=/tmp:rw,nosuid,nodev,size=64m", "--env=HOME=/config", "--mount", trialPrefix + dir + trialSuffix, "--entrypoint=/usr/bin/timeout", "lscr.io/linuxserver/" + app + ":latest", "-s", "KILL", "120", a.binary, "-nobrowser", "-data=/config"}
}
func trialProbe(app, id string) []string {
	a, ok := trialApps[app]
	if !ok || !fullID.MatchString(id) {
		return nil
	}
	return []string{"exec", id, "/usr/bin/curl", "--disable", "--silent", "--fail", "--max-time", "2", "--max-filesize", "32768", "--write-out", " http=%{http_code}", "http://127.0.0.1:" + a.port + "/ping"}
}
func TrialStart(app, dir string) (Cmd, error) {
	args := trialArgs(app, dir)
	if args == nil {
		return Cmd{}, fmt.Errorf("kein Startprofil")
	}
	return newCmd(Docker, 30*time.Second, args...)
}
func TrialProbe(app, id string) (Cmd, error) {
	args := trialProbe(app, id)
	if args == nil {
		return Cmd{}, fmt.Errorf("kein Prüfprofil")
	}
	return newCmd(Docker, 6*time.Second, args...)
}
func trialChange(args []string) bool {
	if len(args) < 2 {
		return false
	}
	if args[0] == "exec" {
		for app := range trialApps {
			if slices.Equal(args, trialProbe(app, args[1])) {
				return true
			}
		}
	}
	if args[0] == "run" && len(args) > 17 {
		dir := strings.TrimSuffix(strings.TrimPrefix(args[17], trialPrefix), trialSuffix)
		for app := range trialApps {
			if slices.Equal(args, trialArgs(app, dir)) {
				return true
			}
		}
	}
	return false
}
