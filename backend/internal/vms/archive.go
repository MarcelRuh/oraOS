package vms

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode"

	"oraos/internal/backupcrypt"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Aufbau einer Sicherung (tar.gz): manifest.json, die Dateien der VM in
// fester Reihenfolge, zuletzt checksums.json mit SHA-256 für alles davor.
const (
	archiveFormat  = "oraos-vm-backup"
	archiveVersion = 1
	manifestName   = "manifest.json"
	checksumsName  = "checksums.json"
	maxMeta        = 64 << 10
	copyBlock      = 1 << 20
)

type archiveFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type manifest struct {
	Format  string        `json:"format"`
	Version int           `json:"version"`
	ID      string        `json:"id"`
	Created time.Time     `json:"createdAt"`
	Config  Config        `json:"config"`
	Files   []archiveFile `json:"files"`
}

// guestFiles nennt alle Dateien, aus denen ein Gast neben config.json besteht.
func guestFiles(c Config) []string {
	names := []string{"disk.raw"}
	if c.ISO != "" {
		names = append(names, "boot.iso")
	}
	if c.Template == "windows11" {
		names = append(names, "uefi.fd", "tpm.bin")
	}
	return names
}

func sizeAllowed(c Config, name string, size int64) bool {
	switch name {
	case "disk.raw":
		return size == int64(c.Disk)*gib
	case "boot.iso":
		return size > 0 && size <= 16*gib
	case "uefi.fd":
		return size > 0 && size <= 64<<20
	case "tpm.bin": // bis zum ersten Start leer
		return size >= 0 && size <= 64<<20
	}
	return false
}

// check gilt beim Schreiben und beim Lesen: Was oraOS nicht wiederherstellen
// könnte, wird auch nicht als Sicherung angelegt.
func (m manifest) check() error {
	c := m.Config
	switch {
	case m.Format != archiveFormat:
		return errors.New("kein VM-Archiv")
	case m.Version != archiveVersion:
		return fmt.Errorf("unbekannte Version %d", m.Version)
	case !validName.MatchString(c.Name), c.CPUs < 1, c.Memory < 1, c.Disk < 1, c.Disk > 2048, m.Created.IsZero():
		return errors.New("ungültige Einstellungen")
	case len(c.ISO) > 4096 || strings.ContainsFunc(c.ISO, unicode.IsControl):
		return errors.New("ungültiger ISO-Name")
	}
	if _, err := sysexec.VMUnit(m.ID); err != nil {
		return errors.New("ungültige Kennung")
	}
	switch c.Template {
	case "", "custom", "windows11":
	default:
		if _, ok := distros[c.Template]; !ok {
			return errors.New("unbekannte Vorlage")
		}
	}
	names := guestFiles(c)
	if len(m.Files) != len(names) {
		return errors.New("falsche Dateiliste")
	}
	for i, f := range m.Files {
		if f.Name != names[i] {
			return errors.New("falsche Dateiliste")
		}
		if !sizeAllowed(c, f.Name, f.Size) {
			return fmt.Errorf("falsche Größe von %s", f.Name)
		}
	}
	return nil
}

// contextReader bricht auch sehr lange Kopien zeitnah ab.
type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

