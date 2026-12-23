package api

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// Keine echte Wartezeit. Nur unbenutzte Übertragungen dürfen ablaufen.
func TestChunkExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c chunkStore
		key := chunkKey{1, 2, "upload"}
		u, ok := c.take(key, true)
		if !ok || u == nil {
			t.Fatal("Auftrag fehlt")
		}
		if _, ok := c.take(key, true); ok {
			t.Fatal("gleichzeitiges Schreiben zugelassen")
		}
		if other, _ := c.take(chunkKey{1, 3, "upload"}, false); other != nil {
			t.Fatal("Auftrag aus fremder Sitzung")
		}
		r, w := io.Pipe()
		defer r.Close()
		u.pipe = w
		u.done = make(chan chunkResult, 1)
		u.done <- chunkResult{err: context.Canceled}
		c.release(key, u)
		time.Sleep(chunkTTL - time.Second)
		if v, ok := c.take(key, false); !ok || v != u {
			t.Fatal("vorzeitig abgelaufen")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if u.pipe == nil {
			t.Fatal("aktive Übertragung abgebrochen")
		}
		c.release(key, u)
		time.Sleep(chunkTTL + time.Second)
		synctest.Wait()
		if v, _ := c.take(key, false); v != nil {
			t.Fatal("Eintrag nicht entfernt")
		}
		if _, err := r.Read(make([]byte, 1)); err != context.Canceled {
			t.Fatalf("abgelaufene Übertragung nicht abgebrochen: %v", err)
		}
	})
}

func TestDrainFiles(t *testing.T) {
	e, root := shareEnv(t)
	e.setup()
	const url = "/api/v1/files/chunk?id=0123456789abcdef0123456789abcdef&name=test&path=/DATA&size=6&offset=0"
	e.call("POST", url, "abc", 200, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := e.srv.DrainFiles(ctx); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
		t.Fatalf("Unvollständige Dateien nach dem Beenden: %v, %v", entries, err)
	}
	e.call("POST", url, "abc", 409, nil)
}

func TestFileChunk(t *testing.T) {
	e, root := shareEnv(t)
	e.setup()
	const url = "/api/v1/files/chunk?id=0123456789abcdef0123456789abcdef&name=test&path=/DATA&size=6"
	var result struct {
		Offset int64
		Path   string
	}
	e.call("POST", url+"&offset=0", "abc", 200, &result)
	if result.Offset != 3 {
		t.Fatal(result)
	}
	if _, err := os.Stat(filepath.Join(root, "test")); !os.IsNotExist(err) {
		t.Fatal("unvollständige Datei sichtbar")
	}
	var listing struct{ Entries []struct{ Name string } }
	e.call("GET", "/api/v1/files?path=/DATA", nil, 200, &listing)
	if len(listing.Entries) != 1 {
		t.Fatalf("Unerwartete Einträge während des Uploads: %v", listing.Entries)
	}
	e.call("POST", url+"&offset=0", "abc", 409, nil)
	e.call("POST", url+"&offset=3", "1234", 400, nil)
	e.call("POST", url+"&op=cancel", nil, 200, nil)
	e.call("POST", url+"&op=status", nil, 200, &result)
	if result.Offset != 0 {
		t.Fatal(result)
	}
	e.call("POST", url+"&offset=0", "123", 200, nil)
	e.call("POST", url+"&op=status", nil, 200, &result)
	if result.Offset != 3 {
		t.Fatal(result)
	}
	e.call("POST", url+"&offset=3", "456", 200, nil)
	e.call("POST", url+"&op=status", nil, 200, &result)
	if result.Offset != 6 || result.Path != "/DATA/test" {
		t.Fatal(result)
	}
	if b, err := os.ReadFile(filepath.Join(root, "test")); err != nil || string(b) != "123456" {
		t.Fatal(string(b), err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 2 {
		t.Fatal(entries)
	}
}
