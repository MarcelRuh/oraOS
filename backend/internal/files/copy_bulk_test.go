package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

func TestCopyBulkWrites(t *testing.T) {
	e := newEnv(t)
	const name = "film"
	// Unterschiedliche Blöcke und ein kurzer Rest decken vertauschte oder
	// vor dem Ende eines Schreibvorgangs wiederverwendete Puffer auf.
	data := make([]byte, 5<<20+123)
	for i := range data {
		data[i] = byte(i>>17) ^ byte(i)
	}
	if err := os.WriteFile(filepath.Join(e.data, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	var m copyMeasure
	copyOnce := func(ctx context.Context) error {
		_, err := e.s.copyOne(ctx, actor, "/DATA/"+name, "/tank/media", CopyOptions{OnConflict: "ask"}, &m)
		return err
	}
	if err := copyOnce(t.Context()); err != nil || m.size != int64(len(data)) {
		t.Fatalf("Scan: %d, %v", m.size, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var written, calls int
	m.written = func(n int) { written += n; cancel() }
	if copyOnce(ctx) == nil || written == 0 || written >= len(data) {
		t.Fatalf("Abbruch bei %d", written)
	}
	dst := filepath.Join(e.tank, "media")
	if files, err := os.ReadDir(dst); err != nil || len(files) != 0 {
		t.Fatalf("Zwischenstände: %v %v", files, err)
	}
	written = 0
	m.written = func(n int) { written += n; calls++ }
	if err := copyOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dst, name)); err != nil || !bytes.Equal(got, data) || written != len(data) {
		t.Fatalf("Inhalt oder Fortschritt falsch: %d, %v", written, err)
	}
	if calls > 6 {
		t.Errorf("%d einzelne Schreibvorgänge für 5 MiB und Rest", calls)
	}
}

func TestCopyBulkSmallFiles(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.data, "Fotos")
	if err := os.MkdirAll(filepath.Join(dir, "Reise"), 0755); err != nil {
		t.Fatal(err)
	}
	photos := make(map[string]string)
	for i := range 75 {
		name := fmt.Sprintf("%02d.jpg", i)
		if i%2 == 0 {
			name = filepath.Join("Reise", name)
		}
		photos[name] = "Bild " + name
		write(t, filepath.Join(dir, name), photos[name])
	}
	var m copyMeasure
	copyOnce := func(ctx context.Context) error {
		_, err := e.s.copyOne(ctx, actor, "/DATA/Fotos", "/tank/media", CopyOptions{}, &m)
		return err
	}
	if err := copyOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls int
	m.written = func(int) {
		calls++
		if calls == 35 {
			cancel()
		}
	}
	if copyOnce(ctx) == nil {
		t.Fatal("Abbruch übergangen")
	}
	dst := filepath.Join(e.tank, "media")
	if files, err := os.ReadDir(dst); err != nil || len(files) != 0 {
		t.Fatalf("Reste nach Abbruch: %v %v", files, err)
	}
	var total int64
	m.written = func(n int) { total += int64(n) }
	if err := copyOnce(t.Context()); err != nil || total != m.size {
		t.Fatalf("Kopie: %v, %d/%d", err, total, m.size)
	}
	for name, want := range photos {
		if got, err := os.ReadFile(filepath.Join(dst, "Fotos", name)); err != nil || string(got) != want {
			t.Fatalf("%s: %q, %v", name, got, err)
		}
	}
}

type bulkWriteFunc func([]byte) (int, error)

func (f bulkWriteFunc) Write(p []byte) (int, error) { return f(p) }

type slowSource struct{ io.Reader }

func (s slowSource) Read(p []byte) (int, error) {
	time.Sleep(time.Second)
	return s.Reader.Read(p)
}

func TestCopyAheadOverlap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// 4 Blöcke mit je einer virtuellen Sekunde Lesen und Schreiben.
		// Seriell wären es 8. Auch das Ende der Quelle wird respektiert.
		const payload = "1234567890123"
		in := bytes.NewBufferString(payload + "Rest")
		var out bytes.Buffer
		writer := bulkWriteFunc(func(p []byte) (int, error) {
			time.Sleep(time.Second)
			return out.Write(p)
		})
		start := time.Now()
		if err := copyAhead(t.Context(), writer, slowSource{in}, int64(len(payload)), make([]byte, 8)); err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed != 5*time.Second || out.String() != payload || in.String() != "Rest" {
			t.Fatalf("Dauer %v, Ziel %q, Rest %q", elapsed, out.String(), in.String())
		}
	})
}

func TestCopyAheadErrors(t *testing.T) {
	for _, tt := range []struct {
		reader io.Reader
		writer io.Writer
		want   error
	}{
		{bytes.NewBufferString("1234"), io.Discard, io.ErrUnexpectedEOF},
		{bytes.NewBufferString("12345"), io.Discard, io.ErrUnexpectedEOF},
		{io.MultiReader(bytes.NewBufferString("1234"), iotest.ErrReader(unix.EIO)), io.Discard, unix.EIO},
		{bytes.NewBufferString("123456789"), bulkWriteFunc(func([]byte) (int, error) { return 1, nil }), io.ErrShortWrite},
		{bytes.NewBufferString("123456789"), bulkWriteFunc(func([]byte) (int, error) { return 0, unix.ENOSPC }), unix.ENOSPC},
	} {
		if err := copyAhead(t.Context(), tt.writer, tt.reader, 9, make([]byte, 8)); !errors.Is(err, tt.want) {
			t.Errorf("Fehler %v, erwartet %v", err, tt.want)
		}
	}
}

func TestCopyBulkFlushFailure(t *testing.T) {
	dir := t.TempDir()
	create := func() *os.File {
		t.Helper()
		f, err := os.CreateTemp(dir, "part")
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	broken, rest := create(), create()
	defer rest.Close()
	if err := broken.Close(); err != nil {
		t.Fatal(err)
	}
	x := fileCopy{pending: []*os.File{broken, rest}}
	if err := x.flush(nil); err == nil || len(x.pending) != 0 {
		t.Fatalf("Fehler %v, noch %d Dateien", err, len(x.pending))
	}
	if _, err := rest.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Datei blieb nach Fehler offen: %v", err)
	}
}
