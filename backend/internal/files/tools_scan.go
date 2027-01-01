package files

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"oraos/internal/svc"
)

// scan geht einen Ordner durch wie visitTree (an geöffneten Ordnern verankert,
// ohne Links, Geräte und Papierkorb), bricht aber nicht ab, wenn etwas gerade
// verschwindet oder sich nicht lesen lässt: Das zählt als übersprungen.
type scan struct {
	r       Root
	base    string
	visit   func(rel string, st unix.Stat_t, dir bool)
	entries int
	skipped int
	limited bool
	// noAtime: Ein Dateisystem merkt sich keine Zugriffszeiten.
	noAtime bool
	devs    map[uint64]bool
}

func (w *scan) full(ctx context.Context) bool {
	if w.entries >= toolEntries || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		w.limited = true
	}
	return w.limited || ctx.Err() != nil
}

func (w *scan) dir(ctx context.Context, d *os.File, rel string) {
	if strings.Count(rel, "/") > toolDepth {
		w.limited = true
		return
	}
	fd := int(d.Fd())
	var st unix.Stat_t
	if unix.Fstat(fd, &st) == nil && !w.devs[st.Dev] {
		w.devs[st.Dev] = true
		var fs unix.Statfs_t
		if unix.Fstatfs(fd, &fs) == nil && fs.Flags&unix.ST_NOATIME != 0 {
			w.noAtime = true
		}
	}
	for {
		names, err := d.Readdirnames(256)
		if err != nil {
			if err != io.EOF {
				w.skipped++
			}
			return
		}
		for _, n := range names {
			if w.full(ctx) {
				return
			}
			if reserved(n) || n == ".zfs" || temporaryEntry(n) {
				continue
			}
			w.entries++
			if err := unix.Fstatat(fd, n, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				if !errors.Is(err, unix.ENOENT) {
					w.skipped++
				}
				continue
			}
			sub := path.Join(rel, n)
			switch st.Mode & unix.S_IFMT {
			case unix.S_IFDIR:
				child, _, err := openSub(fd, n)
				if err != nil {
					w.skipped++
					continue
				}
				if w.r.offlineAt(child, path.Join(w.base, sub), "") {
					child.Close()
					w.skipped++
					continue
				}
				w.visit(sub, st, true)
				w.dir(ctx, child, sub)
				child.Close()
			case unix.S_IFREG:
				w.visit(sub, st, false)
			}
		}
	}
}

// walk geht den Ordner p durch. Der Aufrufer schließt d.
func (s *Service) walk(ctx context.Context, p string, visit func(rel string, st unix.Stat_t, dir bool)) (*scan, *os.File, error) {
	r, d, err := s.directory(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	w := &scan{r: r, base: p, visit: visit, devs: map[uint64]bool{}}
	limit, cancel := context.WithTimeout(ctx, toolScanTime)
	defer cancel()
	w.dir(limit, d, "")
	if err := ctx.Err(); err != nil {
		d.Close()
		return nil, nil, err
	}
	return w, d, nil
}

// FolderSize ist ein direkter Eintrag eines Ordners mit allem darin.
type FolderSize struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Folder bool   `json:"folder"`
	Bytes  int64  `json:"bytes"`
	Files  int    `json:"files"`
}

// FolderSizes beschreibt, was in einem Ordner wie viel Platz belegt.
type FolderSizes struct {
	Path  string       `json:"path"`
	Bytes int64        `json:"bytes"`
	Files int          `json:"files"`
	Items []FolderSize `json:"items"`
	// Rest: Einträge, die nicht mehr in die Liste passten.
	RestCount int   `json:"restCount"`
	RestBytes int64 `json:"restBytes"`
	Skipped   int   `json:"skipped"`
	Limited   bool  `json:"limited"`
}

// keepFirst hält nur die ersten limit Einträge in der gewünschten Sortierung.
// Sobald die Liste voll ist, genügt für die meisten Treffer ein Vergleich.
func keepFirst[T any](items []T, item T, limit int, compare func(T, T) int) []T {
	if len(items) == limit {
		if compare(item, items[limit-1]) >= 0 {
			return items
		}
		items = items[:limit-1]
	}
	i, _ := slices.BinarySearchFunc(items, item, compare)
	return slices.Insert(items, i, item)
}

