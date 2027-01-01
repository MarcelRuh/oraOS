package files

import (
	"context"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"oraos/internal/svc"
)

const (
	copyBlock      = 1 << 20
	smallBlock     = 128 << 10
	syncGroup      = 32
	writeWindow    = 4 << 20
	smallFileLimit = 256 << 10
)

// Ein Arbeitsbereich je Auftrag, auch wenn tausende Dateien einzeln
// ausgewählt wurden. Kleine Kopien brauchen keinen zweiten Puffer.
type copyBuffer struct{ data []byte }

func (b *copyBuffer) transfer(ctx context.Context, w io.Writer, in *os.File, size int64) error {
	if size == 0 {
		return nil
	}
	if size < 2*copyBlock {
		if len(b.data) == 0 {
			b.data = make([]byte, smallBlock)
		}
		return copyExact(w, svc.ContextReader(ctx, in), size, b.data[:smallBlock])
	}
	if len(b.data) < 2*copyBlock {
		b.data = make([]byte, 2*copyBlock)
	}
	_ = unix.Fadvise(int(in.Fd()), 0, 0, unix.FADV_SEQUENTIAL)
	return copyAhead(ctx, w, in, size, b.data)
}

// Während das Ziel schreibt, liest die Quelle schon den nächsten Block.
// Der ungepufferte Kanal gibt Puffer 1 erst wieder frei, wenn der Schreiber
// Puffer 2 abholt. Nur der Schreiber meldet Fortschritt.
func copyAhead(ctx context.Context, w io.Writer, r io.Reader, size int64, buf []byte) error {
	blocks := make(chan []byte)
	stop := make(chan struct{})
	done := make(chan struct{})
	var readErr error
	go func() {
		defer close(done)
		defer close(blocks)
		half := len(buf) / 2
		for start := 0; size > 0; start = half - start {
			if readErr = ctx.Err(); readErr != nil {
				return
			}
			n := min(int64(half), size)
			end := start + int(n)
			p := buf[start:end:end]
			if _, readErr = io.ReadFull(r, p); readErr != nil {
				if readErr == io.EOF {
					readErr = io.ErrUnexpectedEOF
				}
				return
			}
			size -= n
			select {
			case blocks <- p:
			case <-stop:
				return
			}
		}
	}()
	// Auch bei ENOSPC oder Abbruch darf das nächste Kopieren erst nach Ende
	// des Lesens dieselben Puffer und Dateideskriptoren verwenden.
	defer func() { close(stop); <-done }()
	for p := range blocks {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n != len(p) {
			return io.ErrShortWrite
		}
	}
	return readErr
}

// Einige Dateisysteme und Dienstumgebungen unterstützen den Hinweis
// nicht. Bei echten Schreibfehlern darf die Kopie nicht sichtbar werden.
func startWriteback(f *os.File, offset, length int64) error {
	err := unix.SyncFileRange(int(f.Fd()), offset, length, unix.SYNC_FILE_RANGE_WRITE)
	switch err {
	case unix.ENOSYS, unix.EOPNOTSUPP, unix.EINVAL, unix.EPERM, unix.ESPIPE:
		return nil
	}
	return err
}

// Die Dateien liegen noch im unsichtbaren Zwischenordner. Mehrere kleine
// Dateien können sich einen Journal-Commit teilen. Jede wird weiterhin
// synchronisiert und geschlossen, bevor ihr Ordner sichtbar werden darf.
func (x *fileCopy) flush(err error) error {
	if err == nil && len(x.pending) > 1 {
		// Schreibvorgänge gemeinsam anstoßen. Sync bleibt auf jedem
		// Dateisystem verbindlich, auch wenn dieser Hinweis nicht greift.
		for _, f := range x.pending {
			if err = startWriteback(f, 0, 0); err != nil {
				break
			}
		}
	}
	for _, f := range x.pending {
		if err == nil {
			err = f.Sync()
		}
		if e := f.Close(); err == nil {
			err = e
		}
	}
	clear(x.pending)
	x.pending = x.pending[:0]
	return err
}

// Bereits gefüllte Bereiche zum Schreiben anstoßen, während die Quelle
// weiterliest. Die verbindliche Synchronisation erfolgt weiter mit Sync.
type copyWriter struct {
	out     *os.File
	written func(int)
	offset  int64
}

func (w *copyWriter) Write(p []byte) (int, error) {
	n, err := w.out.Write(p)
	w.offset += int64(n)
	if w.written != nil {
		w.written(n)
	}
	if err == nil && w.offset%writeWindow == 0 && n > 0 {
		err = startWriteback(w.out, w.offset-writeWindow, writeWindow)
	}
	return n, err
}
