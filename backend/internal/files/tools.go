package files

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"oraos/internal/safeopen"
	"oraos/internal/svc"
)

// Werkzeuge für Dateien: Ordnergrößen, große und lange ungenutzte Dateien,
// Duplikate, Vergleich zweier Dateien (hier und in tools_scan.go) sowie
// Mehrfachumbenennen (tools_rename.go). Alles außer dem Umbenennen liest nur.

// Grenzen der Werkzeuge. Wird eine erreicht, ist das Ergebnis unvollständig
// (limited), statt dass die ganze Suche scheitert.
const (
	toolEntries   = 1_000_000        // Einträge je Durchlauf
	toolDepth     = 128              // Ordner ineinander
	toolScanTime  = 2 * time.Minute  // Ordner durchgehen
	toolReadTime  = 10 * time.Minute // Inhalte lesen
	toolReadBytes = int64(64 << 30)
	toolListMax   = 200 // Zeilen je Liste
	toolWait      = 3 * time.Second
)

// Höchstens zwei Durchläufe gleichzeitig, damit die Platten nicht für alle
// anderen langsam werden.
var toolSlots = make(chan struct{}, 2)

func toolSlot(ctx context.Context) (func(), error) {
	t := time.NewTimer(toolWait)
	defer t.Stop()
	select {
	case toolSlots <- struct{}{}:
		return func() { <-toolSlots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		return nil, svc.Conflict("busy", "Es laufen schon andere Auswertungen. Bitte gleich noch einmal versuchen.")
	}
}

// ToolFile ist eine Datei in den Ergebnissen.
type ToolFile struct {
	Path     string    `json:"path"`
	Bytes    int64     `json:"bytes"`
	Modified time.Time `json:"modified"`
	// Used: zuletzt gelesen oder geändert, soweit das Dateisystem es weiß.
	Used time.Time `json:"used"`
}

func toolFile(p string, st unix.Stat_t) ToolFile {
	m, a := time.Unix(st.Mtim.Unix()), time.Unix(st.Atim.Unix())
	f := ToolFile{Path: p, Bytes: st.Size, Modified: m.UTC(), Used: m.UTC()}
	if a.After(m) {
		f.Used = a.UTC()
	}
	return f
}

// openFile öffnet eine gewöhnliche Datei unter d zum Lesen, ohne Links zu
// folgen und möglichst ohne die Zugriffszeit zu ändern: Sonst würde die Suche
// nach Duplikaten alle Dateien „benutzt“ aussehen lassen.
func openFile(d *os.File, rel string) (*os.File, unix.Stat_t, error) {
	var st unix.Stat_t
	how := unix.OpenHow{Flags: unix.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC | unix.O_NOATIME, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS}
	fd, err := safeopen.Open(int(d.Fd()), rel, &how)
	if errors.Is(err, unix.EPERM) { // nicht der Eigentümer
		how.Flags &^= unix.O_NOATIME
		fd, err = safeopen.Open(int(d.Fd()), rel, &how)
	}
	if err != nil {
		return nil, st, err
	}
	f := os.NewFile(uintptr(fd), rel)
	if err = unix.Fstat(fd, &st); err == nil && st.Mode&unix.S_IFMT != unix.S_IFREG {
		err = svc.Bad("not_a_file", "Das ist keine Datei.")
	}
	if err != nil {
		f.Close()
		return nil, st, err
	}
	return f, st, nil
}

func fileChanged() error {
	return svc.Conflict("file_changed", "Eine Datei wurde während des Lesens geändert. Bitte erneut versuchen.")
}

// Comparison ist der Vergleich zweier Dateien, Byte für Byte.
type Comparison struct {
	A     ToolFile `json:"a"`
	B     ToolFile `json:"b"`
	Equal bool     `json:"equal"`
	// SameFile: beide Namen gehören zu derselben Datei (Hardlink). Löschen
	// eines Namens spart dann keinen Platz.
	SameFile bool `json:"sameFile"`
	// Position des ersten Unterschieds (ab 0), nil = gleich.
	FirstDifference *int64 `json:"firstDifference"`
	// Nur bei Textdateien: Zeile (ab 1) des ersten Unterschieds mit Ausschnitt.
	Line  int    `json:"line,omitempty"`
	TextA string `json:"textA,omitempty"`
	TextB string `json:"textB,omitempty"`
}

// Compare vergleicht die Dateien a und b.
func (s *Service) Compare(ctx context.Context, a, b string) (Comparison, error) {
	var out Comparison
	free, err := toolSlot(ctx)
	if err != nil {
		return out, err
	}
	defer free()
	ctx, cancel := context.WithTimeout(ctx, toolReadTime)
	defer cancel()
	var file [2]*os.File
	var st [2]unix.Stat_t
	for i, p := range []string{a, b} {
		t, err := s.open(ctx, p, "vergleichen")
		if err != nil {
			return out, err
		}
		if t.st.Mode&unix.S_IFMT != unix.S_IFREG {
			t.close()
			return out, svc.Bad("not_a_file", "Vergleichen lassen sich nur zwei Dateien.")
		}
		file[i], st[i], err = openFile(t.dir, t.name)
		p = display(t.r, t.rel)
		t.close()
		if err != nil {
			return out, mapErr(err)
		}
		defer file[i].Close()
		if i == 0 {
			out.A = toolFile(p, st[i])
		} else {
			out.B = toolFile(p, st[i])
		}
	}
	if st[0].Dev == st[1].Dev && st[0].Ino == st[1].Ino {
		out.Equal, out.SameFile = true, true
		return out, nil
	}
	pos, line, start, err := firstDifference(ctx, file[0], file[1])
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return out, svc.Unavailable("compare_timeout", "Die Dateien sind zu groß, um sie in 10 Minuten zu vergleichen.", err)
		}
		return out, scanError(err)
	}
	for i := range file {
		var now unix.Stat_t
		if err := unix.Fstat(int(file[i].Fd()), &now); err != nil {
			return out, mapErr(err)
		}
		if ref("", now) != ref("", st[i]) {
			return out, fileChanged()
		}
	}
	if pos < 0 {
		out.Equal = true
		return out, nil
	}
	out.FirstDifference = &pos
	ta, okA := excerpt(file[0], start, pos)
	tb, okB := excerpt(file[1], start, pos)
	if okA && okB {
		out.Line, out.TextA, out.TextB = line, ta, tb
	}
	return out, nil
}

