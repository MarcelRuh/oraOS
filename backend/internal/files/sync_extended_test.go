package files

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCatalogUncompressedLimit(t *testing.T) {
	var b bytes.Buffer
	w := catalogWriter{out: &b, remaining: 12}
	if _, err := w.Write([]byte("row1\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("row2\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("x\n")); err == nil || b.Len() != 10 {
		t.Fatal("unreadable catalog accepted")
	}
}

func TestFullRecoveryDrill(t *testing.T) {
	s := newSync(t, "copy")
	s.p.FullDrill = true
	if s.p.validate() == nil {
		t.Fatal("full drill without catalog and drill")
	}
	s.p.Drill, s.p.Catalog = true, true
	s.save()
	for n := range 5 {
		write(t, filepath.Join(s.tank, fmt.Sprint(n)), "data")
	}
	check := func(st SyncStatus) {
		t.Helper()
		if got := st.proofs[s.p.Targets[0]].count; got != 6 {
			t.Fatalf("tested %d/6", got)
		}
	}
	check(s.run())
	s.action("verify", "")
	check(s.wait("done"))
}

func TestRecoveryRights(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Permissions = true
	if s.p.validate() == nil {
		t.Fatal("missing catalog")
	}
	s.p.Catalog = true
	s.save()
	if err := os.Chmod(filepath.Join(s.tank, "bild.png"), 0751); err != nil {
		t.Fatal(err)
	}
	s.run()
	q := s.inspectRequest()
	q.RestorePermissions = true
	p := s.rescue(q, "done").Rescue
	if p.PermissionFiles != 1 {
		t.Fatal(p)
	}
	q.Mode, q.Token, q.Confirm = "salvage", p.Token, true
	out := s.rescue(q, "done").Recovered
	dst := filepath.Join(s.data, "out", filepath.Base(out), "bild.png")
	f, err := os.Stat(dst)
	if err != nil || f.Mode().Perm() != 0751 {
		t.Fatal(f, err)
	}
	if err = os.Chmod(dst, 0600); err != nil {
		t.Fatal(err)
	}
	v, err := s.j.Inventory(s.ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	q = v.Sessions[0].Request
	q.Resume = v.Sessions[0].ID
	p = s.rescue(q, "done").Rescue
	page, err := s.j.RescuePage(p.Token, 0)
	if err != nil || p.Already != 1 || p.PermissionFiles != 0 || p.PermissionDifferences != 1 ||
		len(page.Rows) != 1 || page.Rows[0].Kind != "permissions" || page.Rows[0].Path != "bild.png" {
		t.Fatal(p, page, err)
	}
	if f, err = os.Stat(dst); err != nil || f.Mode().Perm() != 0600 {
		t.Fatal(f, err)
	}
	// A later retry recovers a missing file from the saved checkpoint.
	if err = os.Rename(dst, dst+".saved"); err != nil {
		t.Fatal(err)
	}
	p = s.rescue(q, "done").Rescue
	if p.Files != 1 || p.PermissionFiles != 1 || !q.RestorePermissions {
		t.Fatal(p)
	}
	q.Mode, q.Token, q.Confirm = "salvage", p.Token, true
	s.rescue(q, "done")
	if f, err = os.Stat(dst); err != nil || f.Mode().Perm() != 0751 {
		t.Fatal(f, err)
	}
}

func TestRecoveryPOSIXAccessACL(t *testing.T) {
	s := newSync(t, "copy")
	s.p.Catalog, s.p.Permissions = true, true
	s.save()
	acl := binary.LittleEndian.AppendUint32(nil, 2)
	for _, entry := range [][3]uint32{{1, 6, ^uint32(0)}, {2, 4, 14441}, {4, 0, ^uint32(0)}, {16, 4, ^uint32(0)}, {32, 0, ^uint32(0)}} {
		acl = binary.LittleEndian.AppendUint16(acl, uint16(entry[0]))
		acl = binary.LittleEndian.AppendUint16(acl, uint16(entry[1]))
		acl = binary.LittleEndian.AppendUint32(acl, entry[2])
	}
	src := filepath.Join(s.tank, "bild.png")
	if err := unix.Setxattr(src, accessACL, acl, 0); err != nil {
		if errors.Is(err, unix.EOPNOTSUPP) {
			t.Skip("filesystem without POSIX ACLs")
		}
		t.Fatal(err)
	}
	s.run()
	q := s.inspectRequest()
	p := s.rescue(q, "done").Rescue
	if p.PermissionFiles != 1 {
		t.Fatal(p)
	}
	q.Mode, q.Token, q.Confirm = "salvage", p.Token, true
	q.RestorePermissions = true
	if s.j.Recover(s.ctx, s.a, q) == nil {
		t.Fatal("permission change without preview")
	}
	q.Token, q.Confirm, q.Mode = "", false, "inspect"
	p = s.rescue(q, "done").Rescue
	q.Mode, q.Token, q.Confirm = "salvage", p.Token, true
	out := s.rescue(q, "done").Recovered
	dst := filepath.Join(s.data, "out", filepath.Base(out), "bild.png")
	buf := make([]byte, len(acl))
	n, err := unix.Getxattr(dst, accessACL, buf)
	if err != nil || n != len(acl) || !bytes.Equal(acl, buf) {
		t.Fatal(n, err, buf)
	}
	for _, bad := range []filePermissions{{Mode: 04755}, {UID: ^uint32(0)}, {GID: ^uint32(0)}} {
		if bad.valid() {
			t.Fatal("unsafe rights")
		}
	}
}
func TestReuseNeedsPinnedCatalog(t *testing.T) {
	s := newSync(t, "copy")
	q := s.inspectRequest()
	q.Reuse = true
	q.Folder += "/Recovered-ABCDEFGHIJKL"
	if s.j.Recover(s.ctx, s.a, q) == nil {
		t.Fatal("missing external catalog")
	}
	if !validRescueBase(filepath.Base(q.Folder)) || validRescueBase("Recovered-..") || validRescueBase("Recovered-abcdefgh1234") {
		t.Fatal("invalid rescue name accepted")
	}
}
