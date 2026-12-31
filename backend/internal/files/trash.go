package files

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"oraos/internal/plans"
	"oraos/internal/svc"
)

// TrashDir ist der Papierkorb-Ordner. Es gibt ihn je Hauptordner bzw. je
// eigenem Speicherbereich (Dataset) darin, damit Löschen nur ein Umbenennen
// auf demselben Dateisystem ist. Gelöschtes liegt unter
// <Basis>/.oraos-trash/<id>/<name>, die Angaben dazu in <id>.json.
const TrashDir = ".oraos-trash"

// MaxTrashScan begrenzt, wie viele Einträge zum Berechnen der Größen des
// Papierkorbs höchstens gelesen werden.
const MaxTrashScan = 200000

var trashID = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}-[0-9a-f]{8}$`)

// TrashItem ist ein Eintrag im Papierkorb.
type TrashItem struct {
	// Base: Ordner, in dessen Papierkorb der Eintrag liegt.
	Base string `json:"base"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Path: ursprünglicher Pfad.
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	Size      int64  `json:"size"`
	DeletedAt string `json:"deletedAt"`
}

// TrashListing ist der Inhalt aller Papierkörbe.
type TrashListing struct {
	Items      []TrashItem `json:"items"`
	TotalBytes int64       `json:"totalBytes"`
	// Truncated: Größen sind wegen sehr vieler Einträge nur teilweise gezählt.
	Truncated bool `json:"truncated"`
}

type trashInfo struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	DeletedAt string `json:"deletedAt"`
}

func noTrash() error {
	return svc.Conflict("no_trash", "Hier gibt es keinen Papierkorb. Der Eintrag kann nur endgültig gelöscht werden.")
}

func trashNotFound() error {
	return svc.NotFound("trash_not_found", "Diesen Eintrag gibt es nicht mehr im Papierkorb.")
}

// trashBase ist ein Ordner mit eigenem Papierkorb.
type trashBase struct {
	r   Root
	rel string // im Hauptordner, "." für den Hauptordner selbst
}

func (b trashBase) path() string { return display(b.r, b.rel) }

// trashBases liefert alle Ordner mit Papierkorb: die Hauptordner und die
// Einhängepunkte von Datasets darin.
func (s *Service) trashBases(ctx context.Context) ([]trashBase, error) {
	roots, err := s.Roots(ctx)
	if err != nil {
		return nil, err
	}
	var out []trashBase
	for _, r := range roots {
		out = append(out, trashBase{r: r, rel: "."})
	}
	if s.Datasets == nil {
		return out, nil
	}
	ds, err := s.Datasets(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, d := range ds {
		if !path.IsAbs(d.Mountpoint) {
			continue
		}
		mp := path.Clean(d.Mountpoint)
		if seen[mp] || strings.Contains(mp+"/", "/"+TrashDir+"/") {
			continue
		}
		best := -1
		for i, r := range roots {
			if mp != r.Path && within(mp, r.Path) && (best < 0 || len(r.Path) > len(roots[best].Path)) {
				best = i
			}
		}
		if best < 0 {
			continue
		}
		seen[mp] = true
		r := roots[best]
		out = append(out, trashBase{r: r, rel: strings.TrimPrefix(mp, r.Path+"/")})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path() < out[j].path() })
	return out, nil
}

// baseFor wählt den Papierkorb für einen Pfad: den tiefsten Ordner mit
// Papierkorb, der ihn enthält.
func baseFor(bases []trashBase, p string) (trashBase, bool) {
	best := -1
	for i, b := range bases {
		bp := b.path()
		if p != bp && within(p, bp) && (best < 0 || len(bp) > len(bases[best].path())) {
			best = i
		}
	}
	if best < 0 {
		return trashBase{}, false
	}
	return bases[best], true
}

// findBase sucht den Papierkorb-Ordner mit dem angezeigten Pfad p.
func findBase(bases []trashBase, p string) (trashBase, bool) {
	for _, b := range bases {
		if b.path() == p {
			return b, true
		}
	}
	return trashBase{}, false
}

