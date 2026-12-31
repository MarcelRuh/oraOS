//go:build integration

package itest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oraos/internal/mdraid"
)

// Opt-in only. Run twice on the same disposable disks, with a reboot in between.
func TestVMRaid(t *testing.T) {
	if os.Getenv("ORAOS_MD_TEST") != "1" {
		t.Skip("requires a fresh mdadm test VM")
	}
	requireTestVM(t)
	dir := t.TempDir()
	o := &orad{t: t, bin: os.Getenv("ORAOS_ITEST_ORAD"), dataDir: filepath.Join(dir, "data"), addr: freePort(t), logPath: filepath.Join(dir, "orad.log")}
	c := o.start()
	defer func() {
		o.stop()
		if t.Failed() {
			t.Log(o.log())
		}
	}()
	raw, err := os.ReadFile(filepath.Join(o.dataDir, "setup-code"))
	if err != nil {
		t.Fatal(err)
	}
	c.setup(strings.SplitN(string(raw), "\n", 2)[0])
	_, err = os.Stat(mdraid.ConfigDir)
	fresh := os.IsNotExist(err)
	if os.Getenv("ORAOS_MD_OFFLINE") == "1" {
		var view mdraid.View
		c.call("GET", "/api/v1/storage/raid", nil, 200, &view)
		if len(view.Arrays) != 1 || view.Arrays[0].State != "offline" {
			t.Fatal(view)
		}
		var files struct{ Roots []struct{ Kind, Path string } }
		c.call("GET", "/api/v1/files/roots", nil, 200, &files)
		for _, root := range files.Roots {
			if root.Kind == "raid" || strings.HasPrefix(root.Path, "/srv/oraos-raid/") {
				t.Fatal(root)
			}
		}
		t.Log("offline, no RAID root")
		return
	}
	if fresh {
		_, by := c.disks()
		var ids []string
		for i := 1; i <= 4; i++ {
			d := by[fmt.Sprintf("ORA-DATA-%d", i)]
			if d.ByID == "" || d.HasData || d.Role != "available" {
				t.Fatal(d)
			}
			ids = append(ids, d.ByID)
		}
		var pv preview
		c.call("POST", "/api/v1/plans", map[string]any{"action": "raid.create", "raidCreate": mdraid.Params{Name: "Archiv", Level: "raid5", ByIDs: ids}}, 201, &pv)
		if pv.ConfirmText != "Archiv" {
			t.Fatal(pv)
		}
		c.execute(pv)
	}
	var v mdraid.View
	for i := 0; i < 20; i++ {
		c.call("GET", "/api/v1/storage/raid", nil, 200, &v)
		if len(v.Arrays) == 1 && v.Arrays[0].State != "offline" {
			break
		}
		time.Sleep(time.Second)
	}
	if !v.Available || len(v.Arrays) != 1 || v.Arrays[0].Name != "Archiv" || v.Arrays[0].AvailableBytes == 0 || v.Arrays[0].State == "degraded" {
		t.Fatal(v)
	}
	var out struct {
		Roots []struct {
			Kind, Name, Path string
			TotalBytes       uint64
		}
	}
	c.call("GET", "/api/v1/files/roots", nil, 200, &out)
	for _, r := range out.Roots {
		if r.Kind != "raid" || r.Name != "Archiv" || !strings.HasPrefix(r.Path, "/srv/oraos-raid/") || r.TotalBytes == 0 {
			continue
		}
		marker := filepath.Join(r.Path, "test-marker")
		if fresh {
			if err := os.WriteFile(marker, []byte("raid5"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		data, err := os.ReadFile(marker)
		if err != nil || string(data) != "raid5" {
			t.Fatal(err)
		}
		t.Logf("fresh=%v state=%s size=%d marker OK", fresh, v.Arrays[0].State, r.TotalBytes)
		return
	}
	t.Fatal(out)
}
