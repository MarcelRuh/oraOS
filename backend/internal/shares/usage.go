package shares

import (
	"context"
	"slices"
	"strings"

	"oraos/internal/storage"
	"oraos/internal/store"
)

type Space struct {
	Name       string `json:"name"`
	Dataset    string `json:"dataset"`
	FolderPath string `json:"folderPath,omitempty"`
	Used       uint64 `json:"used"`
	Free       uint64 `json:"free"`
	Known      bool   `json:"known"`
}
type AccountSpace struct {
	Name    string   `json:"name"`
	Shares  []string `json:"shares"`
	Used    uint64   `json:"used"`
	Unknown bool     `json:"unknown"`
}
type Usage struct {
	Shares []Space        `json:"shares"`
	Users  []AccountSpace `json:"users"`
}

// Samba writes as oraos-share. Report accessible storage, never guess which
// SMB login created a file. ZFS used includes child datasets, so count once.
func summarizeSpace(ds []storage.Dataset, shares []store.Share, users []store.User, groups map[int64][]int64) Usage {
	out := Usage{Shares: []Space{}, Users: []AccountSpace{}}
	sizes := map[string]storage.Dataset{}
	for _, d := range ds {
		sizes[d.Name] = d
	}
	for _, sh := range shares {
		d, ok := sizes[sh.Dataset]
		out.Shares = append(out.Shares, Space{Name: sh.Name, Dataset: sh.Dataset, FolderPath: sh.FolderPath, Used: d.UsedBytes, Free: d.AvailableBytes, Known: ok && d.Mountpoint != ""})
	}
	for _, u := range users {
		if u.Disabled {
			continue
		}
		row := AccountSpace{Name: u.Name, Shares: []string{}}
		mine := map[int64]bool{}
		for _, gid := range groups[u.ID] {
			mine[gid] = true
		}
		datasets := map[string]bool{}
		for i, sh := range shares {
			if !u.IsAdmin() && !visible(sh, u.ID, mine) {
				continue
			}
			row.Shares = append(row.Shares, sh.Name)
			if !out.Shares[i].Known {
				row.Unknown = true
				continue
			}
			datasets[sh.Dataset] = true
		}
		for name := range datasets {
			parent := false
			for other := range datasets {
				if strings.HasPrefix(name, other+"/") {
					parent = true
					break
				}
			}
			if !parent {
				row.Used += sizes[name].UsedBytes
			}
		}
		slices.Sort(row.Shares)
		out.Users = append(out.Users, row)
	}
	return out
}

func (s *Service) Usage(ctx context.Context) (Usage, error) {
	shares, err := s.Store.ListShares(ctx)
	if err != nil {
		return Usage{}, err
	}
	users, err := s.Store.ListUsers(ctx)
	if err != nil {
		return Usage{}, err
	}
	groups, err := s.Store.UserGroups(ctx)
	if err != nil {
		return Usage{}, err
	}
	ds, err := s.Storage.FileDatasets(ctx)
	if err != nil {
		return Usage{}, err
	}
	return summarizeSpace(ds, shares, users, groups), nil
}