// openTrash öffnet den Papierkorb einer Basis. Mit create wird er bei Bedarf
// angelegt. Liefert den Ordner der Basis und den des Papierkorbs.
func openTrash(b trashBase, create bool) (base, trash *os.File, err error) {
	root, err := os.OpenRoot(b.r.host)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	defer root.Close()
	base, err = openDir(b.r, root, b.rel)
	if err != nil {
		return nil, nil, err
	}
	bfd := int(base.Fd())
	if create {
		if err := unix.Mkdirat(bfd, TrashDir, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
			base.Close()
			return nil, nil, mapErr(err)
		}
	}
	trash, _, err = openSub(bfd, TrashDir)
	if err != nil {
		base.Close()
		if errors.Is(err, unix.ENOENT) {
			return nil, nil, trashNotFound()
		}
		return nil, nil, mapErr(err)
	}
	if devOf(trash) != devOf(base) {
		base.Close()
		trash.Close()
		return nil, nil, noTrash()
	}
	return base, trash, nil
}

func newTrashID() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return time.Now().UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b[:]), nil
}

// MoveToTrash verschiebt den Eintrag p in den Papierkorb. Liegt er auf einem
// anderen Dateisystem als der Papierkorb, kommt „no_trash“ – dann bleibt nur
// endgültiges Löschen.
func (s *Service) MoveToTrash(ctx context.Context, a plans.Actor, p string) error {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	t, err := s.open(ctx, p, "löschen")
	if err != nil {
		return err
	}
	defer t.close()
	if err := s.guard(ctx, t, true); err != nil {
		return err
	}
	p = display(t.r, t.rel)
	bases, err := s.trashBases(ctx)
	if err != nil {
		return err
	}
	if _, ok := findBase(bases, p); ok {
		return protectedErr("Das ist ein eigener Speicherbereich (Dataset). Verwalte ihn unter „Speicher“.")
	}
	b, ok := baseFor(bases, p)
	if !ok {
		return noTrash()
	}
	err = s.moveToTrash(t, b, p)
	s.audit(ctx, a, "files.trash", err, map[string]any{"path": p})
	return err
}

func (s *Service) moveToTrash(t *target, b trashBase, p string) error {
	return withTrashSlot(t, b, p, func(idfd int) error {
		return renameNoReplaceAt(int(t.dir.Fd()), t.name, idfd, t.name)
	})
}

// withTrashSlot sichert die Angaben zum Wiederherstellen vor dem Verschieben
// oder dem atomaren Austausch. Der Aufrufer hält trashMu.
func withTrashSlot(t *target, b trashBase, p string, put func(int) error) error {
	base, trash, err := openTrash(b, true)
	if err != nil {
		return err
	}
	defer base.Close()
	defer trash.Close()
	if devOf(trash) != t.parent.Dev {
		return noTrash()
	}
	tfd := int(trash.Fd())
	id, err := newTrashID()
	if err != nil {
		return svc.Internal("Papierkorb", err)
	}
	if err := unix.Mkdirat(tfd, id, 0o700); err != nil {
		return mapErr(err)
	}
	cleanup := func() {
		// Bei einem fehlgeschlagenen Rücktausch den nicht leeren Eintrag
		// samt Metadaten behalten.
		if unix.Unlinkat(tfd, id, unix.AT_REMOVEDIR) == nil {
			_ = unix.Unlinkat(tfd, id+".json", 0)
		}
	}
	info, _ := json.Marshal(trashInfo{Path: p, Name: t.name, Kind: entryKind(t.st), DeletedAt: time.Now().UTC().Format(time.RFC3339)})
	// Erst die Angaben zum Wiederherstellen sichern, dann die Datei bewegen.
	if err := writeAt(tfd, id+".json", info); err != nil {
		cleanup()
		return mapErr(err)
	}
	if err := trash.Sync(); err != nil {
		cleanup()
		return mapErr(err)
	}
	if err := base.Sync(); err != nil {
		cleanup()
		return mapErr(err)
	}
	idDir, idfd, err := openSub(tfd, id)
	if err != nil {
		cleanup()
		return mapErr(err)
	}
	defer idDir.Close()
	if err := put(idfd); err != nil {
		cleanup()
		if errors.Is(err, unix.EXDEV) {
			return noTrash()
		}
		return mapErr(err)
	}
	return mapErr(errors.Join(idDir.Sync(), t.dir.Sync()))
}