// firstDifference liefert die Stelle des ersten Unterschieds (-1 = gleich),
// deren Zeile und den Anfang dieser Zeile.
func firstDifference(ctx context.Context, a, b io.Reader) (pos int64, line int, start int64, err error) {
	x, y := make([]byte, 1<<20), make([]byte, 1<<20)
	line = 1
	for {
		if err = ctx.Err(); err != nil {
			return
		}
		n, errA := io.ReadFull(a, x)
		m, errB := io.ReadFull(b, y)
		for _, e := range []error{errA, errB} {
			if e != nil && e != io.EOF && e != io.ErrUnexpectedEOF {
				return 0, 0, 0, e
			}
		}
		k := min(n, m)
		same := k
		if !bytes.Equal(x[:k], y[:k]) {
			for same = 0; x[same] == y[same]; same++ {
			}
		}
		line += bytes.Count(x[:same], []byte{'\n'})
		if i := bytes.LastIndexByte(x[:same], '\n'); i >= 0 {
			start = pos + int64(i) + 1
		}
		pos += int64(same)
		if same < k || n != m {
			return pos, line, start, nil
		}
		if errA != nil {
			return -1, 0, 0, nil
		}
	}
}

// excerpt liest die Zeile um pos; falsch, wenn dort kein Text steht.
func excerpt(f *os.File, start, pos int64) (string, bool) {
	const before, size = 80, 200
	if pos-start > before {
		start = pos - before
	}
	buf := make([]byte, size)
	n, err := f.ReadAt(buf, start)
	if err != nil && err != io.EOF {
		return "", false
	}
	buf = buf[:n]
	if i := bytes.IndexByte(buf[min(int(pos-start), n):], '\n'); i >= 0 {
		buf = buf[:int(pos-start)+i]
	}
	if bytes.IndexByte(buf, 0) >= 0 {
		return "", false
	}
	// Am Rand kann ein Zeichen durchgeschnitten sein.
	for i := 0; i < 3 && len(buf) > 0 && !utf8.RuneStart(buf[0]); i++ {
		buf = buf[1:]
	}
	for i := 0; i < 3 && len(buf) > 0 && !utf8.Valid(buf); i++ {
		buf = buf[:len(buf)-1]
	}
	return string(bytes.TrimRight(buf, "\r")), utf8.Valid(buf)
}

// under liefert den angezeigten Pfad von rel im Ordner p.
func under(p, rel string) string { return path.Join(path.Clean(p), rel) }
