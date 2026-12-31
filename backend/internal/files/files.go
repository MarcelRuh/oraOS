// Package files ist das Dateien-Modul: Ordner auf der Systemplatte (/DATA)
// und in den Speicher-Pools ansehen, Dateien hoch- und herunterladen,
// Ordner anlegen, umbenennen und löschen.
//
// Alle Zugriffe bleiben in einem der freigegebenen Hauptordner (Roots).
// Pfade werden über os.Root aufgelöst; Änderungen laufen über das Handle des
// Elternordners (openat/renameat2/unlinkat mit O_NOFOLLOW). So führen weder
// „..“ noch symbolische Links aus dem Hauptordner hinaus.
package files

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"oraos/internal/external"
	"oraos/internal/mdraid"
	"oraos/internal/plans"
	"oraos/internal/safeopen"
	"oraos/internal/single"
	"oraos/internal/storage"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// SystemPath bleibt beim Umzug auf ein Einzellaufwerk unverändert.
const SystemPath = "/DATA"

// MaxEntries begrenzt die Einträge, die für einen Ordner geliefert werden.
const MaxEntries = 5000

// Arten von Hauptordnern und Einträgen.
const (
	RootSystem = "system"
	RootLegacy = "legacy"
	RootPool   = "pool"
	RootRAID   = "raid"
	RootSingle = "single"
	RootUSB    = "usb"

	KindDir   = "dir"
	KindFile  = "file"
	KindOther = "other"
)

// Service stellt das Dateien-Modul bereit.
type Service struct {
	RAID   *mdraid.Manager
	Single interface {
		Status() (single.View, error)
	}
	USBMounts func() []external.USBMount
	// SystemRoot ist der Ordner /DATA auf dem Rechner (im Entwicklermodus
	// unter devfs). Er wird als „/DATA“ angezeigt.
	SystemRoot  string
	systemFiles os.FileInfo // geprüfte Ablage auf der Systemplatte, unabhängig von /DATA
	// LegacyRoot ist der App-Datenordner aus oraOS 0.3 (nur wenn vorhanden).
	LegacyRoot string
	// Datasets liefert die ZFS-Datasets; ihre Einhängepunkte werden zu
	// Hauptordnern.
	Datasets func(ctx context.Context) ([]storage.Dataset, error)
	// Snapshots liefert die Snapshots eines Datasets für den Versionsverlauf.
	Snapshots func(ctx context.Context, dataset string) ([]storage.Snapshot, error)
	// HostPath bildet einen Einhängepunkt auf den Pfad auf dem Rechner ab
	// (nur im Entwicklermodus gesetzt).
	HostPath func(string) string
	// Protected liefert Ordner (Pfad auf dem Rechner → Grund), die nicht
	// gelöscht oder umbenannt werden dürfen, z. B. Datenordner von Apps.
	Protected func(ctx context.Context) map[string]string
	// Chown: neue Dateien und Ordner bekommen den Eigentümer des
	// Elternordners (nur sinnvoll, wenn oraOS als root läuft).
	Chown bool

	// PoolStatus supplies the read-only zpool status needed for physical media attribution.
	PoolStatus sysexec.Runner
	Store      *store.Store
	Log        *slog.Logger
	Now        func() time.Time // nil: time.Now

	copies    copyJobs
	transfers transferGate
	uploads   atomic.Int64 // inkl. Wiederherstellung aus einem Snapshot
	trashMu   sync.Mutex   // Verschieben, Wiederherstellen und endgültiges Löschen ausschließen
	favMu     sync.Mutex   // schützt das Lesen-Ändern-Schreiben der Favoriten
	linkMu    sync.Mutex   // dasselbe für die Freigabelinks
	linkHash  sync.Mutex   // Link-Passwörter werden nur nacheinander geprüft
}

