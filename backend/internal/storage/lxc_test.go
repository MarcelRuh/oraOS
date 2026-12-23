package storage

import (
	"context"
	"os"
	"strings"
	"testing"

	"oraos/internal/sysexec"
)

type missingZFS struct{}

func (missingZFS) Run(context.Context, sysexec.Cmd) (sysexec.Result, error) {
	return sysexec.Result{}, sysexec.ErrProgramMissing
}

func TestLXCFailClosed(t *testing.T) {
	if !(&Service{Run: missingZFS{}}).LXCInUse(t.Context(), "tank") {
		t.Fatal("Löschen trotz fehlender ZFS-Prüfung möglich")
	}
}

func TestIsolateIncusStorage(t *testing.T) {
	raw, err := os.ReadFile("../zfs/testdata/list_datasets.json")
	if err != nil {
		t.Fatal(err)
	}
	root := "tank/oraos-lxc-" + strings.Repeat("a", 26)
	for _, name := range []string{root, root + "/containers/oraos_gast"} {
		s := &Service{Run: listRunner{strings.ReplaceAll(string(raw), "tank/fotos", name)}}
		if !s.LXCInUse(t.Context(), "tank") || s.LXCInUse(t.Context(), "frei") || s.LXCInUse(t.Context(), "tank/daten") {
			t.Fatal(name)
		}
		all, err := s.rawDatasets(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range all {
			if d.Name == name {
				t.Fatal("Internes Dataset sichtbar")
			}
		}
		mounts, err := s.Mounts(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := mounts[name]; ok {
			t.Fatal("Interner Einhängepunkt sichtbar")
		}
		if _, err := sysexec.ParseDatasetName(name); err == nil {
			t.Fatal("Interner Name freigegeben")
		}
	}
	if sysexec.LXCDataset("tank/oraos-lxc-fotos") {
		t.Fatal("Nutzerordner ausgeblendet")
	}
}
