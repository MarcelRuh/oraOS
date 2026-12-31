package storage

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"oraos/internal/sysexec"
)

type inventoryRunner struct {
	snapshots     []byte
	calls         int
	snapshotProps string
}

func (r *inventoryRunner) Run(_ context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	r.calls++
	if slices.Contains(c.Args(), "snapshot") {
		args := c.Args()
		r.snapshotProps = args[len(args)-1]
		return sysexec.Result{Stdout: r.snapshots}, nil
	}
	return sysexec.Result{Stdout: []byte(`{"output_version":{},"datasets":{"tank":{"properties":{"mounted":{"value":"yes"},"mountpoint":{"value":"/mnt/tank"},"available":{"value":200},"used":{"value":123}}},"tank/a":{"properties":{"mounted":{"value":"no"},"mountpoint":{"value":"/mnt/tank/a"},"org.oraos:kind":{"value":"app"}}}}}`)}, nil
}

func TestFileDatasets(t *testing.T) {
	r := &inventoryRunner{}
	s := Service{Run: r, ShareNames: func(context.Context) map[string][]string { t.Error("Freigaben abgefragt"); return nil }}
	got, err := s.FileDatasets(t.Context())
	if err != nil || len(got) != 2 || got[0].Name != "tank" || got[0].AvailableBytes != 200 || got[0].UsedBytes != 123 || got[0].Mountpoint != "/mnt/tank" || got[1].Offline != "/mnt/tank/a" || got[1].Mountpoint != "" || got[1].Kind != "app" {
		t.Fatalf("Ordner: %+v, %v", got, err)
	}
	if r.calls != 1 {
		t.Errorf("%d statt einer ZFS-Abfrage", r.calls)
	}
}

func TestDatasetOnlyCountsSnapshotNames(t *testing.T) {
	r := &inventoryRunner{snapshots: []byte(`{"output_version":{},"datasets":{"tank@s1":{},"entry":{"name":"tank/a@s2"},"tank/a@s3":{},"tank":{}}}`)}
	s := Service{Run: r}
	ds, err := s.Datasets(t.Context())
	if err != nil || len(ds) != 2 || ds[0].SnapshotCount != 1 || ds[1].SnapshotCount != 2 {
		t.Fatalf("Anzahl: %+v, %v", ds, err)
	}
	if r.snapshotProps != "name" {
		t.Errorf("Zu viele Schnappschussfelder: %s", r.snapshotProps)
	}
	r.snapshots = []byte(`{"output_version":{},"datasets":{"tank@s1":null}}`)
	if _, err = s.Datasets(t.Context()); err == nil {
		t.Error("ungültige Antwort akzeptiert")
	}
}

func BenchmarkFileDatasets(b *testing.B) {
	var raw strings.Builder
	raw.WriteString(`{"output_version":{},"datasets":{`)
	for i := range 1000 {
		if i > 0 {
			raw.WriteByte(',')
		}
		fmt.Fprintf(&raw, `"tank@s%d":{"properties":{"used":{"value":1},"creation":{"value":1}}}`, i)
	}
	raw.WriteString("}}")
	s := Service{Run: &inventoryRunner{snapshots: []byte(raw.String())}}
	b.Run("files", func(b *testing.B) {
		for b.Loop() {
			ds, err := s.FileDatasets(b.Context())
			if err != nil || len(ds) != 2 {
				b.Fatal(err)
			}
		}
	})
	b.Run("full", func(b *testing.B) {
		for b.Loop() {
			ds, err := s.Datasets(b.Context())
			if err != nil || len(ds) != 2 || ds[0].SnapshotCount != 1000 {
				b.Fatal(err)
			}
		}
	})
}