// Root ist ein freigegebener Hauptordner.
type Root struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// DataDrive verbindet /DATA mit dem separaten Dateibereich desselben aktiven Laufwerks.
	DataDrive string `json:"dataDrive,omitempty"`
	// Speicherplatz des Dateisystems bzw. Speicherbereichs (0 = unbekannt).
	TotalBytes     uint64 `json:"totalBytes"`
	AvailableBytes uint64 `json:"availableBytes"`
	host           string
	diskID         string // Stabile Zuordnung des Einzellaufwerks für Netzlaufwerke.
	mountID        uint64 // USB und RAID: bei jedem Zugriff gegen den offenen Deskriptor prüfen.
	// mounts: Pfade aller Speicherbereiche, wahr = eingehängt.
	mounts map[string]bool
	// hostMounts: dasselbe nach tatsächlichem Pfad auf dem Rechner, falls der
	// Hauptordner selbst über einen Link in einen Pool führt.
	hostMounts map[string]bool
}

// capacity füllt Gesamt- und freien Platz über statfs.
func (r *Root) capacity() {
	var st unix.Statfs_t
	if err := unix.Statfs(r.host, &st); err != nil || st.Bsize <= 0 {
		return
	}
	r.setCapacity(st)
}

func (r *Root) setCapacity(st unix.Statfs_t) {
	bs := uint64(st.Bsize)
	r.TotalBytes = st.Blocks * bs
	r.AvailableBytes = st.Bavail * bs
}

// Entry ist ein Eintrag in einem Ordner.
type Entry struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Link       bool   `json:"link"`
	Size       int64  `json:"size"`
	ModifiedAt string `json:"modifiedAt"`
	// Protected: darf nicht gelöscht oder umbenannt werden (eigener
	// Speicherbereich oder Datenordner einer App).
	Protected bool `json:"protected"`
}

// Listing ist der Inhalt eines Ordners.
type Listing struct {
	Path      string  `json:"path"`
	Root      Root    `json:"root"`
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated"`
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *Service) host(p string) string {
	if s.HostPath != nil {
		return s.HostPath(p)
	}
	return p
}

// systemDirs sind Ordner des Betriebssystems; Datasets, die dort eingehängt
// sind (z. B. bei ZFS als Wurzel-Dateisystem), werden nie freigegeben.
var systemDirs = map[string]bool{
	"bin": true, "boot": true, "dev": true, "etc": true, "lib": true,
	"lib32": true, "lib64": true, "libx32": true, "proc": true, "root": true,
	"run": true, "sbin": true, "sys": true, "tmp": true, "usr": true, "var": true,
}

func systemMount(mp string) bool {
	if mp == "/" {
		return true
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(mp, "/"), "/")
	return systemDirs[first]
}

func within(p, root string) bool {
	return p == root || strings.HasPrefix(p, strings.TrimSuffix(root, "/")+"/")
}

type usbAccess struct{}
type systemFilesAccess struct{}

// WithUSB ergänzt im angemeldeten Dateimanager Systemablage und Wechseldatenträger.
// Ohne diese Freigabe bleiben z. B. App-Ordner, VMs und öffentliche Links
// auf dauerhafte Speicher beschränkt.
func WithUSB(ctx context.Context) context.Context {
	return context.WithValue(withSystemFiles(ctx), usbAccess{}, true)
}

// Dauerhafte Freigabelinks dürfen auf die Systemablage, aber nie auf USB zeigen.
func withSystemFiles(ctx context.Context) context.Context {
	return context.WithValue(ctx, systemFilesAccess{}, true)
}

// Roots liefert die freigegebenen Hauptordner für die aktuelle Auswahl.
func (s *Service) Roots(ctx context.Context) ([]Root, error) {
	roots, err := s.localRoots(ctx)
	if err != nil {
		return nil, err
	}
	return append(roots, s.USBRoots(ctx, "")...), nil
}

