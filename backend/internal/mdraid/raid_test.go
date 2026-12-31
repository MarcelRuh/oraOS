package mdraid

import (
	"github.com/google/uuid"
	"os"
	"path/filepath"
	"testing"
)

func TestOfflineRegistry(t *testing.T) {
	m := &Manager{Dir: t.TempDir()}
	c := Config{Params: Params{Name: "Archiv", Level: "raid1", ByIDs: []string{"/dev/disk/by-id/test-1", "/dev/disk/by-id/test-2"}}, ID: uuid.NewString(), FSID: uuid.NewString()}
	if err := m.CheckFree(c); err != nil {
		t.Fatal(err)
	}
	if m.BeforeFormat(c) == nil {
		t.Fatal("format without verified array")
	}
	if err := m.record(c); err != nil {
		t.Fatal(err)
	}
	if m.record(c) == nil || m.CheckFree(c) == nil {
		t.Fatal("duplicate")
	}
	v, e := m.Status()
	if e != nil || len(v.Arrays) != 1 || v.Arrays[0].State != "offline" || v.Arrays[0].Path != "" || v.Arrays[0].MountID != 0 {
		t.Fatal(e, v)
	}
	c.ID = uuid.NewString()
	c.Name = "Other"
	if m.CheckFree(c) == nil {
		t.Fatal("reused member")
	}
	if err := os.WriteFile(filepath.Join(m.Dir, "broken.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Status(); err == nil {
		t.Fatal("invalid records")
	}
}
func TestInitialSync(t *testing.T) {
	for _, test := range []struct {
		degraded, missing int
		action, expected  string
	}{
		{0, 0, "idle", "online"}, {0, 0, "resync", "syncing"}, {1, 0, "recover", "syncing"}, {1, 1, "recover", "degraded"}, {1, 0, "idle", "degraded"}, {2, 0, "recover", "degraded"},
	} {
		if state := arrayState(test.degraded, test.missing, test.action); state != test.expected {
			t.Fatal(test, state)
		}
	}
}
