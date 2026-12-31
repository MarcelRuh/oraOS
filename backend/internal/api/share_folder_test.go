package api

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"oraos/internal/shares"
	"oraos/internal/single"
)

type shareDisk struct{}

func (shareDisk) Status() (single.View, error) {
	return single.View{Disks: []single.Disk{{Online: true, Name: "Archiv", ByID: "test-1", Path: single.Files}}}, nil
}

// Ein unter „Dateien“ angelegtes Verzeichnis lässt sich auch auf einem
// Rechner ohne ZFS direkt zum Netzlaufwerk machen.
func TestShareFolderFromFiles(t *testing.T) {
	e, _ := toolsEnv(t)
	base := t.TempDir()
	fs := e.srv.Files
	fs.Single = shareDisk{}
	fs.HostPath = func(p string) string { return filepath.Join(base, p) }
	if err := os.MkdirAll(fs.HostPath(single.Files), 0755); err != nil {
		t.Fatal(err)
	}
	e.srv.Shares = &shares.Service{Store: e.st, Run: e.fs, Folders: fs.ShareFolders, Dev: true, ConfPath: filepath.Join(base, "smb.conf"), Prepare: func(string) error { return nil }}
	e.setup()
	p := single.Files
	for _, part := range []string{"Medien", "Filme März"} {
		var created struct{ Path string }
		e.call("POST", "/api/v1/files/folder", map[string]string{"path": p, "name": part}, 201, &created)
		if created.Path != p+"/"+part {
			t.Fatal(created)
		}
		p = created.Path
	}
	const api = "/api/v1/shares"
	input := map[string]any{"name": "Filme", "dataset": "", "folderPath": single.Files}
	e.fail("POST", api, input, 400, "invalid_share_folder")
	input["folderPath"] = p
	var sh shares.Share
	e.call("POST", api, input, 201, &sh)
	if sh.ID == 0 || sh.Path != p || sh.FolderPath != p || sh.Dataset != "" {
		t.Fatal(sh)
	}
	item := api + "/" + strconv.FormatInt(sh.ID, 10)
	input["name"] = "Kino"
	e.call("PUT", item, input, 200, nil)
	var list struct{ Shares []shares.Share }
	e.call("GET", api, nil, 200, &list)
	if len(list.Shares) != 1 || list.Shares[0].Name != "Kino" || list.Shares[0].Path != p {
		t.Fatal(list)
	}
	e.call("DELETE", item, nil, 204, nil)
	if _, err := os.Stat(fs.HostPath(p)); err != nil {
		t.Fatal(err)
	}
}
