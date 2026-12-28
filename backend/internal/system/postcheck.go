package system

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"oraos/internal/sysexec"
	"oraos/internal/zfs"
)

// Report only outcomes, never raw hardware identifiers or command output.
type PostCheck struct {
	Version string      `json:"version"`
	At      int64       `json:"at"`
	Items   []CheckItem `json:"items"`
}
type CheckItem struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

const checkFile = "post-check.json"

func (u *Updater) storePostCheck(p *PostCheck) {
	b, err := json.Marshal(p)
	if err == nil {
		err = writeProof(filepath.Join(u.Dir, checkFile), b)
	}
	if err != nil {
		u.S.log().Warn("Updateprüfung nicht speicherbar", "err", err)
	}
}
func (u *Updater) loadPostCheck() {
	if u.postPending {
		return
	}
	b, err := os.ReadFile(filepath.Join(u.Dir, checkFile))
	var p PostCheck
	if err != nil || json.Unmarshal(b, &p) != nil || p.Version != u.S.Version {
		return
	}
	if p.At == 0 {
		u.postPending = true
		return
	}
	u.st.PostCheck = &p
}

var webAssets = regexp.MustCompile(`(?:src|href)="(/assets/[^"]+\.(?:js|css))"`)

func checkWeb(web fs.FS) string {
	if web == nil {
		return "unknown"
	}
	b, err := fs.ReadFile(web, "index.html")
	if err != nil {
		return "warning"
	}
	script := false
	for _, m := range webAssets.FindAllSubmatch(b, -1) {
		name := strings.TrimPrefix(string(m[1]), "/")
		f, err := fs.Stat(web, name)
		if err != nil || !f.Mode().IsRegular() || f.Size() == 0 {
			return "warning"
		}
		script = script || strings.HasSuffix(name, ".js")
	}
	if !script {
		return "warning"
	}
	return "ok"
}

// Check the installed version once after the listener started. A pending
// marker survives interruption. A warning never triggers a repair or reboot.
func (u *Updater) RunPostCheck(ctx context.Context, storage func(context.Context) string, web fs.FS) {
	u.mu.Lock()
	pending := u.postPending
	u.postPending = false
	u.mu.Unlock()
	if !pending {
		return
	}
	s := u.S
	report := &PostCheck{Version: s.Version}
	add := func(id, state string) { report.Items = append(report.Items, CheckItem{id, state}) }
	result := func(ok bool) string {
		if ok {
			return "ok"
		}
		return "warning"
	}
	if s.Store != nil {
		_, _, err := s.Store.Setting(ctx, SettingWizardDone)
		add("database", result(err == nil))
	} else {
		add("database", "unknown")
	}
	health := "unknown"
	if storage != nil {
		sub, cancel := context.WithTimeout(ctx, 25*time.Second)
		health = storage(sub)
		if health == "ok" && s.Run != nil {
			res, err := s.Run.Run(sub, sysexec.ZpoolStatusJSON())
			pools, parseErr := zfs.ParseStatus(res.Stdout)
			if err != nil || parseErr != nil {
				health = "warning"
			}
			for _, pool := range pools {
				if pool.State != "ONLINE" || pool.ErrorCount != 0 {
					health = "warning"
				}
			}
		}
		cancel()
	}
	add("storage", health)
	if s.Run != nil {
		sub, cancel := context.WithTimeout(ctx, 12*time.Second)
		r, err := s.Run.Run(sub, sysexec.DockerVersion())
		cancel()
		add("docker", result(err == nil && len(strings.TrimSpace(string(r.Stdout))) > 0))
	} else {
		add("docker", "unknown")
	}
	if p := s.PiStatus(); p.Pi {
		state := "ok"
		// An idle SD card is a recommendation, not a failed check.
		if slices.ContainsFunc(p.Advice, func(a string) bool { return a != "sd" }) || isSet(p.PowerHistory) || isSet(p.ThrottleHistory) {
			state = "warning"
		} else if p.Temperature == nil || p.Undervoltage == nil || p.Throttled == nil {
			state = "unknown"
		}
		add("pi", state)
	}
	add("web", checkWeb(web))
	if ctx.Err() != nil {
		return
	}
	report.At = time.Now().Unix()
	u.storePostCheck(report)
	u.set(func(st *UpdateStatus) { st.PostCheck = report })
}