// FolderSizes misst die direkten Einträge von p. Dateien mit mehreren Namen
// (Hardlinks) zählen einmal.
func (s *Service) FolderSizes(ctx context.Context, p string) (FolderSizes, error) {
	out := FolderSizes{Path: path.Clean(p), Items: []FolderSize{}}
	free, err := toolSlot(ctx)
	if err != nil {
		return out, err
	}
	defer free()
	// walk besucht jeden Teilbaum vollständig vor dem nächsten Eintrag.
	// So muss nur der laufende Eintrag neben der Ergebnisliste im RAM bleiben.
	var it FolderSize
	total := 0
	finish := func() {
		if it.Name == "" {
			return
		}
		total++
		out.Items = keepFirst(out.Items, it, toolListMax, func(a, b FolderSize) int {
			if a.Bytes != b.Bytes {
				return cmp.Compare(b.Bytes, a.Bytes)
			}
			return strings.Compare(a.Name, b.Name)
		})
	}
	seen := map[[2]uint64]bool{}
	w, d, err := s.walk(ctx, p, func(rel string, st unix.Stat_t, dir bool) {
		if !strings.Contains(rel, "/") {
			finish()
			it = FolderSize{Name: rel, Folder: dir}
		}
		if dir {
			return
		}
		it.Files++
		out.Files++
		if st.Nlink > 1 {
			key := [2]uint64{st.Dev, st.Ino}
			if seen[key] {
				return
			}
			seen[key] = true
		}
		it.Bytes += st.Size
		out.Bytes += st.Size
	})
	if err != nil {
		return out, err
	}
	d.Close()
	finish()
	out.RestCount = total - len(out.Items)
	out.RestBytes = out.Bytes
	for i := range out.Items {
		out.Items[i].Path = under(p, out.Items[i].Name)
		out.RestBytes -= out.Items[i].Bytes
	}
	out.Skipped, out.Limited = w.skipped, w.limited
	return out, nil
}

// LargeFiles sind große, auf Wunsch lange nicht benutzte Dateien.
type LargeFiles struct {
	Items []ToolFile `json:"items"`
	// Alle Treffer, auch die nicht gelisteten.
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
	// AccessTimes: Das Dateisystem merkt sich, wann Dateien gelesen wurden.
	// Sonst zählt nur die letzte Änderung.
	AccessTimes bool `json:"accessTimes"`
	Skipped     int  `json:"skipped"`
	Limited     bool `json:"limited"`
}

// LargeFiles sucht unter p Dateien ab minBytes, die seit days Tagen weder
// gelesen noch geändert wurden (0 = Alter egal), die größten zuerst.
func (s *Service) LargeFiles(ctx context.Context, p string, minBytes int64, days int) (LargeFiles, error) {
	out := LargeFiles{Items: []ToolFile{}}
	if minBytes < 0 || days < 0 || days > 36500 {
		return out, svc.Bad("invalid_filter", "Ungültige Größe oder Zahl von Tagen.")
	}
	free, err := toolSlot(ctx)
	if err != nil {
		return out, err
	}
	defer free()
	before := s.now().AddDate(0, 0, -days)
	larger := func(a, b ToolFile) int {
		if a.Bytes != b.Bytes {
			return cmp.Compare(b.Bytes, a.Bytes)
		}
		return strings.Compare(a.Path, b.Path)
	}
	w, d, err := s.walk(ctx, p, func(rel string, st unix.Stat_t, dir bool) {
		if dir || st.Size < minBytes {
			return
		}
		f := toolFile(rel, st)
		if days > 0 && f.Used.After(before) {
			return
		}
		out.Count++
		out.Bytes += st.Size
		out.Items = keepFirst(out.Items, f, toolListMax, larger)
	})
	if err != nil {
		return out, err
	}
	d.Close()
	for i := range out.Items {
		out.Items[i].Path = under(p, out.Items[i].Path)
	}
	out.AccessTimes, out.Skipped, out.Limited = !w.noAtime, w.skipped, w.limited
	return out, nil
}

// DuplicateGroup sind Dateien mit gleichem Inhalt.
type DuplicateGroup struct {
	Bytes int64 `json:"bytes"` // je Datei
	// Count: alle Kopien, auch wenn Files gekürzt ist.
	Count int        `json:"count"`
	Files []ToolFile `json:"files"` // die älteste zuerst
}

// Duplicates ist das Ergebnis der Duplikatsuche.
type Duplicates struct {
	Groups []DuplicateGroup `json:"groups"`
	// Wasted: so viel ließe sich höchstens sparen.
	Wasted  int64 `json:"wasted"`
	Files   int   `json:"files"` // angesehene Dateien
	Skipped int   `json:"skipped"`
	Limited bool  `json:"limited"`
}

const (
	duplicateHead  = 64 << 10 // erst nur der Anfang, spart meist das volle Lesen
	duplicateFiles = 50       // Pfade je Gruppe
)

