package backupdest

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oraos/internal/safeopen"
)

func TestAnonymousDiskNumbers(t *testing.T) {
	raw := `10 1 0:42 /@ / rw - btrfs /dev/sda1 rw
11 1 0:43 / /mnt/system rw - btrfs /dev/sda1 rw
12 1 0:44 / /mnt/extern rw - btrfs /dev/sdb1 rw`
	got := parse(raw, map[string]string{"/dev/sda1": "system", "/dev/sdb1": "extern"})
	if len(got) != 1 || got[0].Name != "/mnt/extern" || got[0].Kind != "disk" {
		t.Fatalf("Ziele: %+v", got)
	}
}

func TestTargets(t *testing.T) {
	raw := `10 1 8:1 / / rw - ext4 /dev/sda1 rw
11 1 8:1 / /mnt/system rw - ext4 /dev/sda1 rw
12 1 8:2 / /media/Meine\040Platte rw - ext4 /dev/sdb rw
13 1 0:55 / /mnt/nas rw shared:3 - cifs //server/share rw
14 1 0:56 / /mnt/cloud rw - fuse.rclone private:folder rw,user_id=0,group_id=0
15 1 0:57 / /mnt/user rw - fuse.rclone untrusted: rw,user_id=1000
16 1 8:2 /var /mnt/bind rw - ext4 /dev/sdb rw
17 1 0:80 / /mnt/tank rw - zfs tank rw
18 1 0:50 / /srv/archive rw - nfs4 nas:/disk rw
19 1 8:3 / /mnt/wrong rw - ext4 /dev/sdc rw
20 1 8:4 / /mnt/../etc rw - xfs /dev/sdd rw`
	disks := map[string]string{"8:1": "system", "8:2": "id-a", "8:4": "id-d"}
	got := parse(raw, disks)
	if len(got) != 3 || got[0].Name != "/media/Meine Platte" || got[0].Kind != "disk" || got[1].Kind != "cloud" || got[2].Kind != "nas" {
		t.Fatalf("Ziele %+v", got)
	}
	if !External(got[1].ID) || strings.Contains(got[1].ID, "private") {
		t.Fatal("ungültige Kennung")
	}
	if got[2].ID != parse(strings.Replace(raw, "13 1", "31 1", 1), disks)[2].ID {
		t.Fatal("Kennung nach erneutem Mount geändert")
	}
	if got[2].ID == parse(strings.Replace(raw, "//server", "//other", 1), disks)[2].ID {
		t.Fatal("anderes NAS nicht erkannt")
	}
	disks["8:2"] = "id-b"
	if got[0].ID == parse(raw, disks)[0].ID {
		t.Fatal("Plattentausch nicht erkannt")
	}
	if _, err := Check("@backup:nicht-da", true); err == nil {
		t.Fatal("unbekanntes Ziel akzeptiert")
	}
}

func TestOpenChecksMountBeforeCreating(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	id, err := safeopen.MountID(int(f.Fd()))
	if err != nil || id == 0 {
		t.Fatalf("mount ID: %d, %v", id, err)
	}
	trg := Target{Name: dir, mountID: id + 1}
	if _, err := trg.open(true); err == nil {
		t.Fatal("ausgehängtes Ziel akzeptiert")
	}
	trg.mountID = id
	if _, err := trg.open(false); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Ordner beim Lesen angelegt: %v", err)
	}
	root, err := trg.open(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir("app", 0700); err != nil {
		t.Fatal(err)
	}
	root.Close()
	if _, err := os.Stat(filepath.Join(dir, folder, "app")); err != nil {
		t.Fatal(err)
	}
	trg.Name = t.TempDir()
	if err := os.Symlink(dir, filepath.Join(trg.Name, folder)); err != nil {
		t.Fatal(err)
	}
	if _, err := trg.open(true); err == nil {
		t.Fatal("Ordnerlink gefolgt")
	}
}