// USBRoots prüft nur die USB-Laufwerke, ohne Pools oder Snapshots abzufragen.
// Mit einem Pfad wird nur das dafür infrage kommende Laufwerk geöffnet.
func (s *Service) USBRoots(ctx context.Context, requested string) []Root {
	out := []Root{}
	if s.USBMounts == nil || ctx.Value(usbAccess{}) != true {
		return out
	}
	for _, m := range s.USBMounts() {
		if m.MountID == 0 || path.Dir(m.Path) != path.Clean(sysexec.ExternalRoot) || path.Clean(m.Path) != m.Path {
			continue
		}
		if requested != "" && !within(requested, m.Path) {
			continue
		}
		r := Root{Kind: RootUSB, Path: m.Path, Name: m.Name, host: s.host(m.Path), mountID: m.MountID}
		d, err := os.OpenFile(r.host, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
		if err != nil {
			continue
		}
		var st unix.Statfs_t
		if r.sameMount(d) && unix.Fstatfs(int(d.Fd()), &st) == nil && st.Bsize > 0 {
			r.setCapacity(st)
			out = append(out, r)
		}
		d.Close()
	}
	return out
}

func (r Root) sameMount(f *os.File) bool {
	id, err := safeopen.MountID(int(f.Fd()))
	return err == nil && id == r.mountID
}

func (s *Service) localRoots(ctx context.Context) ([]Root, error) {
	roots, _, err := s.RootInventory(ctx)
	if err != nil {
		// Ohne Pools bleibt die Systemplatte trotzdem erreichbar.
		s.log().Warn("Datasets für das Dateien-Modul nicht lesbar", "err", err)
	}
	return roots, nil
}

// RootInventory liefert die zu den Hauptordnern gehörende Momentaufnahme
// der Datasets. Der Bericht muss sie nicht ein zweites Mal abfragen.
func (s *Service) RootInventory(ctx context.Context) ([]Root, []storage.Dataset, error) {
	var out []Root
	var ds []storage.Dataset
	var err error
	add := func(r Root) {
		fi, err := os.Stat(r.host)
		if err != nil || !fi.IsDir() {
			return
		}
		for _, o := range out {
			if within(r.Path, o.Path) {
				return
			}
		}
		if r.TotalBytes == 0 {
			r.capacity()
		}
		out = append(out, r)
	}
	systemName := "Systemplatte"
	showSystem := filepath.IsAbs(s.SystemRoot)
	var dataDrive string
	var extra *Root
	if s.Single != nil {
		view, e := s.Single.Status()
		if e != nil {
			return nil, nil, e
		}
		if len(view.Disks) > 0 {
			disk := view.Disks[0]
			if disk.State == "active" {
				systemName = disk.Name + " · /DATA"
				showSystem = showSystem && disk.Online
				if showSystem {
					dataDrive = disk.Name
				}
			}
			if disk.Online {
				extra = &Root{Path: disk.Path, Name: disk.Name, Kind: RootSingle, diskID: disk.ByID, DataDrive: dataDrive, host: s.host(disk.Path)}
			}
		}
	}
	// /DATA zuerst, solange es selbst zur Systemplatte gehört.
	data := Root{Path: SystemPath, Name: systemName, Kind: RootSystem, DataDrive: dataDrive, host: filepath.Clean(s.SystemRoot)}
	if showSystem && dataDrive == "" {
		add(data)
	}
	if s.systemFiles != nil && ctx.Value(systemFilesAccess{}) == true {
		if fi, err := s.systemFilesInfo(false); err == nil && os.SameFile(fi, s.systemFiles) {
			add(Root{Path: systemFilesPath, Name: "Systemplatte", Kind: RootSystem, host: s.host(systemFilesPath)})
		}
	}
	if showSystem && dataDrive != "" {
		add(data)
	}
	if extra != nil {
		add(*extra)
	}
	if s.RAID != nil {
		v, e := s.RAID.Status()
		if e != nil {
			s.log().Warn("RAID-Konfiguration nicht lesbar", "err", e)
		}
		for _, a := range v.Arrays {
			if a.MountID != 0 {
				add(Root{Path: a.Path, Name: a.Name, Kind: RootRAID, host: s.host(a.Path), mountID: a.MountID, TotalBytes: a.TotalBytes, AvailableBytes: a.AvailableBytes})
			}
		}
	}
	if filepath.IsAbs(s.LegacyRoot) {
		p := filepath.Clean(s.LegacyRoot)
		add(Root{Path: p, Name: "App-Daten (oraOS 0.3)", Kind: RootLegacy, host: p})
	}
	mounts := map[string]bool{}
	if s.Datasets != nil {
		ds, err = s.Datasets(ctx)
		sort.Slice(ds, func(i, j int) bool {
			if len(ds[i].Mountpoint) != len(ds[j].Mountpoint) {
				return len(ds[i].Mountpoint) < len(ds[j].Mountpoint)
			}
			return ds[i].Name < ds[j].Name
		})
		for _, d := range ds {
			if path.IsAbs(d.Offline) {
				if off := path.Clean(d.Offline); !mounts[off] {
					mounts[off] = false
				}
			}
			if !path.IsAbs(d.Mountpoint) {
				continue // none, legacy, -
			}
			mp := path.Clean(d.Mountpoint)
			mounts[mp] = true
			if systemMount(mp) || (s.systemFiles != nil && (within(mp, path.Dir(systemFilesPath)) || mp == "/srv")) {
				continue
			}
			r := Root{Path: mp, Name: d.Name, Kind: RootPool, host: filepath.Clean(s.host(mp))}
			// Bei ZFS zeigt statfs nur den Platz des einzelnen Datasets;
			// belegt + frei des Datasets entspricht dem nutzbaren Pool.
			if total := d.UsedBytes + d.AvailableBytes; total > 0 {
				r.TotalBytes, r.AvailableBytes = total, d.AvailableBytes
			}
			add(r)
		}
	}
	hostMounts := make(map[string]bool, len(mounts))
	for p, on := range mounts {
		// Führen zwei Pfade zum selben Ordner, zählt der eingehängte.
		h := realPath(s.host(p))
		hostMounts[h] = hostMounts[h] || on
	}
	for i := range out {
		out[i].mounts, out[i].hostMounts = mounts, hostMounts
	}
	return out, ds, err
}

// offline meldet, ob der angezeigte Pfad p zu einem Speicherbereich gehört,
// der gerade nicht eingehängt ist. Der tiefste Einhängepunkt entscheidet.
func (r Root) offline(p string) bool {
	// Der Hauptordner selbst ist immer da: Nicht eingehängte werden keiner.
	// Auch ein fremder Pool, der auf SystemPath zeigt, darf die Systemplatte
	// nicht sperren; oraOS selbst hängt dort nie etwas ein.
	return missing(r.mounts, p, r.Path)
}

// missing sucht den tiefsten Einhängepunkt über p (unterhalb von top) und
// meldet, ob er fehlt.
func missing(mounts map[string]bool, p, top string) bool {
	for p != top && p != "/" && p != "." {
		if on, ok := mounts[p]; ok {
			return !on
		}
		p = path.Dir(p)
	}
	return false
}

// realPath löst Links in p auf; fehlt nur der letzte Ordner, die darüber.
func realPath(p string) string {
	p = filepath.Clean(p)
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(dir, filepath.Base(p))
	}
	return p
}

