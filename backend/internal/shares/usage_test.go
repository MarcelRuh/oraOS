package shares

import (
	"oraos/internal/storage"
	"oraos/internal/store"
	"testing"
)

func TestShareUsage(t *testing.T) {
	datasets := []storage.Dataset{
		{Name: "tank", Mountpoint: "/tank", UsedBytes: 10, AvailableBytes: 30},
		{Name: "tank/photos", Mountpoint: "/tank/photos", UsedBytes: 8},
	}
	shares := []store.Share{
		{Name: "root", Dataset: "tank", Access: []store.ShareAccess{{Kind: "group", ID: 9}}},
		{Name: "album", Dataset: "tank/photos", Guest: true},
		{Name: "album2", Dataset: "tank/photos", Access: []store.ShareAccess{{Kind: "user", ID: 2}}},
		{Name: "offline", Dataset: "other"},
		{Name: "part", FolderPath: "/tank/photos/part", FolderSource: "tank/photos"},
	}
	users := []store.User{{ID: 1}, {ID: 2}, {ID: 3, Role: store.RoleAdmin}, {ID: 4, Disabled: true}}
	got := summarizeSpace(datasets, shares, users, map[int64][]int64{1: {9}})
	if got.Shares[4].Known || got.Shares[4].FolderPath != "/tank/photos/part" {
		t.Fatal(got.Shares[4])
	}
	if len(got.Users) != 3 || got.Users[0].Used != 10 || got.Users[1].Used != 8 || len(got.Users[1].Shares) != 2 || got.Users[2].Used != 10 || !got.Users[2].Unknown || got.Shares[3].Known || got.Shares[0].Free != 30 {
		t.Fatal(got)
	}
}