// FindDuplicates sucht unter p Dateien mit gleichem Inhalt ab minBytes (gleiche
// Größe, dann SHA-256). Hardlinks belegen den Platz nur einmal und zählen
// deshalb nicht als Duplikat.
func (s *Service) FindDuplicates(ctx context.Context, p string, minBytes int64) (Duplicates, error) {
	out := Duplicates{Groups: []DuplicateGroup{}}
	if minBytes < 0 {
		return out, svc.Bad("invalid_filter", "Ungültige Größe.")
	}
	free, err := toolSlot(ctx)
	if err != nil {
		return out, err
	}
	defer free()
	type entry struct {
		ref  fileRef
		file ToolFile
	}
	sizes := map[int64][]*entry{}
	seen := map[[2]uint64]bool{}
	w, d, err := s.walk(ctx, p, func(rel string, st unix.Stat_t, dir bool) {
		if dir {
			return
		}
		out.Files++
		if st.Size == 0 || st.Size < minBytes {
			return
		}
		if st.Nlink > 1 {
			key := [2]uint64{st.Dev, st.Ino}
			if seen[key] {
				return
			}
			seen[key] = true
		}
		sizes[st.Size] = append(sizes[st.Size], &entry{ref(rel, st), toolFile(rel, st)})
	})
	if err != nil {
		return out, err
	}
	defer d.Close()
	out.Skipped, out.Limited = w.skipped, w.limited

	read, cancel := context.WithTimeout(ctx, toolReadTime)
	defer cancel()
	budget := toolReadBytes
	var buf []byte
	// split teilt gleich große Dateien nach dem Inhalt der ersten n Bytes auf.
	split := func(list []*entry, n int64) [][]*entry {
		groups := map[[32]byte][]*entry{}
		if buf == nil {
			buf = make([]byte, 32<<10)
		}
		for _, e := range list {
			if n > budget || read.Err() != nil {
				out.Limited = true
				break
			}
			budget -= n
			sum, err := e.ref.hash(read, d, n, buf)
			if err != nil {
				if read.Err() != nil {
					out.Limited = true
					break
				}
				out.Skipped++
				continue
			}
			groups[sum] = append(groups[sum], e)
		}
		var res [][]*entry
		for _, g := range groups {
			if len(g) > 1 {
				res = append(res, g)
			}
		}
		return res
	}
	// Die größten zuerst: Dort lohnt es sich, falls die Zeit nicht reicht.
	var keys []int64
	for n, list := range sizes {
		if len(list) > 1 {
			keys = append(keys, n)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] > keys[j] })
	for _, n := range keys {
		if read.Err() != nil || len(out.Groups) >= toolListMax {
			out.Limited = true
			break
		}
		groups := split(sizes[n], min(n, duplicateHead))
		if n > duplicateHead {
			var whole [][]*entry
			for _, g := range groups {
				whole = append(whole, split(g, n)...)
			}
			groups = whole
		}
		// Auch eine einzige Dateigröße kann mehr Gruppen als freie Plätze
		// liefern. Bei gleicher Größe haben mehr Kopien Vorrang.
		room := toolListMax - len(out.Groups)
		if len(groups) > room {
			out.Limited = true
		}
		var best [][]*entry
		for _, g := range groups {
			slices.SortFunc(g, func(a, b *entry) int {
				if c := a.file.Modified.Compare(b.file.Modified); c != 0 {
					return c
				}
				return strings.Compare(a.file.Path, b.file.Path)
			})
			best = keepFirst(best, g, room, func(a, b []*entry) int {
				if len(a) != len(b) {
					return cmp.Compare(len(b), len(a))
				}
				return strings.Compare(a[0].file.Path, b[0].file.Path)
			})
		}
		for _, g := range best {
			dg := DuplicateGroup{Bytes: n, Count: len(g), Files: make([]ToolFile, min(len(g), duplicateFiles))}
			for i := range dg.Files {
				dg.Files[i] = g[i].file
				dg.Files[i].Path = under(p, g[i].file.Path)
			}
			out.Groups = append(out.Groups, dg)
			out.Wasted += n * int64(len(g)-1)
		}
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	sort.Slice(out.Groups, func(i, j int) bool {
		a, b := out.Groups[i], out.Groups[j]
		x, y := a.Bytes*int64(a.Count-1), b.Bytes*int64(b.Count-1)
		return x > y || x == y && a.Files[0].Path < b.Files[0].Path
	})
	return out, nil
}

// hash liest die ersten n Bytes und prüft davor und danach, dass es noch
// dieselbe, unveränderte Datei ist.
func (f fileRef) hash(ctx context.Context, d *os.File, n int64, buf []byte) (sum [32]byte, err error) {
	src, st, err := openFile(d, f.rel)
	if err != nil {
		return sum, err
	}
	defer src.Close()
	if ref(f.rel, st) != f {
		return sum, fileChanged()
	}
	h := sha256.New()
	if err = copyExact(h, svc.ContextReader(ctx, src), n, buf); err != nil {
		return sum, err
	}
	if err = unix.Fstat(int(src.Fd()), &st); err != nil {
		return sum, err
	}
	if ref(f.rel, st) != f {
		return sum, fileChanged()
	}
	h.Sum(sum[:0])
	return sum, nil
}
