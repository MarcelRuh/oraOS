package files

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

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

func TestFileManagerSystemDrive(t *testing.T) {
	e := newEnv(t)
	e.s.Datasets = nil
	ctx := WithUSB(t.Context())
	const area = "/srv/oraos-system/Files"
	d := &testDrive{single.Disk{Name: "SSD", Path: single.Files, Online: true, State: "ready"}}
	e.s.Single = d
	if err := os.MkdirAll(e.s.host(single.Files), 0755); err != nil {
		t.Fatal(err)
	}
	check := func(want ...string) {
		t.Helper()
		roots, err := e.s.Roots(ctx)
		if err != nil || len(roots) != len(want) {
			t.Fatalf("roots = %+v, %v, want %v", roots, err, want)
		}
		for i, p := range want {
			r := roots[i]
			if r.Path != p {
				t.Fatalf("root %d: %+v, want %s", i, r, p)
			}
			if p == area && (r.Kind != RootSystem || r.Name != "Systemplatte" || r.DataDrive != "" || r.TotalBytes == 0) {
				t.Fatalf("system root: %+v", r)
			}
		}
	}
	boot := func() {
		t.Helper()
		if err := e.s.EnsureDefaults(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	boot()
	check(SystemPath, single.Files)
	d.State = "active"
	boot()
	check(area, SystemPath, single.Files)
	if roots, err := e.s.Roots(t.Context()); err != nil || len(roots) != 2 || roots[0].Path != SystemPath || roots[0].DataDrive != "SSD" {
		t.Fatalf("folder picker changed: %+v %v", roots, err)
	}
	if _, err := e.s.Mkdir(ctx, actor, area, "AppData"); err != nil {
		t.Fatal(err)
	}
	list, err := e.s.List(ctx, area)
	if err != nil || len(list.Entries) != 1 || list.Entries[0].Name != "AppData" || list.Entries[0].Protected || favoriteOf(list.Root, "AppData").Key != "" {
		t.Fatalf("unexpected system listing: %+v %v", list, err)
	}
	for _, p := range []string{"/", "/srv", "/srv/oraos-system", area + "/../../..", "/srv/oraos-disk/.oraos/Data"} {
		if _, err := e.s.List(ctx, p); err == nil {
			t.Errorf("exposed %s", p)
		}
	}
	if _, err := e.s.List(t.Context(), area); err == nil {
		t.Fatal("picker can open system area")
	}
	d.Online = false
	check(area)
	if _, err := e.s.List(ctx, SystemPath); err == nil {
		t.Fatal("exposed old data")
	}
	d.State, d.Online, d.Returned = "ready", true, true
	boot()
	check(SystemPath, area, single.Files)
	e.s.Single = nil
	boot()
	check(SystemPath, area)
	if _, err := e.s.List(ctx, area+"/AppData"); err != nil {
		t.Fatalf("lost local files on return: %v", err)
	}
}

func TestSystemDriveRejectsLinks(t *testing.T) {
	for _, name := range []string{"srv", "srv/oraos-system", "srv/oraos-system/Files"} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.s.Datasets = nil
			e.s.Single = &testDrive{single.Disk{Name: "SSD", Path: single.Files, State: "active"}}
			p := filepath.Join(e.base, name)
			if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(e.outside, p); err != nil {
				t.Fatal(err)
			}
			_ = e.s.EnsureDefaults(t.Context())
			roots, _ := e.s.Roots(WithUSB(t.Context()))
			if len(roots) != 0 {
				t.Fatalf("unexpected roots: %v", roots)
			}
			if list, err := os.ReadDir(e.outside); err != nil || len(list) != 1 {
				t.Fatal("wrote through link")
			}
		})
	}
}

func TestSystemDriveFileAccess(t *testing.T) {
	e, a := newLinkEnv(t)
	e.s.Datasets = nil
	ctx := t.Context()
	if err := e.s.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	e.s.Single = &testDrive{single.Disk{Name: "SSD", Path: single.Files, State: "active", Online: true}}
	if err := os.MkdirAll(e.s.host(single.Files), 0755); err != nil {
		t.Fatal(err)
	}
	if err := e.s.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	manager := WithUSB(ctx)
	write(t, filepath.Join(e.data, "test.txt"), "separat")
	p, err := e.s.Copy(manager, a, SystemPath+"/test.txt", systemFilesPath)
	if err != nil || p != systemFilesPath+"/test.txt" {
		t.Fatalf("copy: %s %v", p, err)
	}
	if _, err := e.s.HostDir(ctx, systemFilesPath); err == nil {
		t.Fatal("exposed to apps")
	}
	if _, err := e.s.Copy(manager, a, p, single.Files); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(e.s.host(single.Files), "test.txt")); err != nil || string(data) != "separat" {
		t.Fatalf("SSD: %s %v", data, err)
	}
	_, token, err := e.s.CreateLink(ctx, a, p, "", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	f, err := e.s.OpenLink(ctx, token, "")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	dir := e.s.host(systemFilesPath)
	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(e.outside, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.List(manager, systemFilesPath); err == nil {
		t.Fatal("followed replaced directory")
	}
	if _, err := e.s.OpenLink(ctx, token, ""); err == nil {
		t.Fatal("link followed replaced directory")
	}
	if err := e.s.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.List(manager, systemFilesPath); err == nil {
		t.Fatal("adopted symlink at startup")
	}
}

func TestSystemDriveRejectsForeignFolder(t *testing.T) {
	e := newEnv(t)
	e.s.Datasets = nil
	e.s.Single = &testDrive{single.Disk{Name: "SSD", Path: single.Files, State: "active"}}
	p := e.s.host(systemFilesPath)
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(p, "private.txt"), "private")
	if err := e.s.EnsureDefaults(t.Context()); err != nil {
		t.Fatal(err)
	}
	if roots, err := e.s.Roots(WithUSB(t.Context())); err != nil || len(roots) != 0 {
		t.Fatalf("adopted existing directory: %v, %v", roots, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(p), ".oraos-files")); !os.IsNotExist(err) {
		t.Fatal("added marker to existing directory")
	}
}
