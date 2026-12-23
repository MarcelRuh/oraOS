package backupdest

import (
	"bytes"
	"io"
	"testing"

	"golang.org/x/sys/unix"
)

func TestWebDAVCache(t *testing.T) {
	var dst bytes.Buffer
	fs := unix.Statfs_t{Bsize: 4096, Bavail: 2 << 18}
	w := cacheWriter{dst: &dst, stat: func(_ string, info *unix.Statfs_t) error { *info = fs; return nil }}
	if _, err := w.Write(make([]byte, cacheStep)); err != nil {
		t.Fatal(err)
	}
	fs.Bavail = 1 << 18
	if n, err := w.Write([]byte("X")); err == nil || n != 0 || dst.Len() != cacheStep {
		t.Fatal("Platzreserve unterschritten")
	}
	fs.Bavail = 2 << 18
	fs.Type = unix.TMPFS_MAGIC
	if err := w.check(0); err == nil {
		t.Fatal("RAM-Dateisystem akzeptiert")
	}
	if out, err := ArchiveWriter("/DATA", io.Discard); err != nil || out != io.Discard {
		t.Fatal("lokales Ziel betroffen")
	}
}
