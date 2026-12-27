package apps

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMetricsDiskAndRates(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "data")
	if err := os.WriteFile(file, make([]byte, 8192), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(file, 1<<30); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(file, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/", filepath.Join(root, "outside")); err != nil {
		t.Fatal(err)
	}
	size, err := allocatedBytes(t.Context(), root)
	if err != nil || size <= 0 || size > 1<<20 {
		t.Fatal(size, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = allocatedBytes(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	snap := func(id string, rx int64) usageSnapshot {
		return usageSnapshot{"app": {runningIDs: []string{id}, containerUsage: containerUsage{rx: &rx, tx: new(int64(0))}}}
	}
	prev := snap("a", 30)
	for i, cur := range []usageSnapshot{snap("a", 130), snap("b", 400), snap("a", 10)} {
		cur.rates(prev, 10*time.Second)
		if i == 0 && (*cur["app"].rxRate != 10 || *cur["app"].txRate != 0) || i > 0 && cur["app"].rxRate != nil {
			t.Fatal(i)
		}
	}
}
