package shares

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
	"oraos/internal/store"
)

func TestFolderShare(t *testing.T) {
	ctx := t.Context()
	e := setup(t)
	r := &failing{Runner: e.fs}
	e.s.Run = r
	e.s.Dev = true
	e.s.Storage = nil // auch ohne ZFS
	const target = "/srv/oraos-raid/test/Medien/Filme März %U"
	first, second := t.TempDir(), t.TempDir()
	current, source := first, "/srv/oraos-raid/test"
	e.s.Folders = func(context.Context) func(string) (*os.File, string, error) {
		return func(p string) (*os.File, string, error) {
			if p != target {
				return nil, "", os.ErrNotExist
			}
			f, err := os.Open(current)
			return f, source, err
		}
	}
	var prepared []string
	e.s.Prepare = func(dir string) error { prepared = append(prepared, dir); return nil }
	in := Input{Name: "Filme", FolderPath: target, Access: []store.ShareAccess{{Kind: "user", ID: e.ben.UserID, Level: "read"}}}
	conflict := in
	conflict.Dataset = "tank/media"
	if _, err := e.s.Save(ctx, e.admin, 0, conflict); status(err) != 400 {
		t.Fatalf("mehrdeutiges Ziel: %v", err)
	}
	sh, err := e.s.Save(ctx, e.admin, 0, in)
	if err != nil {
		t.Fatal(err)
	}
	if sh.Dataset != "" || sh.Path != target || sh.FolderPath != target || !slices.Equal(prepared, []string{first}) {
		t.Fatalf("Ziel: %+v, vorbereitet %v", sh, prepared)
	}
	conf := readConf(t, e.conf)
	if strings.Contains(conf, "%U") || !strings.Contains(conf, "path = "+folderBase+"/folder-") || !strings.Contains(conf, "valid users = anna ben") || !strings.Contains(conf, "write list = anna\n") {
		t.Fatal(conf)
	}
	if list, err := e.s.List(ctx, e.carl); err != nil || len(list) != 0 {
		t.Fatalf("unbefugter Zugriff %v %v", list, err)
	}
	check := func(want string) {
		t.Helper()
		list, err := e.s.List(ctx, e.ben)
		if err != nil || len(list) != 1 || list[0].Path != want || list[0].FolderPath != target {
			t.Fatalf("Anzeige: %+v %v", list, err)
		}
	}
	check(target)
	r.take()
	for _, bad := range []string{second, filepath.Join(first, "gone")} {
		current = bad
		if err := e.s.retry(ctx); err != nil {
			t.Fatal(err)
		}
		check("")
		if strings.Contains(readConf(t, e.conf), "[Filme]") {
			t.Fatal("Ersatzordner freigegeben")
		}
	}
	if got := r.take(); !slices.Contains(got, "close-share Filme") {
		t.Fatal(got)
	}
	in.Comment = "offline gespeichert"
	edited, err := e.s.Save(ctx, e.admin, sh.ID, in)
	if err != nil || edited.Path != "" || edited.FolderPath != target || edited.Comment != in.Comment {
		t.Fatalf("Bearbeiten ohne RAID: %+v %v", edited, err)
	}
	current = second
	if changed, err := e.s.Save(ctx, e.admin, sh.ID, in); err != nil || changed.Path != "" {
		t.Fatalf("Ersatzordner beim Bearbeiten übernommen: %+v %v", changed, err)
	}
	current = first
	source = "/srv/oraos-raid/other"
	if err := e.s.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	check("")
	source = "/srv/oraos-raid/test"
	if err := e.s.retry(ctx); err != nil {
		t.Fatal(err)
	}
	check(target)
	if got := readConf(t, e.conf); parseConf([]byte(conf))["filme"].path != parseConf([]byte(got))["filme"].path {
		t.Fatal(got)
	}
	if len(prepared) != 1 {
		t.Fatal("Rechte beim Abgleich geändert")
	}
	if err := e.s.Delete(ctx, e.admin, sh.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatal(err)
	}
}

func TestFolderSwitch(t *testing.T) {
	ctx := t.Context()
	e, r, id := applyEnv(t)
	e.s.Dev = true
	base := t.TempDir()
	e.s.Folders = func(context.Context) func(string) (*os.File, string, error) {
		return func(p string) (*os.File, string, error) { f, err := os.Open(base); return f, "tank/fotos", err }
	}
	in := fotos(e, "write", "read")
	in.Dataset, in.FolderPath = "", "/tank/fotos/Album"
	if _, err := e.s.Save(ctx, e.admin, id, in); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.take(), "close-share Fotos") {
		t.Fatal("alte Freigabe offen")
	}
	if !slices.Contains(e.s.SharesByDataset(ctx)["tank/fotos"], "Fotos") {
		t.Fatal("Dataset-Abhängigkeit fehlt")
	}
	e.s.lastMounts = confMounts([]byte(readConf(t, e.conf)))
	e.s.Folders = nil
	if err := e.s.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if got := readConf(t, e.conf); strings.Contains(got, "[Fotos]") || !strings.Contains(got, "[Musik]") {
		t.Fatal(got)
	}
	sh, err := e.s.Save(ctx, e.admin, id, fotos(e, "write", "read"))
	if err != nil || sh.FolderPath != "" || sh.Dataset != "tank/fotos" {
		t.Fatalf("zurück zum Dataset: %+v %v", sh, err)
	}
}

// Nur in einem privaten Mount-Namensraum mit temporären Testdaten ausführen.
func TestPrivateFolderMount(t *testing.T) {
	if os.Getenv("ORAOS_TEST_PRIVATE_MOUNTS") != "1" || os.Geteuid() != 0 {
		t.Skip("privater Mount-Test")
	}
	tmp := t.TempDir()
	base := filepath.Join(tmp, "aliases")
	source := filepath.Join(tmp, "privat", "Filme")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "test"), []byte("ok"), 0644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	sh := store.Share{FolderPath: "/raid/privat/Filme", FolderSource: "/raid", FolderInode: int64(st.Ino)}
	if err := os.Rename(source, source+".alt"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	target, err := folderMount(base, sh, f, "/raid", false)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Unmount(target, unix.MNT_DETACH)
	if b, err := os.ReadFile(filepath.Join(target, "test")); err != nil || string(b) != "ok" {
		t.Fatalf("falsches Ziel: %q %v", b, err)
	}
	if other, err := folderMount(base, sh, f, "/raid", false); err != nil || other != target {
		t.Fatalf("erneut: %q %v", other, err)
	}
	if err := cleanFolderMounts(base, []byte("[Filme]\n   path = "+target+"\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal(err)
	}
	if err := cleanFolderMounts(base, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("Mount geblieben")
	}
	if _, err := os.Stat(filepath.Join(source+".alt", "test")); err != nil {
		t.Fatal(err)
	}
}
