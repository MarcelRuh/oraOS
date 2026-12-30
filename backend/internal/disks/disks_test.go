package disks

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"oraos/internal/sysexec"
	"oraos/internal/sysexec/sysexectest"
)

const by = "/dev/disk/by-id/"

// simpleSystem: typische Installation auf einer SSD plus Datenplatten.
func simpleSystem() env {
	return env{
		lsblk: lsblkJSON(
			dv{Name: "/dev/sda", Type: "disk", MajMin: "8:0", Size: 500_107_862_016, Serial: "S1SYS0001", Model: "Samsung SSD 870 EVO 500GB", Tran: "sata", PTType: "gpt", Kids: []dv{
				{Name: "/dev/sda1", Type: "part", MajMin: "8:1", Size: 536_870_912, FSType: "vfat", Mounts: []string{"/boot/efi"}},
				{Name: "/dev/sda2", Type: "part", MajMin: "8:2", Size: 490_000_000_000, FSType: "ext4", Mounts: []string{"/"}},
				{Name: "/dev/sda3", Type: "part", MajMin: "8:3", Size: 8_000_000_000, FSType: "swap", Mounts: []string{"[SWAP]"}},
			}},
			dv{Name: "/dev/sdb", Type: "disk", MajMin: "8:16", Size: 4_000_787_030_016, Serial: "WD-AAA111", Model: "WDC WD40EFRX-68N32N0", Tran: "sata", Rota: true},
			dv{Name: "/dev/sdc", Type: "disk", MajMin: "8:32", Size: 4_000_787_030_016, Serial: "WD-CCC333", Model: "WDC WD40EFRX-68N32N0", Tran: "sata", Rota: true, PTType: "dos", Kids: []dv{
				{Name: "/dev/sdc1", Type: "part", MajMin: "8:33", Size: 2_000_000_000_000, FSType: "ntfs", Lb: "Backup"},
			}},
			dv{Name: "/dev/sdd", Type: "disk", MajMin: "8:48", Size: 4_000_787_030_016, Serial: "WD-DDD444", Model: "WDC WD40EFRX-68N32N0", Tran: "sata", Rota: true, PTType: "gpt", Kids: []dv{
				{Name: "/dev/sdd1", Type: "part", MajMin: "8:49", Size: 4_000_000_000_000, FSType: "zfs_member", Lb: "tank"},
				{Name: "/dev/sdd9", Type: "part", MajMin: "8:57", Size: 8_388_608},
			}},
			dv{Name: "/dev/sde", Type: "disk", MajMin: "8:64", Size: 2_000_398_934_016, Model: "USB Disk", Tran: "usb", Rota: true},
			dv{Name: "/dev/sr0", Type: "rom", MajMin: "11:0", Size: 1_073_741_312, Model: "QEMU DVD-ROM", Serial: "QM00003"},
			dv{Name: "/dev/loop0", Type: "loop", MajMin: "7:0", Size: 100_000_000, FSType: "squashfs", Mounts: []string{"/snap/core/1"}},
			dv{Name: "/dev/zram0", Type: "disk", MajMin: "252:0", Size: 4_000_000_000, Mounts: []string{"[SWAP]"}},
			dv{Name: "/dev/nvme0n1", Type: "disk", MajMin: "259:0", Size: 1_000_204_886_016, Serial: "S5GXNF0R123456", Model: "Samsung SSD 980 1TB", Tran: "nvme"},
		),
		mounts: []mountEntry{
			{Target: "/", Source: "/dev/sda2", FSType: "ext4", MajMin: "8:2"},
			{Target: "/boot/efi", Source: "/dev/sda1", FSType: "vfat", MajMin: "8:1"},
			{Target: "/run", Source: "tmpfs", FSType: "tmpfs", MajMin: "0:25"},
			{Target: "/tmp", Source: "tmpfs", FSType: "tmpfs", MajMin: "0:26"},
			{Target: "/snap/core/1", Source: "/dev/loop0", FSType: "squashfs", MajMin: "7:0"},
			{Target: "/mnt/tank", Source: "tank", FSType: "zfs", MajMin: "0:40"},
		},
		swaps:  noSwap + swapLine("/dev/sda3", "partition") + swapLine("/dev/zram0", "partition"),
		status: zpoolStatus(map[string][]string{"tank": {by + "ata-WDC_WD40EFRX-68N32N0_WD-DDD444-part1"}}),
		links: map[string]string{
			by + "ata-Samsung_SSD_870_EVO_500GB_S1SYS0001":       "/dev/sda",
			by + "ata-Samsung_SSD_870_EVO_500GB_S1SYS0001-part1": "/dev/sda1",
			by + "wwn-0x5002538e00000001":                        "/dev/sda",
			by + "ata-WDC_WD40EFRX-68N32N0_WD-AAA111":            "/dev/sdb",
			by + "wwn-0x50014ee2b0000002":                        "/dev/sdb",
			by + "ata-WDC_WD40EFRX-68N32N0_WD-CCC333":            "/dev/sdc",
			by + "ata-WDC_WD40EFRX-68N32N0_WD-DDD444":            "/dev/sdd",
			by + "ata-WDC_WD40EFRX-68N32N0_WD-DDD444-part1":      "/dev/sdd1",
			by + "nvme-Samsung_SSD_980_1TB_S5GXNF0R123456":       "/dev/nvme0n1",
			by + "nvme-Samsung_SSD_980_1TB_S5GXNF0R123456_1":     "/dev/nvme0n1",
			by + "nvme-eui.002538b111111111":                     "/dev/nvme0n1",
		},
		wipefs: map[string]sysexectest.Response{
			by + "ata-WDC_WD40EFRX-68N32N0_WD-CCC333": {Stdout: []byte(`{"signatures":[{"device":"/dev/sdc","offset":"0x1fe","type":"dos","uuid":null,"label":null}]}`)},
		},
	}
}

