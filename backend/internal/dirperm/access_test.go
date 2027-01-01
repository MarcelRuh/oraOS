package dirperm

import (
	"errors"
	"os"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func TestGrantDirectoryACL(t *testing.T) {
	d, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	fd := int(d.Fd())
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		t.Fatal(err)
	}
	uid := st.Uid + 10000
	want := []entry{{owner, 7, noID}, {namedUser, 7, uid}, {group, 0, noID}, {mask, 7, noID}, {other, 0, noID}}
	if err := d.Chmod(0700); err != nil {
		t.Fatal(err)
	}
	before, err := readAccess(fd, &st)
	if err != nil {
		t.Fatal(err)
	}
	undo, err := GrantAccess(d, uid)
	if err != nil {
		t.Fatal(err)
	}
	check := func(expected []entry) {
		t.Helper()
		var cur unix.Stat_t
		got, e := readAccess(fd, &cur)
		if e != nil || !slices.Equal(got, expected) || cur.Uid != st.Uid || cur.Gid != st.Gid {
			t.Fatal(got, e, cur.Uid, cur.Gid)
		}
	}
	check(want)
	if bits, err := AccessBits(d.Name(), uid, st.Gid+1); err != nil || bits != 7 {
		t.Fatal("Freigabebenutzer", bits, err)
	}
	if bits, err := AccessBits(d.Name(), uid+1, st.Gid); err != nil || bits != 0 {
		t.Fatal("Gruppe", bits, err)
	}
	if _, err := GrantAccess(d, uid); err != nil {
		t.Fatal(err)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	check(before)
	if _, err := GrantAccess(d, 0); err == nil {
		t.Fatal("root akzeptiert")
	}
	if _, err := GrantAccess(d, noID); err == nil {
		t.Fatal("ungültige UID akzeptiert")
	}
	undo, err = GrantAccess(d, uid)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.Chmod(0750); err != nil {
		t.Fatal(err)
	}
	if err = undo(); !errors.Is(err, unix.ESTALE) {
		t.Fatalf("fremde Änderung überschrieben: %v", err)
	}
}

func TestGrantKeepsOtherAccounts(t *testing.T) {
	orig := []entry{{owner, 5, noID}, {namedUser, 4, 50}, {group, 5, noID}, {namedGroup, 4, 120}, {mask, 5, noID}, {other, 0, noID}}
	want := []entry{{owner, 5, noID}, {namedUser, 7, 42}, {namedUser, 4, 50}, {group, 5, noID}, {namedGroup, 4, 120}, {mask, 7, noID}, {other, 0, noID}}
	got, err := grantUser(orig, 42, 100, 7)
	if err != nil || !slices.Equal(got, want) {
		t.Fatal(got, err)
	}
	orig[3].Bits = 7
	if _, err := grantUser(orig, 42, 100, 7); !errors.Is(err, ErrMasked) {
		t.Fatal("Maskierte Rechte anderer Gruppen würden wirksam")
	}
	got, err = grantUser(orig, 100, 100, 7)
	if err != nil || got[0].Bits != 7 || !slices.Equal(got[1:], orig[1:]) {
		t.Fatal(got, err)
	}
	orig[3].Bits = 4
	got, err = grantUser(orig, 50, 100, 7)
	if err != nil || len(got) != len(orig) || got[1].Bits != 7 || got[4].Bits != 7 {
		t.Fatal(got, err)
	}
}
