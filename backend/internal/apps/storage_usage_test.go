package apps

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStorageUsage(t *testing.T) {
	e := newMoveEnv(t)
	if err := os.WriteFile(filepath.Join(e.appData(t, SystemDisk, "nextcloud"), "gross"), make([]byte, 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := e.s.StorageUsage(t.Context())
	if err != nil || len(got.Apps) != 1 || got.At == 0 {
		t.Fatalf("Speicher = %+v %v", got, err)
	}
	if a := got.Apps[0]; a.ID != "nextcloud" || a.Pool != SystemDisk || a.DataBytes == nil || *a.DataBytes < 1<<20 {
		t.Errorf("App = %+v", a)
	}
	// Eine zweite Messung gleichzeitig würde die Platte doppelt belasten.
	e.s.disk.mu.Lock()
	_, err = e.s.StorageUsage(t.Context())
	e.s.disk.mu.Unlock()
	if status(err) != 409 {
		t.Errorf("gleichzeitig: %v", err)
	}
}
