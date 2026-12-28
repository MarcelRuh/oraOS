package disks

import "testing"

func TestUSBVolumeIdentity(t *testing.T) {
	d := &Disk{Serial: "XYZ", ByID: "/dev/disk/by-id/usb-Disk_XYZ"}
	child := &node{Type: "part", KName: "/dev/sdb1", UUID: "ABC", Size: 1000, FSType: "ntfs"}
	parent := &node{KName: "/dev/sdb", Children: []*node{child}}
	resolve := func(path string) (string, error) {
		if path != d.ByID+"-part1" {
			t.Fatal(path)
		}
		return child.KName, nil
	}
	vs := usbVolumes(d, parent, resolve)
	if len(vs) != 1 || vs[0].FS != "ntfs3" {
		t.Fatal(vs)
	}
	child.UUID = "DEF"
	if usbVolumes(d, parent, resolve)[0].ID == vs[0].ID {
		t.Fatal("Neue UUID übersehen")
	}
	if len(usbVolumes(d, parent, func(string) (string, error) { return "/dev/sda1", nil })) != 0 {
		t.Fatal("Falscher Link akzeptiert")
	}
	child.FSType = "zfs_member"
	if len(usbVolumes(d, parent, resolve)) != 0 {
		t.Fatal("Pool akzeptiert")
	}
}

func TestUSBEncryptedWholeAndPartition(t *testing.T) {
	d := &Disk{Serial: "XYZ", ByID: "/dev/disk/by-id/usb-Disk_XYZ"}
	for _, partition := range []bool{false, true} {
		vol := &node{Type: "disk", KName: "/dev/sdb", UUID: "ABC", Size: 1000, FSType: "crypto_LUKS"}
		root, dev := vol, d.ByID
		if partition {
			vol.Type = "part"
			vol.KName += "1"
			dev += "-part1"
			root = &node{KName: "/dev/sdb", Children: []*node{vol}}
		}
		resolve := func(path string) (string, error) {
			if path != dev {
				t.Fatal(path)
			}
			return vol.KName, nil
		}
		locked := volumeCandidates(d, root, resolve, true)
		if len(locked) != 1 || len(usbVolumes(d, root, resolve)) != 0 {
			t.Fatal(locked)
		}
		vol.Children = []*node{{Type: "crypt", FSType: "ext4", UUID: "inner", Size: 900}}
		open := volumeCandidates(d, root, resolve, true)
		if len(open) != 1 || open[0] != locked[0] {
			t.Fatal(open)
		}
		vol.Children[0].Type = "lvm"
		if len(volumeCandidates(d, root, resolve, true)) != 0 {
			t.Fatal("unrelated holder")
		}
	}
}