func writeAt(dfd int, name string, data []byte) error {
	fd, err := unix.Openat(dfd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func readInfo(tfd int, id string) (trashInfo, error) {
	var info trashInfo
	fd, err := unix.Openat(tfd, id+".json", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return info, err
	}
	f := os.NewFile(uintptr(fd), id+".json")
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() > 64<<10 {
		return info, errors.New("ungültige Angaben im Papierkorb")
	}
	data, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(data, &info); err != nil {
		return info, err
	}
	if !ValidName(info.Name) {
		return info, errors.New("ungültiger Name im Papierkorb")
	}
	return info, nil
}

// Trash listet alle Papierkörbe, neueste Einträge zuerst.
func (s *Service) Trash(ctx context.Context) (TrashListing, error) {
	out := TrashListing{Items: []TrashItem{}}
	bases, err := s.trashBases(ctx)
	if err != nil {
		return out, err
	}
	budget := MaxTrashScan
	for _, b := range bases {
		base, trash, err := openTrash(b, false)
		if err != nil {
			continue // kein Papierkorb an dieser Stelle
		}
		tfd := int(trash.Fd())
		names, _ := trash.Readdirnames(-1)
		for _, n := range names {
			if !trashID.MatchString(n) {
				continue
			}
			info, err := readInfo(tfd, n)
			if err != nil {
				continue
			}
			it := TrashItem{Base: b.path(), ID: n, Name: info.Name, Path: info.Path, Kind: info.Kind, DeletedAt: info.DeletedAt}
			if f, fd, err := openSub(tfd, n); err == nil {
				var st unix.Stat_t
				if unix.Fstatat(fd, info.Name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
					f.Close()
					continue
				}
				it.Size = treeSize(ctx, fd, info.Name, devOf(trash), &budget)
				f.Close()
			} else {
				continue
			}
			out.TotalBytes += it.Size
			out.Items = append(out.Items, it)
		}
		trash.Close()
		base.Close()
	}
	out.Truncated = budget <= 0
	sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].ID > out.Items[j].ID })
	return out, nil
}

// treeSize zählt die Größe von name im Ordner dfd (ohne Links zu folgen,
// ohne andere Dateisysteme, höchstens budget Einträge).
func treeSize(ctx context.Context, dfd int, name string, dev uint64, budget *int) int64 {
	if *budget <= 0 || ctx.Err() != nil {
		return 0
	}
	*budget--
	var st unix.Stat_t
	if err := unix.Fstatat(dfd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return 0
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return st.Size
	}
	if st.Dev != dev {
		return 0
	}
	f, fd, err := openSub(dfd, name)
	if err != nil {
		return 0
	}
	defer f.Close()
	var sum int64
	for *budget > 0 {
		names, err := f.Readdirnames(512)
		for _, n := range names {
			sum += treeSize(ctx, fd, n, dev, budget)
		}
		if err != nil || len(names) == 0 {
			break
		}
	}
	return sum
}

// Restore legt einen Eintrag aus dem Papierkorb zurück an seinen alten Ort.
// Gibt es den alten Ordner nicht mehr, kommt er in den Ordner mit dem
// Papierkorb. Ist der Name belegt, wird „name (2)“ usw. gewählt.
func (s *Service) Restore(ctx context.Context, a plans.Actor, basePath, id string) (string, error) {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !trashID.MatchString(id) {
		return "", trashNotFound()
	}
	bases, err := s.trashBases(ctx)
	if err != nil {
		return "", err
	}
	b, ok := findBase(bases, basePath)
	if !ok {
		return "", trashNotFound()
	}
	base, trash, err := openTrash(b, false)
	if err != nil {
		return "", err
	}
	defer base.Close()
	defer trash.Close()
	tfd := int(trash.Fd())
	info, err := readInfo(tfd, id)
	if err != nil {
		return "", trashNotFound()
	}
	idDir, idfd, err := openSub(tfd, id)
	if err != nil {
		return "", trashNotFound()
	}
	defer idDir.Close()

	// Zielordner: der alte Ordner, sonst die Basis selbst.
	destDir, destPath := base, b.path()
	dir := path.Dir(info.Path)
	if dir != b.path() && within(dir, b.path()) {
		if r, rel, err := s.resolve(ctx, dir); err == nil && r.Path == b.r.Path {
			if root, err := os.OpenRoot(r.host); err == nil {
				if d, err := openDir(r, root, rel); err == nil {
					defer d.Close()
					if devOf(d) == devOf(trash) {
						destDir, destPath = d, dir
					}
				}
				root.Close()
			}
		}
	}
	if b.r.offlineAt(destDir, destPath, info.Name) {
		return "", offlineErr()
	}
	name, err := moveNoReplace(idfd, info.Name, int(destDir.Fd()), info.Name)
	if err == nil {
		err = errors.Join(destDir.Sync(), idDir.Sync())
	}
	newPath := path.Join(destPath, name)
	s.audit(ctx, a, "files.restore", err, map[string]any{"path": newPath, "from": info.Path})
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return "", trashNotFound()
		}
		return "", mapErr(err)
	}
	_ = unix.Unlinkat(tfd, id, unix.AT_REMOVEDIR)
	_ = unix.Unlinkat(tfd, id+".json", 0)
	return newPath, nil
}