func TestScanSimpleSystem(t *testing.T) {
	inv, f := mustScan(t, simpleSystem())
	if inv.FailClosed || len(inv.Warnings) > 0 || !inv.ZFSAvailable {
		t.Fatalf("FailClosed=%v Warnings=%v ZFS=%v", inv.FailClosed, inv.Warnings, inv.ZFSAvailable)
	}
	var devs []string
	for _, d := range inv.Disks {
		devs = append(devs, d.DevPath)
	}
	if want := []string{"/dev/nvme0n1", "/dev/sda", "/dev/sdb", "/dev/sdc", "/dev/sdd", "/dev/sde"}; !slices.Equal(devs, want) {
		t.Fatalf("Platten %v, erwartet %v (CD, loop und zram ausgeblendet)", devs, want)
	}

	sda := wantRole(t, inv, "/dev/sda", RoleSystem, "Hier ist das Betriebssystem installiert.")
	for _, r := range []string{"Systemplatte – für Daten-Pools gesperrt.", "Enthält den Systemstart (/boot/efi).", "Wird als Auslagerungsspeicher (Swap) genutzt."} {
		if !contains(sda.Reasons, r) {
			t.Errorf("sda: Grund %q fehlt: %v", r, sda.Reasons)
		}
	}
	if sda.ByID != by+"ata-Samsung_SSD_870_EVO_500GB_S1SYS0001" {
		t.Errorf("sda: ByID %q (ata-Name vor wwn erwartet)", sda.ByID)
	}

	sdb := wantRole(t, inv, "/dev/sdb", RoleAvailable, "")
	if sdb.ByID != by+"ata-WDC_WD40EFRX-68N32N0_WD-AAA111" || sdb.HasData || sdb.SSD() || sdb.Identity() != "WD-AAA111" {
		t.Errorf("sdb: %+v", sdb)
	}
	if sdb.Label() != "WDC WD40EFRX-68N32N0 (WD-AAA111)" {
		t.Errorf("sdb: Label %q", sdb.Label())
	}

	sdc := wantRole(t, inv, "/dev/sdc", RoleAvailable, "")
	if !sdc.HasData {
		t.Error("sdc: HasData erwartet")
	}
	wantHints := []string{"Partitionstabelle (MBR)", "Partition 1: NTFS (Windows), 2 TB, Bezeichnung ‚Backup‘"}
	if !slices.Equal(sdc.DataHints, wantHints) {
		t.Errorf("sdc: Hinweise %q, erwartet %q", sdc.DataHints, wantHints)
	}

	sdd := wantRole(t, inv, "/dev/sdd", RoleInUse, "Gehört zum Pool ‚tank‘.")
	if sdd.Pool != "tank" {
		t.Errorf("sdd: Pool %q", sdd.Pool)
	}

	wantRole(t, inv, "/dev/sde", RoleBlocked, "keine Seriennummer")

	nvme := wantRole(t, inv, "/dev/nvme0n1", RoleAvailable, "")
	if nvme.ByID != by+"nvme-Samsung_SSD_980_1TB_S5GXNF0R123456" || !nvme.SSD() {
		t.Errorf("nvme: ByID %q (kürzester Name mit Seriennummer erwartet)", nvme.ByID)
	}

	// wipefs nur für freie Platten, nur lesend.
	var wipes []string
	for _, c := range f.Calls() {
		if strings.HasPrefix(c, "wipefs") {
			wipes = append(wipes, c)
		}
	}
	if len(wipes) != 3 {
		t.Errorf("wipefs-Aufrufe: %v (erwartet: sdb, sdc, nvme)", wipes)
	}
	for _, w := range wipes {
		if !strings.Contains(w, "--no-act") {
			t.Errorf("wipefs ohne --no-act: %s", w)
		}
	}
}

