package storage

import (
	"context"
	"os"
	"strings"
	"testing"

	"oraos/internal/sysexec"
	"oraos/internal/zfs"
)

// Ein nicht eingehängter Ordner hat keinen nutzbaren Pfad, der eingestellte
// bleibt aber bekannt, damit ihn niemand beschreibt.
func TestDatasetOffline(t *testing.T) {
	d := zfs.Dataset{Name: "tank/a", Pool: "tank", Mountpoint: "/mnt/tank/a"}
	if got := toDataset(d, 0, nil); got.Mountpoint != "/mnt/tank/a" || got.Offline != "" {
		t.Errorf("eingehängt: %+v", got)
	}
	d.Unmounted = true
	if got := toDataset(d, 0, nil); got.Mountpoint != "" || got.Offline != "/mnt/tank/a" {
		t.Errorf("nicht eingehängt: %+v", got)
	}
}

type listRunner struct{ out string }

func (r listRunner) Run(context.Context, sysexec.Cmd) (sysexec.Result, error) {
	return sysexec.Result{Stdout: []byte(r.out)}, nil
}

// „legacy“ ist kein Pfad: Samba bekäme sonst einen relativen Ordner.
func TestMountsOnlyAbsolute(t *testing.T) {
	raw, err := os.ReadFile("../zfs/testdata/list_datasets.json")
	if err != nil {
		t.Fatal(err)
	}
	const mp = `"value": "/mnt/tank/fotos"`
	if !strings.Contains(string(raw), mp) {
		t.Fatal("Testdaten passen nicht")
	}
	for value, want := range map[string]string{"/mnt/tank/fotos": "/mnt/tank/fotos", "legacy": "", "none": ""} {
		s := &Service{Run: listRunner{strings.Replace(string(raw), mp, `"value": "`+value+`"`, 1)}}
		got, err := s.Mounts(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if p, ok := got["tank/fotos"]; !ok || p != want {
			t.Errorf("%s: %q, %v", value, p, ok)
		}
	}
}