// Nur das angezeigte Objekt darf gelöscht werden. Insbesondere keine
// fremden Dateien, die nach einem Abbruch ohne gültige Angaben zurückblieben.
func deleteTrashItem(trash *os.File, id string) (string, error) {
	tfd := int(trash.Fd())
	info, infoErr := readInfo(tfd, id)
	dir, fd, err := openSub(tfd, id)
	if err != nil {
		return info.Path, err
	}
	defer dir.Close()
	if devOf(dir) != devOf(trash) {
		return info.Path, errMount
	}
	names, err := dir.Readdirnames(2)
	if err != nil && !errors.Is(err, io.EOF) {
		return info.Path, err
	}
	// Nach einem Abbruch kann nur die Hülle übrig sein. rmdir entfernt
	// ausschließlich leere Ordner, unbekannte Metadaten bleiben erhalten.
	if len(names) != 0 && infoErr != nil {
		return "", svc.Conflict("trash_incomplete", "Ein Eintrag im Papierkorb ist unvollständig und wurde zur Sicherheit behalten.")
	}
	if len(names) > 0 {
		if len(names) != 1 || names[0] != info.Name {
			return info.Path, svc.Conflict("trash_incomplete", "Der Inhalt eines Eintrags im Papierkorb stimmt nicht mit der Anzeige überein. Er wurde behalten.")
		}
		if err := removeTree(fd, info.Name, devOf(trash)); err != nil {
			return info.Path, err
		}
	}
	if err := unix.Unlinkat(tfd, id, unix.AT_REMOVEDIR); err != nil {
		return info.Path, err
	}
	if infoErr != nil {
		return "", nil
	}
	return info.Path, unix.Unlinkat(tfd, id+".json", 0)
}

// DeleteTrash löscht einen Eintrag aus dem Papierkorb endgültig.
func (s *Service) DeleteTrash(ctx context.Context, a plans.Actor, basePath, id string) error {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !trashID.MatchString(id) {
		return trashNotFound()
	}
	bases, err := s.trashBases(ctx)
	if err != nil {
		return err
	}
	b, ok := findBase(bases, basePath)
	if !ok {
		return trashNotFound()
	}
	base, trash, err := openTrash(b, false)
	if err != nil {
		return err
	}
	defer base.Close()
	defer trash.Close()
	original, err := deleteTrashItem(trash, id)
	if errors.Is(err, unix.ENOENT) {
		return trashNotFound()
	}
	s.audit(ctx, a, "files.trash_delete", err, map[string]any{"path": original})
	if errors.Is(err, errMount) {
		return protectedErr("Darin liegt ein eigener Speicherbereich (Dataset).")
	}
	return mapErr(err)
}

// EmptyTrash leert alle Papierkörbe endgültig.
func (s *Service) EmptyTrash(ctx context.Context, a plans.Actor) error {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	bases, err := s.trashBases(ctx)
	if err != nil {
		return err
	}
	var first error
	count := 0
	for _, b := range bases {
		base, trash, err := openTrash(b, false)
		if err != nil {
			var se *svc.Error
			if !(errors.As(err, &se) && se.Status == 404) && first == nil {
				first = err
			}
			continue
		}
		names, err := trash.Readdirnames(-1)
		if err != nil && first == nil {
			first = err
		}
		for _, id := range names {
			if !trashID.MatchString(id) {
				continue
			}
			_, err := deleteTrashItem(trash, id)
			if err == nil {
				count++
			} else if !errors.Is(err, unix.ENOENT) && first == nil {
				first = err
			}
		}
		trash.Close()
		base.Close()
	}
	s.audit(ctx, a, "files.trash_empty", first, map[string]any{"items": count})
	if errors.Is(first, errMount) {
		return protectedErr("Im Papierkorb liegt ein eigener Speicherbereich (Dataset).")
	}
	return mapErr(first)
}