func offlineErr() error {
	return svc.Conflict("folder_offline", "Dieser Ordner ist gerade nicht eingehängt. Sieh unter „Speicher“ nach.")
}

// resolve findet den Hauptordner zu einem angezeigten Pfad und den Pfad
// darin ("." für den Hauptordner selbst).
func (s *Service) resolve(ctx context.Context, p string) (Root, string, error) {
	if !validPath(p) {
		return Root{}, "", svc.Bad("bad_path", "Ungültiger Pfad.")
	}
	clean := path.Clean(p)
	if within(p, sysexec.ExternalRoot) || within(clean, sysexec.ExternalRoot) {
		// Kein Wechsel des Laufwerks durch einen relativen Elternpfad.
		if strings.Contains(p+"/", "/../") {
			return Root{}, "", svc.NotFound("path_not_found", "Diesen Ordner gibt es nicht oder er ist nicht freigegeben.")
		}
		return pick(s.USBRoots(ctx, clean), clean)
	}
	roots, err := s.localRoots(ctx)
	if err != nil {
		return Root{}, "", err
	}
	return pick(roots, clean)
}

// validPath prüft die Form eines angezeigten Pfads.
func validPath(p string) bool {
	return p != "" && strings.HasPrefix(p, "/") && len(p) <= 4096 && !strings.ContainsRune(p, 0) && utf8.ValidString(p)
}

