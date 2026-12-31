package files

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"oraos/internal/single"
)

type testDrive struct{ single.Disk }

func (d *testDrive) Status() (single.View, error) {
	return single.View{Disks: []single.Disk{d.Disk}}, nil
}

func TestSingleDriveRoots(t *testing.T) {
	e := newEnv(t)
	e.s.Datasets = nil
	d := &testDrive{single.Disk{Name: "SSD", Path: single.Files, Online: true}}
	e.s.Single = d
	if err := os.MkdirAll(filepath.Join(e.s.host(single.Files), "AppData"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		state             string
		pending, returned bool
		want              string
	}{
		{"ready", false, false, ""},
		{"pending", false, false, ""},
		{"failed", false, false, ""},
		{"active", false, false, "SSD"},
		{"active", true, false, "SSD"},
		{"ready", false, true, ""},
	} {
		d.State, d.ReturnPending, d.Returned = tc.state, tc.pending, tc.returned
		roots, err := e.s.Roots(t.Context())
		if err != nil || len(roots) != 2 || roots[0].Path != SystemPath || roots[1].Path != single.Files {
			t.Fatalf("%+v: roots %v, %v", d, roots, err)
		}
		for _, root := range roots {
			list, err := e.s.List(t.Context(), root.Path)
			if err != nil || len(list.Entries) != 1 || list.Entries[0].Name != "AppData" ||
				list.Entries[0].Protected != (root.Path == SystemPath) {
				t.Fatalf("%+v: listing %v, %v", d, list, err)
			}
			for _, r := range []Root{root, list.Root} {
				b, err := json.Marshal(r)
				var fields map[string]any
				if err != nil || json.Unmarshal(b, &fields) != nil {
					t.Fatalf("invalid root: %s (%v)", b, err)
				}
				name, present := fields["dataDrive"]
				if present != (tc.want != "") || present && name != tc.want {
					t.Errorf("%+v: %s, expected dataDrive %q", d, b, tc.want)
				}
			}
		}
	}
	d.State, d.Online, d.Returned = "active", false, false
	if roots, err := e.s.Roots(t.Context()); err != nil || len(roots) != 0 {
		t.Fatalf("offline drive exposed: %v, %v", roots, err)
	}
	if _, err := e.s.List(t.Context(), "/DATA/AppData"); err == nil {
		t.Fatal("inaccessible drive exposed the underlying copy")
	}
}
