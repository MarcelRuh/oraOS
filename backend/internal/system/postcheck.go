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

	"oraos/internal/disks"
	"oraos/internal/sysexec"
)

// Report only outcomes, never raw hardware identifiers or command output.
type PostCheck struct {
	Version string      `json:"version"`
	At      int64       `json:"at"`
	Items   []CheckItem `json:"items"`
}
type CheckItem struct {
	ID      string   `json:"id"`
	State   string   `json:"state"`
	Reasons []string `json:"reasons,omitempty"`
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

// Identify already reads the pool status. Use that same snapshot for health
// and safety decisions instead of running zpool a second time.
func storageCheck(inv *disks.Inventory, err error) CheckItem {
	item := CheckItem{ID: "storage", State: "warning"}
	if err != nil || inv == nil {
		item.Reasons = []string{"inventory"}
		return item
	}
	item.Reasons = inv.CheckReasons()
	switch {
	case len(item.Reasons) > 0 || len(inv.Warnings) > 0:
		// Keep new, unclassified warnings visible without exposing raw output.
	case len(inv.Disks) == 0:
		item.State, item.Reasons = "unknown", []string{"no_disks"}
	default:
		item.State = "ok"
	}
	return item
}

// Check the installed version once after the listener started. A pending
// marker survives interruption. A warning never triggers a repair or reboot.
func (u *Updater) RunPostCheck(ctx context.Context, identify func(context.Context) (*disks.Inventory, error), web fs.FS) {
	u.mu.Lock()
	pending := u.postPending
	u.postPending = false
	u.mu.Unlock()
	if !pending {
		return
	}
	s := u.S
	report := &PostCheck{Version: s.Version}
	add := func(id, state string, reasons ...string) {
		report.Items = append(report.Items, CheckItem{ID: id, State: state, Reasons: reasons})
	}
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
	if identify != nil {
		sub, cancel := context.WithTimeout(ctx, 25*time.Second)
		report.Items = append(report.Items, storageCheck(identify(sub)))
		cancel()
	} else {
		add("storage", "unknown")
	}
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
		var reasons []string
		for _, code := range p.Advice {
			if code != "sd" {
				reasons = append(reasons, code)
			}
		}
		if isSet(p.PowerHistory) && !slices.Contains(reasons, "power") {
			reasons = append(reasons, "power")
		}
		if isSet(p.ThrottleHistory) && !slices.Contains(reasons, "heat") {
			reasons = append(reasons, "throttle")
		}
		if len(reasons) > 0 {
			state = "warning"
		} else if p.Temperature == nil || p.Undervoltage == nil || p.Throttled == nil {
			state = "unknown"
		}
		add("pi", state, reasons...)
	}
	add("web", checkWeb(web))
	if ctx.Err() != nil {
		return
	}
	report.At = time.Now().Unix()
	u.storePostCheck(report)
	u.set(func(st *UpdateStatus) { st.PostCheck = report })
}