// pick ordnet einen angezeigten Pfad dem passenden Hauptordner zu.
func pick(roots []Root, p string) (Root, string, error) {
	p = path.Clean(p)
	best := -1
	for i, r := range roots {
		if within(p, r.Path) && (best < 0 || len(r.Path) > len(roots[best].Path)) {
			best = i
		}
	}
	if best < 0 {
		return Root{}, "", svc.NotFound("path_not_found", "Diesen Ordner gibt es nicht oder er ist nicht freigegeben.")
	}
	r := roots[best]
	rel := strings.TrimPrefix(strings.TrimPrefix(p, r.Path), "/")
	if rel == "" {
		rel = "."
	}
	if strings.Contains("/"+rel+"/", "/"+TrashDir+"/") {
		// Der Papierkorb ist nur über die Papierkorb-Funktionen erreichbar.
		return Root{}, "", svc.NotFound("path_not_found", "Diesen Ordner gibt es nicht oder er ist nicht freigegeben.")
	}
	if r.offline(p) {
		return Root{}, "", offlineErr()
	}
	return r, rel, nil
}

// reserved: Name, der für den Papierkorb freigehalten wird.
func reserved(name string) bool {
	return name == TrashDir
}

func reservedErr() error {
	return svc.Bad("reserved_name", "Dieser Name ist für den Papierkorb von oraOS reserviert.")
}

func display(r Root, rel string) string {
	if rel == "." {
		return r.Path
	}
	return path.Join(r.Path, rel)
}

// openDir öffnet einen Ordner innerhalb des Hauptordners r.
func openDir(r Root, root *os.Root, rel string) (*os.File, error) {
	f, err := root.Open(rel)
	if err != nil {
		return nil, mapErr(err)
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, mapErr(err)
	}
	if !fi.IsDir() {
		f.Close()
		return nil, svc.Bad("not_a_folder", "Das ist kein Ordner.")
	}
	// Ein Link darf nicht in einen nicht eingehängten Speicherbereich führen.
	if r.offlineAt(f, display(r, rel), "") {
		f.Close()
		return nil, offlineErr()
	}
	return f, nil
}

// offlineAt prüft wie offline, aber nach dem tatsächlichen Ort des geöffneten
// Ordners (oder der Datei) f, damit Links nicht daran vorbeiführen. rest ist
// ein Name oder Pfad darin, den es noch nicht geben muss; shown gilt, wenn sich
// der Ort nicht bestimmen lässt.
func (r Root) offlineAt(f *os.File, shown, rest string) bool {
	if r.Kind == RootUSB || r.Kind == RootRAID {
		// Nach dem Aushängen bleibt der lokale Ordner stehen. Nur das
		// tatsächlich geöffnete Laufwerk darf gelesen oder verändert werden.
		return !r.sameMount(f)
	}
	host := realDir(f, "")
	if host == "" {
		return r.offline(path.Join(shown, rest))
	}
	base := realPath(r.host)
	host = filepath.Join(host, filepath.FromSlash(rest))
	if missing(r.hostMounts, host, base) {
		return true
	}
	in, err := filepath.Rel(base, host)
	if err != nil {
		return r.offline(path.Join(shown, rest))
	}
	return r.offline(path.Join(r.Path, filepath.ToSlash(in)))
}