// writeArchive sichert den Gast in dir: den ausgeschalteten und gesperrten Gast
// selbst oder die mit liveCopy erstellte Kopie eines laufenden Gasts.
func writeArchive(ctx context.Context, out io.Writer, dir string, m manifest) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	type source struct {
		*os.File
		before os.FileInfo
	}
	var sources []source
	defer func() {
		for _, src := range sources {
			src.Close()
		}
	}()
	m.Files = nil
	for _, name := range guestFiles(m.Config) {
		f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if errors.Is(err, os.ErrNotExist) {
			return svc.Conflict("vm_incomplete", "Die Datei "+name+" dieser VM fehlt. Eine vollständige Sicherung ist nicht möglich.")
		} else if err != nil {
			return err
		}
		fi, err := f.Stat()
		sources = append(sources, source{f, fi})
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s ist keine normale Datei", name)
		}
		m.Files = append(m.Files, archiveFile{name, fi.Size()})
	}
	if err := m.check(); err != nil {
		return svc.Conflict("vm_incomplete", "Die Dateien dieser VM passen nicht zu ihren Einstellungen ("+err.Error()+").")
	}

	gz, err := gzip.NewWriterLevel(out, gzip.BestSpeed)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(gz)
	sums := map[string]string{}
	buf := make([]byte, copyBlock)
	put := func(name string, size int64, r io.Reader) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: size, ModTime: m.Created}); err != nil {
			return err
		}
		h := sha256.New()
		n, err := io.CopyBuffer(io.MultiWriter(tw, h), contextReader{ctx, io.LimitReader(r, size)}, buf)
		if err != nil {
			return err
		}
		if n != size {
			return fmt.Errorf("%s ist kürzer geworden", name)
		}
		sums[name] = hex.EncodeToString(h.Sum(nil))
		return nil
	}
	putJSON := func(name string, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return put(name, int64(len(b)), bytes.NewReader(b))
	}
	if err := putJSON(manifestName, m); err != nil {
		return err
	}
	for i, src := range sources {
		if err := put(m.Files[i].Name, m.Files[i].Size, src); err != nil {
			return err
		}
	}
	// Erst am Ende vergleichen: Platte, UEFI und TPM müssen zusammenpassen.
	for _, src := range sources {
		after, err := src.Stat()
		if err != nil {
			return err
		}
		if after.Size() != src.before.Size() || !after.ModTime().Equal(src.before.ModTime()) {
			return svc.Conflict("vm_changed", "Die VM wurde während der Sicherung verändert. Die unvollständige Sicherung wurde verworfen.")
		}
	}
	if err := putJSON(checksumsName, maps.Clone(sums)); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

type archive struct {
	manifest
	gz   *gzip.Reader
	tr   *tar.Reader
	sums map[string]string
	// stored ist gesetzt, wenn die Datei verschlüsselt sein kann.
	stored *backupcrypt.Reader
}

// space nennt den Platz, den die Dateien samt Reserve entpackt brauchen.
func (a *archive) space() uint64 {
	n := uint64(reserve)
	for _, f := range a.Files {
		n += uint64(f.Size)
	}
	return n
}

func badArchive(err error) error {
	// Ein Abbruch, ein Lesefehler oder ein fehlender Schlüssel sagt nichts
	// über den Inhalt der Datei aus.
	var pe *os.PathError
	var known *svc.Error
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &pe) || errors.As(err, &known) {
		return err
	}
	return svc.Bad("backup_invalid", "Diese VM-Sicherung ist beschädigt oder ungültig ("+err.Error()+").")
}

// next erwartet genau diesen Eintrag. Namen aus dem Archiv werden nie zu Pfaden.
func (a *archive) next(name string, size int64) error {
	h, err := a.tr.Next()
	if err != nil {
		return fmt.Errorf("%s fehlt: %w", name, err)
	}
	if h.Name != name || h.Typeflag != tar.TypeReg || h.Size < 0 || size >= 0 && h.Size != size || size < 0 && h.Size > maxMeta {
		return fmt.Errorf("unerwarteter Eintrag statt %s", name)
	}
	return nil
}

func (a *archive) meta(name string, v any) error {
	if err := a.next(name, -1); err != nil {
		return err
	}
	b, err := io.ReadAll(a.tr)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	a.sums[name] = hex.EncodeToString(sum[:])
	return json.Unmarshal(b, v)
}