func TestIdentifySkipsProbe(t *testing.T) {
	s, f := simpleSystem().build(t)
	inv, err := s.Identify(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range f.Calls() {
		if strings.HasPrefix(c, "wipefs") {
			t.Errorf("Identify darf wipefs nicht aufrufen: %s", c)
		}
	}
	if d := disk(t, inv, "/dev/sdb"); d.HasData {
		t.Error("sdb: HasData ohne Prüfung")
	}
}

func TestScanLVMAndRAIDRoot(t *testing.T) {
	e := env{
		lsblk: lsblkJSON(
			dv{Name: "/dev/sda", Type: "disk", MajMin: "8:0", Size: 256_000_000_000, Serial: "SYS-LVM", PTType: "gpt", Kids: []dv{
				{Name: "/dev/sda1", Type: "part", MajMin: "8:1", Size: 512_000_000, FSType: "vfat", Mounts: []string{"/boot/efi"}},
				{Name: "/dev/sda2", Type: "part", MajMin: "8:2", Size: 255_000_000_000, FSType: "LVM2_member", Kids: []dv{
					{Name: "/dev/dm-0", Path: "/dev/mapper/vg0-root", Type: "lvm", MajMin: "254:0", Size: 200_000_000_000, FSType: "ext4", Mounts: []string{"/"}},
				}},
			}},
			dv{Name: "/dev/sdb", Type: "disk", MajMin: "8:16", Size: 1_000_000_000_000, Serial: "RAID-A", PTType: "gpt", Kids: []dv{
				{Name: "/dev/sdb1", Type: "part", MajMin: "8:17", FSType: "linux_raid_member", Kids: []dv{
					{Name: "/dev/md0", Type: "raid1", MajMin: "9:0", FSType: "ext4", Mounts: []string{"/var"}},
				}},
			}},
			dv{Name: "/dev/sdc", Type: "disk", MajMin: "8:32", Size: 1_000_000_000_000, Serial: "RAID-B", PTType: "gpt", Kids: []dv{
				{Name: "/dev/sdc1", Type: "part", MajMin: "8:33", FSType: "linux_raid_member", Kids: []dv{
					{Name: "/dev/md0", Type: "raid1", MajMin: "9:0", FSType: "ext4", Mounts: []string{"/var"}},
				}},
			}},
			dv{Name: "/dev/sdd", Type: "disk", MajMin: "8:48", Size: 2_000_000_000_000, Serial: "DATA-LVM", FSType: "LVM2_member", Kids: []dv{
				{Name: "/dev/dm-1", Path: "/dev/mapper/data-lv", Type: "lvm", MajMin: "254:1", FSType: "xfs", Mounts: []string{"/srv/data"}},
			}},
			dv{Name: "/dev/sde", Type: "disk", MajMin: "8:64", Size: 2_000_000_000_000, Serial: "CRYPT-1", PTType: "gpt", Kids: []dv{
				{Name: "/dev/sde1", Type: "part", MajMin: "8:65", FSType: "crypto_LUKS", Kids: []dv{
					{Name: "/dev/dm-2", Path: "/dev/mapper/luks-x", Type: "crypt", MajMin: "254:2"},
				}},
			}},
		),
		mounts: []mountEntry{
			{Target: "/", Source: "/dev/mapper/vg0-root", FSType: "ext4", MajMin: "254:0"},
			{Target: "/boot/efi", Source: "/dev/sda1", FSType: "vfat", MajMin: "8:1"},
			{Target: "/var", Source: "/dev/md0", FSType: "ext4", MajMin: "9:0"},
			{Target: "/srv/data", Source: "/dev/mapper/data-lv", FSType: "xfs", MajMin: "254:1"},
		},
		swaps: noSwap + swapLine("/swapfile", "file"),
		links: map[string]string{
			by + "ata-SYS_SYS-LVM":     "/dev/sda",
			by + "ata-RAID_RAID-A":     "/dev/sdb",
			by + "ata-RAID_RAID-B":     "/dev/sdc",
			by + "ata-DATA_DATA-LVM":   "/dev/sdd",
			by + "ata-CRYPT_CRYPT-1":   "/dev/sde",
			by + "dm-name-vg0-root":    "/dev/dm-0",
			by + "md-name-oraos:0":     "/dev/md0",
			by + "dm-uuid-LVM-abcdef1": "/dev/dm-1",
		},
	}
	inv, _ := mustScan(t, e)
	if inv.FailClosed {
		t.Fatalf("FailClosed: %v", inv.Warnings)
	}
	wantRole(t, inv, "/dev/sda", RoleSystem, "Hier ist das Betriebssystem installiert.")
	wantRole(t, inv, "/dev/sdb", RoleSystem, "Enthält Systemdaten (/var).")
	wantRole(t, inv, "/dev/sdc", RoleSystem, "Enthält Systemdaten (/var).")
	sdd := wantRole(t, inv, "/dev/sdd", RoleInUse, "Wird von LVM genutzt.")
	if !contains(sdd.Reasons, "Ist eingehängt (/srv/data).") {
		t.Errorf("sdd: %v", sdd.Reasons)
	}
	if !contains(sdd.DataHints, "Ganze Platte: LVM, 2 TB") {
		t.Errorf("sdd: Hinweise %v", sdd.DataHints)
	}
	wantRole(t, inv, "/dev/sde", RoleInUse, "Wird von einer Verschlüsselung (LUKS) genutzt.")
	if len(inv.Disks) != 5 {
		t.Errorf("%d Platten, erwartet 5 (md/dm sind keine eigenen Platten)", len(inv.Disks))
	}
}

func TestScanBtrfsSubvolumeRoot(t *testing.T) {
	e := env{
		lsblk: lsblkJSON(
			dv{Name: "/dev/vda", Type: "disk", MajMin: "253:0", Size: 64_000_000_000, Serial: "root-disk", Kids: []dv{
				{Name: "/dev/vda1", Type: "part", MajMin: "253:1", FSType: "btrfs", Mounts: []string{"/", "/home"}},
			}},
			dv{Name: "/dev/vdb", Type: "disk", MajMin: "253:16", Size: 64_000_000_000, Serial: "data-disk"},
		),
		mounts: []mountEntry{
			// btrfs meldet anonyme Gerätenummern (0:xx).
			{Target: "/", Source: "/dev/vda1[/@]", FSType: "btrfs", MajMin: "0:35"},
			{Target: "/home", Source: "/dev/vda1[/@home]", FSType: "btrfs", MajMin: "0:35"},
		},
		links: map[string]string{
			by + "virtio-root-disk": "/dev/vda",
			by + "virtio-data-disk": "/dev/vdb",
		},
	}
	inv, _ := mustScan(t, e)
	wantRole(t, inv, "/dev/vda", RoleSystem, "Hier ist das Betriebssystem installiert.")
	vdb := wantRole(t, inv, "/dev/vdb", RoleAvailable, "")
	if vdb.ByID != by+"virtio-data-disk" {
		t.Errorf("vdb: ByID %q", vdb.ByID)
	}
}

func TestScanRootOnZFS(t *testing.T) {
	e := env{
		lsblk: lsblkJSON(
			dv{Name: "/dev/sda", Type: "disk", MajMin: "8:0", Size: 500_000_000_000, Serial: "ROOT-A", PTType: "gpt", Kids: []dv{
				{Name: "/dev/sda1", Type: "part", MajMin: "8:1", FSType: "vfat", Mounts: []string{"/boot/efi"}},
				{Name: "/dev/sda3", Type: "part", MajMin: "8:3", Size: 490_000_000_000, FSType: "zfs_member", Lb: "rpool"},
			}},
			dv{Name: "/dev/sdb", Type: "disk", MajMin: "8:16", Size: 500_000_000_000, Serial: "ROOT-B", PTType: "gpt", Kids: []dv{
				{Name: "/dev/sdb1", Type: "part", MajMin: "8:17", FSType: "vfat"},
				{Name: "/dev/sdb3", Type: "part", MajMin: "8:19", Size: 490_000_000_000, FSType: "zfs_member", Lb: "rpool"},
			}},
			dv{Name: "/dev/sdc", Type: "disk", MajMin: "8:32", Size: 8_000_000_000_000, Serial: "TANK-1", PTType: "gpt", Kids: []dv{
				{Name: "/dev/sdc1", Type: "part", MajMin: "8:33", FSType: "zfs_member", Lb: "tank"},
			}},
			dv{Name: "/dev/sdd", Type: "disk", MajMin: "8:48", Size: 8_000_000_000_000, Serial: "OLD-1", PTType: "gpt", Kids: []dv{
				{Name: "/dev/sdd1", Type: "part", MajMin: "8:49", FSType: "zfs_member", Lb: "altpool"},
			}},
		),
		mounts: []mountEntry{
			{Target: "/", Source: "rpool/ROOT/debian", FSType: "zfs", MajMin: "0:30"},
			{Target: "/boot/efi", Source: "/dev/sda1", FSType: "vfat", MajMin: "8:1"},
			{Target: "/mnt/tank", Source: "tank", FSType: "zfs", MajMin: "0:31"},
		},
		status: zpoolStatus(map[string][]string{
			"rpool": {by + "ata-X_ROOT-A-part3", by + "ata-X_ROOT-B-part3"},
			"tank":  {"/dev/sdc1"},
		}),
		links: map[string]string{
			by + "ata-X_ROOT-A":       "/dev/sda",
			by + "ata-X_ROOT-A-part3": "/dev/sda3",
			by + "ata-X_ROOT-B":       "/dev/sdb",
			by + "ata-X_ROOT-B-part3": "/dev/sdb3",
			by + "ata-X_TANK-1":       "/dev/sdc",
			by + "ata-X_OLD-1":        "/dev/sdd",
		},
	}
	inv, _ := mustScan(t, e)
	if inv.FailClosed {
		t.Fatalf("FailClosed: %v", inv.Warnings)
	}
	if !slices.Equal(inv.SystemPools, []string{"rpool"}) {
		t.Errorf("SystemPools %v", inv.SystemPools)
	}
	for _, dev := range []string{"/dev/sda", "/dev/sdb"} {
		d := wantRole(t, inv, dev, RoleSystem, "Hier ist das Betriebssystem installiert.")
		if d.Pool != "" {
			t.Errorf("%s: Systempool darf nicht als Datenpool erscheinen (%q)", dev, d.Pool)
		}
	}
	sdc := wantRole(t, inv, "/dev/sdc", RoleInUse, "Gehört zum Pool ‚tank‘.")
	if sdc.Pool != "tank" {
		t.Errorf("sdc: Pool %q", sdc.Pool)
	}
	sdd := wantRole(t, inv, "/dev/sdd", RoleAvailable, "")
	if !sdd.HasData || !contains(sdd.DataHints, "Partition 1: Gehörte zum Pool ‚altpool‘ – kann importiert werden.") {
		t.Errorf("sdd: Hinweise %v", sdd.DataHints)
	}
}

// failBase ist ein kleines System, an dem die Fail-closed-Fälle geprüft werden.
func failBase() env {
	return env{
		lsblk: lsblkJSON(
			dv{Name: "/dev/sda", Type: "disk", MajMin: "8:0", Size: 64_000_000_000, Serial: "SYS1", Kids: []dv{
				{Name: "/dev/sda1", Type: "part", MajMin: "8:1", FSType: "ext4", Mounts: []string{"/"}},
				{Name: "/dev/sda2", Type: "part", MajMin: "8:2", FSType: "swap", Mounts: []string{"[SWAP]"}},
			}},
			dv{Name: "/dev/sdb", Type: "disk", MajMin: "8:16", Size: 4_000_000_000_000, Serial: "DATA1"},
		),
		mounts: []mountEntry{
			{Target: "/", Source: "/dev/sda1", FSType: "ext4", MajMin: "8:1"},
			{Target: "/tmp", Source: "tmpfs", FSType: "tmpfs", MajMin: "0:26"},
		},
		swaps: noSwap + swapLine("/dev/sda2", "partition"),
		links: map[string]string{
			by + "ata-SYS1":  "/dev/sda",
			by + "ata-DATA1": "/dev/sdb",
		},
	}
}

func TestIdentifyCheckReasons(t *testing.T) {
	for _, tc := range []struct {
		name string
		mod  func(*env)
		want []string
	}{
		{"healthy", func(e *env) {}, nil},
		{"not installed", func(e *env) { e.statusErr = sysexec.ErrProgramMissing }, []string{"zfs_missing"}},
		{"module", func(e *env) { e.statusErr = sysexec.ErrZFSUnavailable }, []string{"zfs_module"}},
		{"unsafe and module", func(e *env) {
			e.statusErr = sysexec.ErrZFSUnavailable
			e.mounts = []mountEntry{{Target: "/", Source: "overlay", FSType: "overlay", MajMin: "0:50"}}
		}, []string{"system_disk", "drive_lock", "zfs_module"}},
		{"unreadable", func(e *env) { e.status = "private stderr" }, []string{"zfs_status", "drive_lock"}},
		{"swap only", func(e *env) { e.swapErr = errors.New("private") }, []string{"swap_status", "drive_lock"}},
		{"mounts", func(e *env) { e.findmntErr = errors.New("private") }, []string{"mounts", "drive_lock"}},
		{"pool", func(e *env) {
			e.status = strings.ReplaceAll(zpoolStatus(map[string][]string{"private": {by + "ata-DATA1"}}), "ONLINE", "DEGRADED")
		}, []string{"pool"}},
		{"container", func(e *env) { e.container = "lxc" }, []string{"container"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := failBase()
			tc.mod(&e)
			s, _ := e.build(t)
			inv, err := s.Identify(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got := inv.CheckReasons(); !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestScanFailClosed(t *testing.T) {
	cases := []struct {
		name   string
		mod    func(e *env)
		closed bool
		warn   string
	}{
		{"alles gut", func(e *env) {}, false, ""},
		{"findmnt fehlt", func(e *env) { e.findmntErr = errors.New("kaputt") }, true, "eingehängten Dateisysteme"},
		{"zpool antwortet nicht", func(e *env) { e.statusErr = errors.New("/dev/zfs fehlt") }, true, "ZFS antwortet nicht"},
		{"zpool-Ausgabe kaputt", func(e *env) { e.status = "{kaputt" }, true, "ZFS-Status nicht lesbar"},
		{"zfs nicht installiert", func(e *env) { e.statusErr = sysexec.ErrProgramMissing }, false, "ZFS ist nicht installiert."},
		{"ZFS-Modul fehlt", func(e *env) { e.statusErr = sysexec.ErrZFSUnavailable }, false, "ZFS-Kernelmodul ist nicht geladen"},
		{"Swap virtuell (lxcfs)", func(e *env) {
			e.swaps = noSwap + "none                                    virtual         8388604         0               0\n"
		}, false, ""},
		{"swaps nicht lesbar", func(e *env) { e.swapErr = errors.New("nein") }, true, "Swap"},
		{"swaps kaputt", func(e *env) { e.swaps = "quatsch\n" }, true, "Swap"},
		{"Swap-Partition unbekannt", func(e *env) { e.swaps = noSwap + swapLine("/dev/sdz9", "partition") }, true, "Swap-Gerät"},
		{"Swap-Art unbekannt", func(e *env) { e.swaps = noSwap + swapLine("/dev/sda2", "magic") }, true, "Unbekannte Swap-Art"},
		{"Swap-Datei auf tmpfs", func(e *env) { e.swaps = noSwap + swapLine("/tmp/swapfile", "file") }, false, ""},
		{"Swap-Datei auf /", func(e *env) { e.swaps = noSwap + swapLine("/swapfile", "file") }, false, ""},
		{"Wurzel als overlay", func(e *env) {
			e.mounts = []mountEntry{{Target: "/", Source: "overlay", FSType: "overlay", MajMin: "0:50"}}
			e.swaps = noSwap
		}, true, "Herkunft von /"},
		{"Wurzel fehlt", func(e *env) {
			e.mounts = []mountEntry{{Target: "/tmp", Source: "tmpfs", FSType: "tmpfs", MajMin: "0:26"}}
		}, true, "Wurzeldateisystem"},
		{"Wurzel auf unbekanntem Gerät", func(e *env) {
			e.mounts = []mountEntry{{Target: "/", Source: "/dev/sdz1", FSType: "ext4", MajMin: "8:200"}}
		}, true, "Herkunft von /"},
		{"/boot auf unbekanntem Gerät", func(e *env) {
			e.mounts = append(e.mounts, mountEntry{Target: "/boot", Source: "/dev/sdz2", FSType: "ext4", MajMin: "8:201"})
		}, true, "Herkunft von /boot"},
		{"Wurzel auf ZFS ohne Pool", func(e *env) {
			e.mounts = []mountEntry{{Target: "/", Source: "rpool/ROOT/debian", FSType: "zfs", MajMin: "0:30"}}
		}, true, "Herkunft von /"},
		{"Wurzel auf ZFS, Pool-Gerät unbekannt", func(e *env) {
			e.mounts = []mountEntry{{Target: "/", Source: "rpool/ROOT/debian", FSType: "zfs", MajMin: "0:30"}}
			e.status = zpoolStatus(map[string][]string{"rpool": {by + "ata-WEG-part3"}})
		}, true, "Herkunft von /"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := failBase()
			tc.mod(&e)
			inv, _ := mustScan(t, e)
			if inv.FailClosed != tc.closed {
				t.Fatalf("FailClosed=%v, erwartet %v (Warnungen %v)", inv.FailClosed, tc.closed, inv.Warnings)
			}
			if tc.warn != "" && !strings.Contains(strings.Join(inv.Warnings, " | "), tc.warn) {
				t.Errorf("Warnung %q fehlt: %v", tc.warn, inv.Warnings)
			}
			sdb := disk(t, inv, "/dev/sdb")
			if tc.closed {
				if sdb.Role != RoleBlocked || !strings.Contains(strings.Join(sdb.Reasons, " "), "zur Sicherheit gesperrt") {
					t.Errorf("sdb muss gesperrt sein: %s %v", sdb.Role, sdb.Reasons)
				}
				if err := inv.RequireAvailable([]string{sdb.ByID}); !errors.Is(err, ErrNotAvailable) {
					t.Errorf("RequireAvailable: %v", err)
				}
			} else if sdb.Role != RoleAvailable {
				t.Errorf("sdb: %s %v", sdb.Role, sdb.Reasons)
			}
		})
	}
}

// Im Container (LXC) sieht oraOS die Platten des Hosts, darf sie aber nie
// anfassen: alle gesperrt, mit einem verständlichen Grund statt der
// technischen Prüfgründe – und ohne Warnungsflut.
func TestScanContainer(t *testing.T) {
	e := failBase()
	e.container = "lxc\n"
	e.statusErr = sysexec.ErrZFSUnavailable
	e.swaps = noSwap + "none                                    virtual         8388604         0               0\n"
	e.mounts = []mountEntry{{Target: "/", Source: "/dev/mapper/apps-vm--248--disk--0", FSType: "ext4", MajMin: "253:5"}}
	inv, _ := mustScan(t, e)
	if inv.Container != "lxc" || !inv.FailClosed {
		t.Fatalf("Container=%q FailClosed=%v", inv.Container, inv.FailClosed)
	}
	if len(inv.Warnings) > 0 {
		t.Errorf("keine Prüf-Warnungen im Container erwartet: %v", inv.Warnings)
	}
	for _, d := range inv.Disks {
		if d.Role == RoleSystem {
			continue
		}
		if d.Role != RoleBlocked || !slices.Equal(d.Reasons, []string{ContainerReason}) {
			t.Errorf("%s: %s %v", d.DevPath, d.Role, d.Reasons)
		}
	}
	sdb := disk(t, inv, "/dev/sdb")
	err := inv.RequireAvailable([]string{sdb.ByID})
	if !errors.Is(err, ErrNotAvailable) || !strings.Contains(err.Error(), "Container") {
		t.Errorf("RequireAvailable: %v", err)
	}
}

func TestScanLsblkErrors(t *testing.T) {
	for name, out := range map[string]string{
		"kein JSON":          "nope",
		"ohne blockdevices":  `{}`,
		"unvollständig":      `{"blockdevices":[{"name":"/dev/sda","type":"disk"}]}`,
		"leerer Eintrag":     `{"blockdevices":[null]}`,
		"Kind unvollständig": `{"blockdevices":[{"name":"/dev/sda","kname":"/dev/sda","path":"/dev/sda","maj:min":"8:0","type":"disk","children":[{"name":"x"}]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			e := failBase()
			e.lsblk = []byte(out)
			s, _ := e.build(t)
			if _, err := s.Scan(t.Context()); err == nil {
				t.Fatal("Fehler erwartet")
			}
		})
	}
	e := failBase()
	s, f := e.build(t)
	f2 := sysexectest.New()
	f2.On(sysexec.LsblkJSON(), sysexectest.Response{ExitCode: 1, Stderr: []byte("lsblk: kaputt")})
	s.Run = f2
	if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "Platten konnten nicht gelesen werden") {
		t.Fatalf("Fehler: %v", err)
	}
	_ = f
}

func TestScanBlockedReasons(t *testing.T) {
	e := env{
		lsblk: lsblkJSON(
			dv{Name: "/dev/sda", Type: "disk", MajMin: "8:0", Size: 64_000_000_000, Serial: "SYS1", Kids: []dv{
				{Name: "/dev/sda1", Type: "part", MajMin: "8:1", FSType: "ext4", Mounts: []string{"/"}},
			}},
			dv{Name: "/dev/mmcblk0", Type: "disk", MajMin: "179:0", Size: 32_000_000_000, Serial: "0x1234abcd"},
			dv{Name: "/dev/sdb", Type: "disk", MajMin: "8:16", Size: 1_000_000_000_000, Serial: "RO1", RO: true},
			dv{Name: "/dev/sdc", Type: "disk", MajMin: "8:32", Size: 0, Serial: "CARDREADER1"},
			dv{Name: "/dev/sdd", Type: "disk", MajMin: "8:48", Size: 1_000_000_000_000, Serial: "NOLINK1"},
			dv{Name: "/dev/sdf", Type: "disk", MajMin: "8:80", Size: 1_000_000_000_000, Serial: "ODD#1"},
		),
		mounts: []mountEntry{{Target: "/", Source: "/dev/sda1", FSType: "ext4", MajMin: "8:1"}},
		links: map[string]string{
			by + "ata-SYS1":                    "/dev/sda",
			by + "mmc-SD32G_0x1234abcd":        "/dev/mmcblk0",
			by + "ata-RO1":                     "/dev/sdb",
			by + "usb-Generic_CARDREADER1-0:0": "/dev/sdc",
			// sdd: kein Link; sdf: nur ein Name ohne Seriennummer
			by + "ata-ODD_1": "/dev/sdf",
		},
	}
	inv, _ := mustScan(t, e)
	wantRole(t, inv, "/dev/mmcblk0", RoleBlocked, "Gerätetyp wird nicht unterstützt")
	wantRole(t, inv, "/dev/sdb", RoleBlocked, "schreibgeschützt")
	wantRole(t, inv, "/dev/sdc", RoleBlocked, "keine Größe")
	wantRole(t, inv, "/dev/sdd", RoleBlocked, "Kein eindeutiger Name")
	wantRole(t, inv, "/dev/sdf", RoleBlocked, "Kein eindeutiger Name")
}

func TestScanDuplicateSerials(t *testing.T) {
	e := failBase()
	e.lsblk = lsblkJSON(
		dv{Name: "/dev/sda", Type: "disk", MajMin: "8:0", Size: 64_000_000_000, Serial: "SYS1", Kids: []dv{
			{Name: "/dev/sda1", Type: "part", MajMin: "8:1", FSType: "ext4", Mounts: []string{"/"}},
		}},
		dv{Name: "/dev/sdb", Type: "disk", MajMin: "8:16", Size: 4_000_000_000_000, Serial: "123456789", Tran: "usb"},
		dv{Name: "/dev/sdc", Type: "disk", MajMin: "8:32", Size: 4_000_000_000_000, Serial: "123456789", Tran: "usb"},
	)
	e.mounts = []mountEntry{{Target: "/", Source: "/dev/sda1", FSType: "ext4", MajMin: "8:1"}}
	e.swaps = noSwap
	e.links = map[string]string{
		by + "ata-SYS1":                          "/dev/sda",
		by + "usb-JMicron_Generic_123456789-0:0": "/dev/sdb",
		by + "usb-JMicron_Generic_123456789-0:1": "/dev/sdc",
	}
	inv, _ := mustScan(t, e)
	for _, dev := range []string{"/dev/sdb", "/dev/sdc"} {
		d := wantRole(t, inv, dev, RoleBlocked, "dieselbe Seriennummer")
		if d.ByID == "" {
			t.Errorf("%s: ByID leer", dev)
		}
	}
}

func TestScanDevModeWWN(t *testing.T) {
	mk := func(dev bool) env {
		return env{
			lsblk: lsblkJSON(
				dv{Name: "/dev/vda", Type: "disk", MajMin: "253:0", Size: 20_000_000_000, Serial: "sys", Kids: []dv{
					{Name: "/dev/vda1", Type: "part", MajMin: "253:1", FSType: "ext4", Mounts: []string{"/"}},
				}},
				dv{Name: "/dev/sdb", Type: "disk", MajMin: "8:16", Size: 10_737_418_240, WWN: "0x5000c500a1b2c3d4", Model: "QEMU HARDDISK"},
			),
			mounts: []mountEntry{{Target: "/", Source: "/dev/vda1", FSType: "ext4", MajMin: "253:1"}},
			links: map[string]string{
				by + "virtio-sys":             "/dev/vda",
				by + "wwn-0x5000c500a1b2c3d4": "/dev/sdb",
			},
			dev: dev,
		}
	}
	inv, _ := mustScan(t, mk(true))
	d := wantRole(t, inv, "/dev/sdb", RoleAvailable, "")
	if !d.DevIdentity || d.ByID != by+"wwn-0x5000c500a1b2c3d4" || d.Identity() != "0x5000c500a1b2c3d4" {
		t.Errorf("Entwicklungsmodus: %+v", d)
	}
	inv, _ = mustScan(t, mk(false))
	d = wantRole(t, inv, "/dev/sdb", RoleBlocked, "keine Seriennummer")
	if d.DevIdentity || d.ByID != "" || d.Identity() != "" {
		t.Errorf("Normalbetrieb: %+v", d)
	}
}

func TestProbeSignatures(t *testing.T) {
	e := failBase()
	sdb := by + "ata-DATA1"
	cases := []struct {
		name string
		resp sysexectest.Response
		data bool
		hint string
	}{
		{"leer", sysexectest.Response{}, false, ""},
		{"ZFS-Kennung", sysexectest.Response{Stdout: []byte(`{"signatures":[{"device":"/dev/sdb","offset":"0x3f000","type":"zfs_member","uuid":"123","label":"alt"}]}`)}, true, "Gehörte zum Pool ‚alt‘ – kann importiert werden."},
		{"GPT", sysexectest.Response{Stdout: []byte(`{"signatures":[{"device":"/dev/sdb","offset":"0x200","type":"gpt"},{"device":"/dev/sdb","offset":"0x1fe","type":"PMBR"}]}`)}, true, "Partitionstabelle (GPT)"},
		{"Dateisystem", sysexectest.Response{Stdout: []byte(`{"signatures":[{"device":"/dev/sdb","offset":"0x438","type":"ext4","label":"daten"}]}`)}, true, "Kennung ‚ext4‘ gefunden, Bezeichnung ‚daten‘"},
		{"wipefs scheitert", sysexectest.Response{ExitCode: 1, Stderr: []byte("wipefs: Fehler")}, true, "vorsichtshalber"},
		{"Ausgabe kaputt", sysexectest.Response{Stdout: []byte("{")}, true, "vorsichtshalber"},
		{"Keine Signaturliste", sysexectest.Response{Stdout: []byte("{}")}, true, "vorsichtshalber"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e.wipefs = map[string]sysexectest.Response{sdb: tc.resp}
			inv, _ := mustScan(t, e)
			d := wantRole(t, inv, "/dev/sdb", RoleAvailable, "")
			if d.HasData != tc.data {
				t.Errorf("HasData=%v, erwartet %v (%v)", d.HasData, tc.data, d.DataHints)
			}
			if tc.hint != "" && !strings.Contains(strings.Join(d.DataHints, " | "), tc.hint) {
				t.Errorf("Hinweis %q fehlt: %q", tc.hint, d.DataHints)
			}
			if !tc.data && len(d.DataHints) > 0 {
				t.Errorf("unerwartete Hinweise: %v", d.DataHints)
			}
		})
	}
}

func TestMatchAndRequireAvailable(t *testing.T) {
	inv, _ := mustScan(t, simpleSystem())
	sdb := disk(t, inv, "/dev/sdb")
	nvme := disk(t, inv, "/dev/nvme0n1")
	sda := disk(t, inv, "/dev/sda")
	fps := []Fingerprint{sdb.Fingerprint(), nvme.Fingerprint()}
	if err := inv.Match(fps); err != nil {
		t.Fatal(err)
	}
	if err := inv.Match(nil); err == nil {
		t.Error("leerer Plan muss scheitern")
	}
	for name, mod := range map[string]func(*Fingerprint){
		"Seriennummer": func(f *Fingerprint) { f.Serial = "WD-ZZZ999" },
		"Größe":        func(f *Fingerprint) { f.SizeBytes++ },
		"WWN":          func(f *Fingerprint) { f.WWN = "0x1" },
		"Pfad":         func(f *Fingerprint) { f.ByID = by + "ata-WEG" },
	} {
		fp := sdb.Fingerprint()
		mod(&fp)
		if err := inv.Match([]Fingerprint{fp}); !errors.Is(err, ErrChanged) {
			t.Errorf("%s geändert: %v", name, err)
		}
	}

	if err := inv.RequireAvailable([]string{sdb.ByID, nvme.ByID}); err != nil {
		t.Error(err)
	}
	err := inv.RequireAvailable([]string{sda.ByID})
	if !errors.Is(err, ErrNotAvailable) || !strings.Contains(err.Error(), "Systemplatte") {
		t.Errorf("Systemplatte: %v", err)
	}
	if err := inv.RequireAvailable([]string{by + "ata-WEG"}); !errors.Is(err, ErrUnknownDisk) {
		t.Errorf("unbekannt: %v", err)
	}
	if _, ok := inv.Lookup(""); ok {
		t.Error("Lookup mit leerem Pfad darf nichts finden")
	}
}

func TestPermitCheck(t *testing.T) {
	s, f := simpleSystem().build(t)
	inv, err := s.Scan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sdb := disk(t, inv, "/dev/sdb")
	nvme := disk(t, inv, "/dev/nvme0n1")
	sda := disk(t, inv, "/dev/sda")
	id := func(d *Disk) sysexec.ByID { return sysexec.ByID(d.ByID) }

	wipeB, _ := sysexec.WipefsAll(id(sdb))
	wipeA, _ := sysexec.WipefsAll(id(sda))
	create, err := sysexec.ZpoolCreate("daten", []sysexec.Vdev{{Kind: sysexec.VdevMirror, Disks: []sysexec.ByID{id(sdb), id(nvme)}}}, sysexec.CreateOptions{Ashift: 12})
	if err != nil {
		t.Fatal(err)
	}
	f.On(wipeB, sysexectest.Response{}).On(wipeA, sysexectest.Response{}).On(create, sysexectest.Response{})

	plan := []Fingerprint{sdb.Fingerprint(), nvme.Fingerprint()}
	ctx := sysexec.WithPermit(t.Context(), sysexec.Permit{PlanID: "plan-1", Check: s.PermitCheck(plan)})

	// Ohne Freigabe: abgelehnt.
	if _, err := f.Run(t.Context(), wipeB); !errors.Is(err, sysexec.ErrNoPermit) {
		t.Fatalf("ohne Freigabe: %v", err)
	}
	// Mit Freigabe: erlaubt.
	if _, err := f.Run(ctx, wipeB); err != nil {
		t.Fatalf("wipefs mit Freigabe: %v", err)
	}
	if _, err := f.Run(ctx, create); err != nil {
		t.Fatalf("zpool create mit Freigabe: %v", err)
	}
	// Platte außerhalb des Plans: abgelehnt.
	if _, err := f.Run(ctx, wipeA); err == nil || !strings.Contains(err.Error(), "gehört nicht zu diesem Plan") {
		t.Fatalf("fremde Platte: %v", err)
	}
	// Systemplatte im Plan: trotzdem abgelehnt.
	ctxSys := sysexec.WithPermit(t.Context(), sysexec.Permit{PlanID: "plan-2", Check: s.PermitCheck([]Fingerprint{sda.Fingerprint()})})
	if _, err := f.Run(ctxSys, wipeA); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("Systemplatte: %v", err)
	}
	if got := f.Destructive(); len(got) != 2 {
		t.Errorf("ausgeführt: %v", got)
	}
	if got := f.Denied(); len(got) != 3 {
		t.Errorf("abgelehnt: %v", got)
	}

	// Platte getauscht: gleiche by-id, andere Seriennummer.
	e := simpleSystem()
	e.lsblk = []byte(strings.Replace(string(e.lsblk), `"WD-AAA111"`, `"WD-NEW999"`, 1))
	s2, f2 := e.build(t)
	f2.On(wipeB, sysexectest.Response{})
	ctx2 := sysexec.WithPermit(t.Context(), sysexec.Permit{PlanID: "plan-3", Check: s2.PermitCheck(plan)})
	if _, err := f2.Run(ctx2, wipeB); !errors.Is(err, ErrChanged) {
		t.Fatalf("getauschte Platte: %v", err)
	}
	// Prüfung schlägt fehl, wenn das System inzwischen unklar ist.
	e3 := simpleSystem()
	e3.findmntErr = errors.New("weg")
	s3, f3 := e3.build(t)
	f3.On(wipeB, sysexectest.Response{})
	ctx3 := sysexec.WithPermit(t.Context(), sysexec.Permit{PlanID: "plan-4", Check: s3.PermitCheck(plan)})
	if _, err := f3.Run(ctx3, wipeB); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("unklare Systemplatte: %v", err)
	}
}

func TestChooseByID(t *testing.T) {
	cases := []struct {
		name   string
		links  map[string]string
		serial string
		want   string
	}{
		{"Partition nie", map[string]string{by + "ata-A_S1-part1": "/dev/sda"}, "S1", ""},
		{"Seriennummer vor wwn", map[string]string{by + "wwn-0x1": "/dev/sda", by + "ata-A_S1": "/dev/sda"}, "S1", by + "ata-A_S1"},
		{"wwn vor eui", map[string]string{by + "wwn-0x1": "/dev/sda", by + "nvme-eui.01": "/dev/sda"}, "S1", by + "wwn-0x1"},
		{"eui als letzter Ausweg", map[string]string{by + "nvme-eui.01": "/dev/sda"}, "S1", by + "nvme-eui.01"},
		{"ata vor usb", map[string]string{by + "usb-X_S1-0:0": "/dev/sda", by + "ata-X_S1": "/dev/sda"}, "S1", by + "ata-X_S1"},
		{"Name ohne Seriennummer", map[string]string{by + "ata-X_ANDERS": "/dev/sda"}, "S1", ""},
		{"anderes Gerät", map[string]string{by + "ata-X_S1": "/dev/sdb"}, "S1", ""},
		{"Leerzeichen in Seriennummer", map[string]string{by + "ata-X_WD_123": "/dev/sda"}, " WD  123 ", by + "ata-X_WD_123"},
		{"dm-Namen nie", map[string]string{by + "dm-name-S1": "/dev/sda"}, "S1", ""},
		{"kürzester gewinnt", map[string]string{by + "nvme-X_S1_1": "/dev/sda", by + "nvme-X_S1": "/dev/sda"}, "S1", by + "nvme-X_S1"},
		{"außerhalb by-id nie", map[string]string{"/dev/disk/by-path/ata-X_S1": "/dev/sda"}, "S1", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := chooseByID(tc.links, "/dev/sda", "/dev/sda", tc.serial)
			if string(got) != tc.want || ok != (tc.want != "") {
				t.Errorf("%q %v, erwartet %q", got, ok, tc.want)
			}
		})
	}
}

func TestUdevSerial(t *testing.T) {
	for in, want := range map[string]string{
		"WD-AAA111":     "WD-AAA111",
		"  S1 2  3 ":    "S1_2_3",
		"A/B\\C":        "A_B_C",
		"ä1":            "_1",
		"x#+-.:=@_y":    "x#+-.:=@_y",
		"tab\there":     "tab_here",
		"":              "",
		"Z1Z2\x00\x01Q": "Z1Z2__Q",
	} {
		if got := udevSerial(in); got != want {
			t.Errorf("udevSerial(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

func TestParseSwapsAndFindmnt(t *testing.T) {
	sw, err := parseSwaps([]byte(noSwap + swapLine(`/mnt/mein\040swap`, "file")))
	if err != nil || len(sw) != 1 || sw[0].File != "/mnt/mein swap" || sw[0].Type != "file" {
		t.Fatalf("%+v %v", sw, err)
	}
	if _, err := parseSwaps([]byte("")); err == nil {
		t.Error("leere /proc/swaps muss scheitern (Kopfzeile fehlt)")
	}
	if _, err := parseFindmnt([]byte(`{"filesystems":[]}`)); err == nil {
		t.Error("leere findmnt-Ausgabe muss scheitern")
	}
}

// liveSystem: Installer vom USB-Stick (sdb), Zielplatte sda.
func liveSystem(mediumMounted bool) env {
	mounts := []mountEntry{
		{Target: "/", Source: "overlay", FSType: "overlay", MajMin: "0:30"},
		{Target: "/run", Source: "tmpfs", FSType: "tmpfs", MajMin: "0:25"},
		{Target: "/run/live/rootfs/filesystem.squashfs", Source: "/dev/loop0", FSType: "squashfs", MajMin: "7:0"},
	}
	if mediumMounted {
		mounts = append(mounts, mountEntry{Target: "/run/live/medium", Source: "/dev/sdb1", FSType: "iso9660", MajMin: "8:17"})
	}
	return env{
		lsblk: lsblkJSON(
			dv{Name: "/dev/sda", Type: "disk", MajMin: "8:0", Size: 500_107_862_016, Serial: "S1SYS0001", Model: "Samsung SSD 870 EVO 500GB", Tran: "sata"},
			dv{Name: "/dev/sdb", Type: "disk", MajMin: "8:16", Size: 32_000_000_000, Serial: "USB0001", Model: "Stick", Tran: "usb", PTType: "dos", Kids: []dv{
				{Name: "/dev/sdb1", Type: "part", MajMin: "8:17", Size: 1_500_000_000, FSType: "iso9660", Mounts: []string{"/run/live/medium"}},
				{Name: "/dev/sdb2", Type: "part", MajMin: "8:18", Size: 5_000_000, FSType: "vfat"},
			}},
			dv{Name: "/dev/loop0", Type: "loop", MajMin: "7:0", Size: 1_000_000_000, FSType: "squashfs", Mounts: []string{"/run/live/rootfs/filesystem.squashfs"}},
		),
		mounts: mounts,
		links: map[string]string{
			by + "ata-Samsung_SSD_870_EVO_500GB_S1SYS0001": "/dev/sda",
			by + "usb-Stick_USB0001-0:0":                   "/dev/sdb",
		},
	}
}

func TestScanLiveMedium(t *testing.T) {
	for _, mounted := range []bool{true, false} {
		s, _ := liveSystem(mounted).build(t)
		s.LiveMedium = "/run/live/medium"
		inv, err := s.Identify(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !mounted {
			if !inv.FailClosed {
				t.Fatal("ohne eingehängtes Medium muss die Inventur fail-closed sein")
			}
			wantRole(t, inv, "/dev/sda", RoleBlocked, "")
			continue
		}
		if inv.FailClosed {
			t.Fatalf("Live-System: FailClosed, Warnungen %v", inv.Warnings)
		}
		wantRole(t, inv, "/dev/sdb", RoleSystem, LiveMediumReason)
		wantRole(t, inv, "/dev/sda", RoleAvailable, "")
	}

	// Ohne LiveMedium bleibt ein overlay-/ wie bisher fail-closed.
	s, _ := liveSystem(true).build(t)
	inv, err := s.Identify(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !inv.FailClosed {
		t.Fatal("overlay-/ ohne LiveMedium muss fail-closed sein")
	}
}

// Start von DVD (QEMU -cdrom): Quelle des Mediums ist /dev/sr0. Das Laufwerk
// wird nicht angezeigt, die Inventur bleibt aber gültig.
func TestScanLiveMediumDVD(t *testing.T) {
	e := liveSystem(false)
	e.lsblk = lsblkJSON(
		dv{Name: "/dev/vda", Type: "disk", MajMin: "254:0", Size: 20_000_000_000, Serial: "ORATEST1", Model: "", Tran: ""},
		dv{Name: "/dev/sr0", Type: "rom", MajMin: "11:0", Size: 1_500_000_000, Model: "QEMU DVD-ROM", Serial: "QM00003", FSType: "iso9660", Mounts: []string{"/run/live/medium"}},
		dv{Name: "/dev/loop0", Type: "loop", MajMin: "7:0", Size: 1_000_000_000, FSType: "squashfs", Mounts: []string{"/run/live/rootfs/filesystem.squashfs"}},
	)
	e.mounts = append(e.mounts, mountEntry{Target: "/run/live/medium", Source: "/dev/sr0", FSType: "iso9660", MajMin: "11:0"})
	e.links = map[string]string{by + "virtio-ORATEST1": "/dev/vda"}
	e.statusErr = sysexec.ErrZFSUnavailable // Live-System: Modul absichtlich entfernt
	s, _ := e.build(t)
	s.LiveMedium = "/run/live/medium"
	inv, err := s.Identify(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if inv.FailClosed {
		t.Fatalf("DVD-Start: FailClosed, Warnungen %v", inv.Warnings)
	}
	if len(inv.Warnings) != 0 {
		t.Errorf("DVD-Start: unerwartete Warnungen %v", inv.Warnings)
	}
	wantRole(t, inv, "/dev/vda", RoleAvailable, "")
	for _, d := range inv.Disks {
		if d.DevPath == "/dev/sr0" {
			t.Fatal("DVD-Laufwerk darf nicht als Platte erscheinen")
		}
	}
}

func TestPiBootPartitionProtected(t *testing.T) {
	e := simpleSystem()
	e.mounts = append(e.mounts, mountEntry{Target: "/boot/firmware", Source: "/dev/sdc1", FSType: "vfat", MajMin: "8:33"})
	inv, _ := mustScan(t, e)
	wantRole(t, inv, "/dev/sdc", RoleSystem, "Enthält den Systemstart (/boot/firmware).")
}
