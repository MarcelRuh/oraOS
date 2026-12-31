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

func TestArraySyncDetails(t *testing.T) {
	for _, tc := range []struct {
		action, progress, speed, wantAction string
		percent                             *float64
		rate                                uint64
	}{
		{"idle", "91 / 100", "123", "", nil, 0},
		{"frozen", "20 / 100", "123", "", nil, 0},
		{"unknown", "1 / 2", "123", "", nil, 0},
		{"check", "0 / 100", "1024", "check", new(0.0), 1 << 20},
		{"recover", "1 / 8", "2048", "recover", new(12.5), 2 << 20},
		{"resync", "100/100", "none", "resync", new(100.0), 0},
		{"repair", "none", "5", "repair", nil, 0},
		{"reshape", "5 / 4", "5", "reshape", nil, 0},
		{"resync", "1 / 2 extra", "2", "resync", nil, 0},
		{"check", "1 / 4", "18446744073709551615", "check", new(25.0), 0},
	} {
		t.Run(tc.action, func(t *testing.T) {
			dir := t.TempDir() + "/"
			for name, value := range map[string]string{"sync_completed": tc.progress, "sync_speed": tc.speed} {
				if err := os.WriteFile(dir+name, []byte(value+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			a := Array{SyncPercent: new(93.0), SyncAction: "repair", SyncBytesPerSecond: 123}
			a.readSync(dir, tc.action)
			if a.SyncAction != tc.wantAction || a.SyncBytesPerSecond != tc.rate || (a.SyncPercent == nil) != (tc.percent == nil) || (tc.percent != nil && *tc.percent != *a.SyncPercent) {
				t.Errorf("unexpected sync: %+v", a)
			}
		})
	}
}