// List liefert den Inhalt eines Ordners (Ordner zuerst, dann nach Name).
func (s *Service) List(ctx context.Context, p string) (Listing, error) {
	if err := ctx.Err(); err != nil {
		return Listing{}, err
	}
	r, rel, err := s.resolve(ctx, p)
	if err != nil {
		return Listing{}, err
	}
	root, err := os.OpenRoot(r.host)
	if err != nil {
		return Listing{}, mapErr(err)
	}
	defer root.Close()
	d, err := openDir(r, root, rel)
	if err != nil {
		return Listing{}, err
	}
	defer d.Close()
	dirDev := devOf(d)
	prot := s.protected(ctx, r)
	dirHost := realDir(d, filepath.Join(r.host, filepath.FromSlash(rel)))
	out := Listing{Path: display(r, rel), Root: r, Entries: []Entry{}}
	for {
		if err := ctx.Err(); err != nil {
			return Listing{}, err
		}
		batch, err := d.ReadDir(256)
		if err != nil && !errors.Is(err, io.EOF) {
			return Listing{}, mapErr(err)
		}
		for _, de := range batch {
			if reserved(de.Name()) || temporaryEntry(de.Name()) {
				continue
			}
			if len(out.Entries) >= MaxEntries {
				out.Truncated = true
				break
			}
			out.Entries = append(out.Entries, entry(root, rel, de, dirDev, dirHost, prot))
		}
		if out.Truncated || err != nil || len(batch) == 0 {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return Listing{}, err
	}
	if len(out.Entries) > 1 {
		keys := make([]string, len(out.Entries))
		for i := range out.Entries {
			keys[i] = strings.ToLower(out.Entries[i].Name)
		}
		sort.Sort(listOrder{out.Entries, keys})
	}
	return out, nil
}

// Jeden Namen nur einmal in Kleinbuchstaben umwandeln. Die Schlüssel
// werden nach der Sortierung frei, auch wenn die Liste noch gebraucht wird.
type listOrder struct {
	entries []Entry
	keys    []string
}

func (l listOrder) Len() int { return len(l.entries) }
func (l listOrder) Swap(i, j int) {
	l.entries[i], l.entries[j] = l.entries[j], l.entries[i]
	l.keys[i], l.keys[j] = l.keys[j], l.keys[i]
}
func (l listOrder) Less(i, j int) bool {
	a, b := &l.entries[i], &l.entries[j]
	if (a.Kind == KindDir) != (b.Kind == KindDir) {
		return a.Kind == KindDir
	}
	if l.keys[i] != l.keys[j] {
		return l.keys[i] < l.keys[j]
	}
	return a.Name < b.Name
}

func entry(root *os.Root, rel string, de fs.DirEntry, dirDev uint64, dirHost string, prot map[string]string) Entry {
	e := Entry{Name: de.Name(), Kind: KindOther}
	if !utf8.ValidString(e.Name) {
		e.Name = strings.ToValidUTF8(e.Name, "�")
	}
	fi, err := de.Info()
	if err != nil {
		return e
	}
	e.ModifiedAt = fi.ModTime().UTC().Format(time.RFC3339)
	mode := fi.Mode()
	if mode&fs.ModeSymlink != 0 {
		e.Link = true
		// Ziel nur innerhalb des Hauptordners auflösen: os.Root lehnt
		// Links ab, die hinausführen (die bleiben „other“).
		if st, err := root.Stat(path.Join(rel, de.Name())); err == nil {
			fi = st
			mode = st.Mode()
		}
	}
	switch {
	case mode.IsDir():
		e.Kind = KindDir
	case mode.IsRegular():
		e.Kind = KindFile
		e.Size = fi.Size()
	}
	if !e.Link && e.Kind == KindDir {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && uint64(st.Dev) != dirDev {
			e.Protected = true // eigener Speicherbereich (Dataset/Einhängepunkt)
		}
	}
	if !e.Link {
		if _, ok := protectedReason(filepath.Join(dirHost, de.Name()), prot); ok {
			e.Protected = true
		}
	}
	return e
}

// protected sammelt die geschützten Ordner (Pfad auf dem Rechner → Grund).
// Dazu gehören die leeren Ordner nicht eingehängter Speicherbereiche in r.
func (s *Service) protected(ctx context.Context, r Root) map[string]string {
	m := map[string]string{}
	add := func(k, v string) {
		if !filepath.IsAbs(k) {
			return
		}
		if real, err := filepath.EvalSymlinks(k); err == nil {
			k = real
		}
		m[filepath.Clean(k)] = v
	}
	base := realPath(r.host)
	for p, on := range r.hostMounts {
		if !on && p != base && within(p, base) {
			add(p,
				"Ein eigener Speicherbereich, der gerade nicht eingehängt ist. Verwalte ihn unter „Speicher“.")
		}
	}
	if s.Protected != nil {
		for k, v := range s.Protected(ctx) {
			add(k, v)
		}
	}
	return m
}

// protectedReason prüft, ob host selbst geschützt ist.
func protectedReason(host string, prot map[string]string) (string, bool) {
	r, ok := prot[filepath.Clean(host)]
	return r, ok
}

// containsProtected prüft, ob unter host ein geschützter Ordner liegt.
func containsProtected(host string, prot map[string]string) (string, bool) {
	host = filepath.Clean(host)
	for k, v := range prot {
		if within(k, host) {
			return v, true
		}
	}
	return "", false
}

// Open öffnet eine Datei zum Herunterladen.
func (s *Service) Open(ctx context.Context, p string) (*os.File, fs.FileInfo, error) {
	r, rel, err := s.resolve(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	root, err := os.OpenRoot(r.host)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	defer root.Close()
	// Eine Pipe im Dateiordner darf das Öffnen (z. B. als ISO) nicht blockieren.
	f, err := root.OpenFile(rel, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, mapErr(err)
	}
	if !fi.Mode().IsRegular() {
		f.Close()
		return nil, nil, svc.Bad("not_a_file", "Nur Dateien lassen sich herunterladen.")
	}
	if r.offlineAt(f, display(r, rel), "") {
		f.Close()
		return nil, nil, offlineErr()
	}
	return f, fi, nil
}

// ValidName prüft einen Datei- oder Ordnernamen (ein einzelner Bestandteil).
func ValidName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 || !utf8.ValidString(name) {
		return false
	}
	if strings.TrimSpace(name) == "" {
		return false
	}
	for _, c := range name {
		if c == '/' || c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

func badName() error {
	return svc.Bad("bad_name", "Ungültiger Name. Erlaubt ist ein Name ohne „/“, höchstens 255 Bytes.")
}

// mapErr übersetzt Dateisystemfehler in verständliche Meldungen.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	var se *svc.Error
	if errors.As(err, &se) {
		return err
	}
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOENT):
		return svc.NotFound("path_not_found", "Diesen Ordner oder diese Datei gibt es nicht (mehr).")
	case errors.Is(err, fs.ErrExist), errors.Is(err, syscall.EEXIST), errors.Is(err, syscall.ENOTEMPTY):
		return svc.Conflict("name_taken", "Hier gibt es schon etwas mit diesem Namen.")
	case errors.Is(err, syscall.ENOTDIR):
		return svc.Bad("not_a_folder", "Das ist kein Ordner.")
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return svc.Conflict("no_space", "Nicht genug freier Speicher (oder das Kontingent des Ordners ist voll).")
	case errors.Is(err, syscall.EROFS):
		return svc.Conflict("read_only", "Dieser Speicher ist schreibgeschützt.")
	case errors.Is(err, syscall.EBUSY):
		return svc.Conflict("busy", "Der Ordner wird gerade benutzt (z. B. als eigener Speicherbereich).")
	case errors.Is(err, syscall.EXDEV):
		return svc.Bad("cross_device", "Verschieben zwischen Speicherbereichen ist nicht möglich.")
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return svc.Forbidden("permission_denied", "Dafür fehlen oraOS die Rechte auf dem Rechner.")
	case errors.Is(err, syscall.ENAMETOOLONG):
		return badName()
	case strings.Contains(err.Error(), "path escapes"):
		return svc.Forbidden("outside_root", "Dieser Pfad führt aus dem freigegebenen Ordner hinaus.")
	}
	return svc.Internal("", err)
}

func (s *Service) audit(ctx context.Context, a plans.Actor, action string, err error, detail map[string]any) {
	ev := "done"
	if err != nil {
		ev = "failed"
		detail["error"] = err.Error()
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, action, ev, detail)
}
