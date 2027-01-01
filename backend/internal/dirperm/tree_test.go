package dirperm

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func aclAt(t *testing.T, path string) []entry {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var st unix.Stat_t
	acl, err := readAccess(int(f.Fd()), &st)
	if err != nil {
		t.Fatal(err)
	}
	return acl
}

func TestRecursiveACL(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	for _, p := range []string{"series/season", ".zfs", "lost+found", ".oraos-trash"} {
		if err := os.MkdirAll(dir+"/"+p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	folder := dir + "/series/season"
	movie := folder + "/episode.mkv"
	for _, p := range []string{movie, outside + "/other", outside + "/hard"} {
		if err := os.WriteFile(p, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(outside+"/hard", folder+"/linked"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir+"/link"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(movie, dir+"/link-to-file"); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(dir+"/pipe", 0600); err != nil {
		t.Fatal(err)
	}
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	before := map[string][]entry{}
	for _, p := range []string{dir, dir + "/series", folder, movie, outside, outside + "/other", outside + "/hard", dir + "/.zfs", dir + "/lost+found", dir + "/.oraos-trash"} {
		before[p] = aclAt(t, p)
	}
	uid := uint32(os.Getuid() + 10001)
	var b Batch
	if err := b.Grant(t.Context(), d, uid, true, nil); err != nil {
		t.Fatal(err)
	}
	if changed, skipped := b.Counts(); changed != 4 || skipped != 7 {
		t.Fatalf("geändert %d, übersprungen %d", changed, skipped)
	}
	for p, old := range before {
		acl := aclAt(t, p)
		switch p {
		case dir, dir + "/series", folder:
			if !slices.Contains(acl, entry{namedUser, 7, uid}) {
				t.Errorf("%s: %v", p, acl)
			}
		case movie:
			if !slices.Contains(acl, entry{namedUser, 6, uid}) {
				t.Errorf("Dateirechte: %v", acl)
			}
		default:
			if !slices.Equal(acl, old) {
				t.Errorf("Unerwartet geändert: %s", p)
			}
		}
	}
	var again Batch
	if err := again.Grant(t.Context(), d, uid, true, nil); err != nil || len(again.changes) != 0 {
		t.Fatal("erneute Freigabe", err)
	}
	if err := b.Undo(); err != nil {
		t.Fatal(err)
	}
	for p, old := range before {
		if !slices.Equal(aclAt(t, p), old) {
			t.Errorf("Rücknahme: %s", p)
		}
	}
}

func TestUndoRefusesReplacedChild(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/file"
	if err := os.WriteFile(p, nil, 0600); err != nil {
		t.Fatal(err)
	}
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var b Batch
	const uid = 40987
	if err := b.Grant(t.Context(), d, uid, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p, p+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var otherBatch Batch
	if err := otherBatch.Grant(t.Context(), d, uid, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.Undo(); !errors.Is(err, unix.ESTALE) {
		t.Fatal("Austausch nicht erkannt", err)
	}
	if !slices.Contains(aclAt(t, p), entry{namedUser, 6, uid}) {
		t.Error("fremde ACL geändert")
	}
	if len(aclAt(t, dir)) != 3 {
		t.Error("Rücknahme des Wurzelordners fehlt")
	}
}

func TestCancelTreeGrant(t *testing.T) {
	dir := t.TempDir()
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for i := range 5 {
		if err := os.WriteFile(dir+"/"+string(rune('a'+i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var b Batch
	if err := b.Grant(ctx, d, 40987, true, func(n int) {
		if n == 3 {
			cancel()
		}
	}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := b.Undo(); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if len(aclAt(t, dir+"/"+string(rune('a'+i)))) != 3 {
			t.Fatal("Teiländerung nach Abbruch")
		}
	}
}

func TestFullJournalStopsBeforeChange(t *testing.T) {
	dir := t.TempDir()
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	b := Batch{bytes: maxJournal}
	if err := b.Grant(t.Context(), d, 40987, true, nil); !errors.Is(err, ErrLimit) {
		t.Fatal(err)
	}
	if skipped, err := b.GrantAutomatic(t.Context(), d, 40987, nil); err != nil || !skipped {
		t.Fatal("Automatik muss Ordner bei vollem Journal überspringen", skipped, err)
	}
	if len(aclAt(t, dir)) != 3 || len(b.changes) != 0 {
		t.Fatal("Änderung trotz ausgeschöpftem Speicher für die Rücknahme")
	}
}

func TestMovedDirectoryDuringGrant(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Mkdir(root+"/series", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, root+"/series/link"); err != nil {
		t.Fatal(err)
	}
	d, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var b Batch
	err = b.Grant(t.Context(), d, 40987, true, func(n int) {
		if n == 2 {
			if err := os.Rename(root+"/series", outside+"/old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(root+"/series", 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, root+"/series/link"); err != nil {
				t.Fatal(err)
			}
		}
	})
	if !errors.Is(err, unix.ESTALE) {
		t.Fatalf("Verschieben nicht erkannt: %v", err)
	}
	for _, p := range []string{root, root + "/series", outside + "/old"} {
		if len(aclAt(t, p)) != 3 {
			t.Fatal("Ordner trotz Austausch geändert", p)
		}
	}
}

func TestAutomaticAccessDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("Root kann die Dateirechte umgehen")
	}
	dir := t.TempDir()
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := os.WriteFile(dir+"/locked", nil, 0000); err != nil {
		t.Fatal(err)
	}
	var b Batch
	if unavailable, err := b.GrantAutomatic(t.Context(), d, 40987, nil); err != nil || !unavailable || len(aclAt(t, dir)) != 3 {
		t.Fatal("Gesperrten Ordner nicht ausgelassen", unavailable, err)
	}
}

func TestAutomaticConcurrentChanges(t *testing.T) {
	for _, step := range []string{"deleted", "replacedDir"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			d, err := os.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if err := os.Mkdir(dir+"/media", 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dir+"/media/part", nil, 0600); err != nil {
				t.Fatal(err)
			}
			var b Batch
			unavailable, err := b.GrantAutomatic(t.Context(), d, 40987, func(n int) {
				if n != 2 {
					return
				}
				if err := os.Remove(dir + "/media/part"); err != nil {
					t.Fatal(err)
				}
				if step == "replacedDir" {
					if err := os.Rename(dir+"/media", dir+"/old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(dir+"/media", 0700); err != nil {
						t.Fatal(err)
					}
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			changed, skipped := b.Counts()
			if step == "deleted" {
				if unavailable || skipped != 1 || changed != 2 || !slices.Contains(aclAt(t, dir+"/media"), entry{namedUser, 7, 40987}) {
					t.Fatalf("Datei nicht übersprungen: %v %d %d", unavailable, changed, skipped)
				}
			} else if !unavailable || changed != 0 || len(aclAt(t, dir+"/media")) != 3 || len(aclAt(t, dir+"/old")) != 3 {
				t.Fatal("Einbindung nach Austausch nicht sicher ausgelassen")
			}
		})
	}
}

func TestAutomaticRollbackKeepsOtherFolders(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if err := os.Mkdir(b+"/child", 0700); err != nil {
		t.Fatal(err)
	}
	first, err := os.Open(a)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := os.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if _, err := GrantAccess(second, 42000); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(b, 0700); err != nil {
		t.Fatal(err)
	}
	acls := aclAt(t, b)
	var batch Batch
	if skipped, err := batch.GrantAutomatic(t.Context(), first, 40987, nil); skipped || err != nil {
		t.Fatal(skipped, err)
	}
	if skipped, err := batch.GrantAutomatic(t.Context(), second, 40987, nil); !skipped || err != nil {
		t.Fatal(skipped, err)
	}
	if !slices.Equal(acls, aclAt(t, b)) || len(aclAt(t, b+"/child")) != 3 || !slices.Contains(aclAt(t, a), entry{namedUser, 7, 40987}) {
		t.Fatal("Automatik hat den falschen Teilbaum geändert")
	}
	if err := batch.Undo(); err != nil || len(aclAt(t, a)) != 3 {
		t.Fatal("Rücknahme des ersten Ordners", err)
	}
}