// openArchive liest nur das Manifest. Echtheit der Daten prüft erst extract.
func openArchive(r io.Reader) (*archive, error) {
	gz, err := gzip.NewReader(bufio.NewReaderSize(r, 64<<10))
	if err != nil {
		return nil, badArchive(err)
	}
	a := &archive{gz: gz, tr: tar.NewReader(gz), sums: map[string]string{}}
	if err := a.meta(manifestName, &a.manifest); err != nil {
		return nil, badArchive(err)
	}
	if err := a.check(); err != nil {
		return nil, badArchive(err)
	}
	return a, nil
}

// openStored öffnet eine abgelegte Sicherung, verschlüsselt oder nicht.
func openStored(crypt *backupcrypt.Service, r io.Reader) (*archive, error) {
	stored, err := crypt.Open(r)
	if err != nil {
		return nil, badArchive(err)
	}
	a, err := openArchive(stored)
	if err != nil {
		return nil, err
	}
	a.stored = stored
	return a, nil
}

// extract übergibt jede Datei an sink und prüft danach alle Prüfsummen und
// das Archivende. Erst nach nil dürfen die geschriebenen Daten benutzt werden.
func (a *archive) extract(ctx context.Context, sink func(f archiveFile, r io.Reader) error) error {
	for _, f := range a.Files {
		if err := a.next(f.Name, f.Size); err != nil {
			return badArchive(err)
		}
		h := sha256.New()
		body := &trackedReader{Reader: io.TeeReader(contextReader{ctx, a.tr}, h)}
		if err := sink(f, body); body.err != nil {
			return badArchive(body.err)
		} else if err != nil {
			return err
		}
		if body.n != f.Size {
			return badArchive(fmt.Errorf("%s ist unvollständig", f.Name))
		}
		a.sums[f.Name] = hex.EncodeToString(h.Sum(nil))
	}
	got := maps.Clone(a.sums)
	want := map[string]string{}
	if err := a.meta(checksumsName, &want); err != nil {
		return badArchive(err)
	}
	if !maps.Equal(got, want) {
		return badArchive(errors.New("Prüfsumme stimmt nicht"))
	}
	if _, err := a.tr.Next(); !errors.Is(err, io.EOF) {
		return badArchive(errors.New("unerwartete Daten am Ende"))
	}
	// Bis zum gzip-Ende lesen, um die Prüfsumme zu prüfen. Nach dem
	// tar-Ende darf kein weiteres Archiv folgen.
	if n, err := io.Copy(io.Discard, io.LimitReader(a.gz, 1)); err != nil {
		return badArchive(err)
	} else if n != 0 {
		return badArchive(errors.New("weitere Daten nach dem Archivende"))
	}
	// Auch der letzte verschlüsselte Block muss echt sein, sonst fiele eine
	// gekürzte oder verlängerte Datei nicht auf.
	if a.stored != nil {
		if err := a.stored.Finish(); err != nil {
			return badArchive(err)
		}
	}
	return nil
}

// trackedReader trennt Lesefehler im Archiv von Schreibfehlern am Ziel.
type trackedReader struct {
	io.Reader
	n   int64
	err error
}

func (r *trackedReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.n += int64(n)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

// unpack schreibt eine Datei in den neuen, noch unsichtbaren VM-Ordner.
func unpack(path string, size int64, r io.Reader) error {
	if size > 0 {
		if err := allocate(path, size); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriterSize(sparseWriter{f}, copyBlock)
	if _, err := io.Copy(w, r); err != nil {
		return err
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return f.Sync()
}

var zeroBlock [copyBlock]byte

// sparseWriter überspringt leere Blöcke: allocate liefert sie bereits genullt.
// Die Datei ist absichtlich nicht eingebettet – ihr ReadFrom umginge Write.
type sparseWriter struct{ f *os.File }

func (w sparseWriter) Write(p []byte) (int, error) {
	if len(p) <= copyBlock && bytes.Equal(p, zeroBlock[:len(p)]) {
		_, err := w.f.Seek(int64(len(p)), io.SeekCurrent)
		return len(p), err
	}
	return w.f.Write(p)
}
