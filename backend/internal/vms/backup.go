package vms

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"oraos/internal/backupcrypt"
	"oraos/internal/backupdest"
	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

const (
	maxListed = 500
	keepFree  = 512 << 20 // das Ziel kann die Systemplatte sein
	stamp     = "20060102-150405"
)

// Die Endung .vm.tar.gz hält VM- und App-Sicherungen im selben Ordner
// auseinander: Liste und Aufbewahrung der Apps kennen nur <App>-<Zeit>.tar.gz.
// Verschlüsselte Sicherungen tragen zusätzlich .age.
var backupName = regexp.MustCompile(`^([0-9a-f]{16})-([0-9]{8}-[0-9]{6})(?:-([0-9]{1,3}))?[.]vm[.]tar[.]gz(?:[.]age)?$`)

type BackupFile struct {
	File string `json:"file"` // <VM-ID>/<Dateiname>, relativ zum Zielordner
	Size int64  `json:"size"`
}

type BackupInfo struct {
	File     string    `json:"file"`
	VM       string    `json:"vm"`
	Name     string    `json:"name"`
	Template string    `json:"template"`
	Disk     int       `json:"diskGiB"`
	Size     int64     `json:"size"`
	Created  time.Time `json:"createdAt"`
	// Encrypted: Die Datei lässt sich nur mit dem Sicherungsschlüssel lesen.
	Encrypted bool `json:"encrypted"`
	// Problem nennt den Grund, wenn die Sicherung gerade nicht lesbar ist:
	// backup_key_missing, backup_key_unavailable, backup_invalid oder
	// backup_unreadable.
	Problem string `json:"problem,omitempty"`
}

func adminOnly(a plans.Actor) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	return nil
}

func within(parent, path string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// BackupFolder übersetzt einen Ordner aus „Dateien“ in den Pfad auf dem Rechner.
func (s *Service) BackupFolder(ctx context.Context, folder string, create bool) (string, error) {
	if backupdest.External(folder) {
		return backupdest.Check(folder, create)
	}
	if !strings.HasPrefix(folder, "/") {
		return "", svc.Bad("invalid_target", "Bitte einen Ordner aus „Dateien“ wählen.")
	}
	dir, err := s.files.EnsureDir(ctx, folder, create)
	if err != nil {
		return "", err
	}
	if within(s.dir, dir) || within(dir, s.dir) {
		return "", svc.Bad("invalid_target", "In diesem Ordner kann oraOS keine Sicherungen ablegen. Bitte einen anderen wählen.")
	}
	return dir, nil
}

// Saving meldet, ob gerade eine VM gesichert oder wiederhergestellt wird.
func (s *Service) Saving() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saving != ""
}

func (s *Service) checkSaving(id string) error {
	if s.saving == id {
		return svc.Conflict("vm_saving", "Die VM wird gerade bearbeitet. Warte, bis der Vorgang abgeschlossen ist.")
	}
	return nil
}

func (s *Service) endSaving() {
	s.mu.Lock()
	s.saving = ""
	s.mu.Unlock()
}

func off(v VM) error {
	if v.State != "stopped" && v.State != "failed" {
		return svc.Conflict("vm_running", "„"+v.Name+"“ ist noch aktiv. Fahre die VM zuerst herunter.")
	}
	return nil
}

// savable lässt auch eine laufende VM zu. Während sie startet oder sich
// beendet, gibt es keinen Stand, auf den sich QEMU festlegen ließe.
func savable(v VM) error {
	if v.State == "running" && v.invocation != "" || off(v) == nil {
		return nil
	}
	return svc.Conflict("vm_state", "„"+v.Name+"“ startet oder beendet sich gerade. Versuche es gleich noch einmal.")
}

// Backup sichert eine VM nach dir (aus BackupFolder). Eine ausgeschaltete VM
// ist bis zum Ende gesperrt, eine laufende nur, bis QEMU ihren Stand kopiert
// hat (siehe live.go). Ein/Aus des Geräts bleibt bis zum Ende gesperrt.
func (s *Service) Backup(ctx context.Context, a plans.Actor, id, dir string) (BackupFile, error) {
	if err := adminOnly(a); err != nil {
		return BackupFile{}, err
	}
	if !s.create.TryLock() {
		return BackupFile{}, busy()
	}
	defer s.create.Unlock()
	// Ohne nutzbaren Schlüssel entsteht nie ersatzweise eine Klartextdatei.
	plan, err := s.Crypt.Plan(ctx)
	if err != nil {
		return BackupFile{}, err
	}
	v, err := s.lockGuest(ctx, id, savable)
	if err != nil {
		return BackupFile{}, err
	}
	defer s.endSaving()
	var out BackupFile
	err = s.audit(ctx, a, v, "backup", "", func() (err error) {
		if v.State == "running" {
			stage, err := s.liveCopy(ctx, v)
			// Die Kopie gehört nicht mehr zur VM, die ab hier frei ist.
			s.endSaving()
			if err == nil {
				defer os.RemoveAll(stage)
				out, err = writeBackup(ctx, dir, stage, v, keepFree, s.Crypt, plan, func() error { return nil })
			}
			return backupErr(err, "Die VM konnte nicht gesichert werden.")
		}
		out, err = writeBackup(ctx, dir, filepath.Join(s.dir, id), v, keepFree, s.Crypt, plan, func() error {
			// Ein Start außerhalb von oraOS umgeht die Sperre. Dann passen die
			// gelesenen Dateien womöglich nicht zusammen.
			now, err := s.current(ctx, id)
			if err != nil {
				return err
			}
			if off(now) != nil || now.Config != v.Config || now.invocation != "" && now.invocation != v.invocation {
				return svc.Conflict("vm_changed", "Die VM wurde während der Sicherung verändert. Die unvollständige Sicherung wurde verworfen.")
			}
			return nil
		})
		return backupErr(err, "Die VM konnte nicht gesichert werden.")
	})
	return out, err
}

func (s *Service) beginBackup(ctx context.Context, id string) (VM, error) {
	return s.lockGuest(ctx, id, off)
}

func (s *Service) lockGuest(ctx context.Context, id string, ready func(VM) error) (VM, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkPower(); err != nil {
		return VM{}, err
	}
	v, err := s.current(ctx, id)
	if err != nil {
		return VM{}, err
	}
	if err := ready(v); err != nil {
		return VM{}, err
	}
	s.saving = id
	return v, nil
}

func backupErr(err error, msg string) error {
	var known *svc.Error
	switch {
	case err == nil, errors.As(err, &known), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, unix.ENOSPC), errors.Is(err, unix.EDQUOT):
		return svc.Conflict("backup_no_space", "Im Zielordner ist nicht genug Platz für die Sicherung.")
	case errors.Is(err, unix.EFBIG):
		return svc.Conflict("backup_too_large", "Das Dateisystem im Zielordner erlaubt keine so großen Dateien (FAT32: höchstens 4 GiB).")
	}
	return svc.Internal(msg, err)
}

// spaceWriter hört auf, bevor eine Sicherung das Dateisystem ganz füllt.
type spaceWriter struct {
	*os.File
	left    int
	minimum uint64
}

func (w *spaceWriter) Write(p []byte) (int, error) {
	if w.left -= len(p); w.left < 0 {
		var fs unix.Statfs_t
		if unix.Fstatfs(int(w.Fd()), &fs) == nil && fs.Blocks > 0 && fs.Bavail*uint64(fs.Bsize) < w.minimum {
			return 0, unix.ENOSPC
		}
		w.left = 64 << 20
	}
	return w.File.Write(p)
}

// writeBackup schreibt und prüft eine Sicherung. Verschlüsselt wird beim
// Schreiben, auf dem Ziel liegt also auch zwischendurch kein Klartext.
func writeBackup(ctx context.Context, dest, src string, v VM, minimum uint64, crypt *backupcrypt.Service, plan backupcrypt.Plan, unchanged func() error) (BackupFile, error) {
	var none BackupFile
	root, err := backupdest.Open(dest, true)
	if err != nil {
		return none, svc.Bad("invalid_target", "Den Zielordner gibt es nicht (mehr).")
	}
	defer root.Close()
	if err := root.Mkdir(v.ID, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return none, err
	}
	sub, err := openSub(root, v.ID)
	if err != nil {
		return none, err
	}
	defer sub.Close()
	d, err := sub.Open(".")
	if err != nil {
		return none, err
	}
	defer d.Close()
	removeStale(sub, d, v.ID, time.Now())

	created := time.Now().Truncate(time.Second)
	name := v.ID + "-" + created.Format(stamp)
	part := "." + name + "-" + randomID(4) + ".part"
	f, err := sub.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return none, err
	}
	done := false
	defer func() {
		f.Close()
		if !done {
			sub.Remove(part)
		}
	}()
	sink, err := backupdest.ArchiveWriter(dest, struct{ io.Writer }{&spaceWriter{File: f, minimum: minimum}})
	if err != nil {
		return none, err
	}
	w := bufio.NewWriterSize(sink, copyBlock)
	m := manifest{Format: archiveFormat, Version: archiveVersion, ID: v.ID, Created: created.UTC(), Config: v.Config}
	enc, err := plan.Writer(w)
	if err != nil {
		return none, err
	}
	if err := writeArchive(ctx, enc, src, m); err != nil {
		return none, err
	}
	if err := enc.Close(); err != nil {
		return none, err
	}
	if err := w.Flush(); err != nil {
		return none, err
	}
	if err := f.Sync(); err != nil {
		return none, err
	}
	if err := unchanged(); err != nil {
		return none, err
	}
	f, err = backupdest.Readback(sub, part, f)
	if err != nil {
		return none, err
	}
	// Vom Datenträger zurücklesen, nicht aus dem Zwischenspeicher.
	_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return none, err
	}
	if err := verify(ctx, crypt, f); err != nil {
		return none, err
	}
	fi, err := f.Stat()
	if err != nil {
		return none, err
	}
	if err := f.Close(); err != nil {
		return none, err
	}
	final, err := publish(sub, int(d.Fd()), part, name, ".vm.tar.gz"+plan.Ext())
	if err != nil {
		return none, err
	}
	done = true
	if err := unix.Fsync(int(d.Fd())); err != nil && !errors.Is(err, unix.EINVAL) {
		return none, err
	}
	return BackupFile{File: v.ID + "/" + final, Size: fi.Size()}, nil
}

func verify(ctx context.Context, crypt *backupcrypt.Service, r io.Reader) error {
	a, err := openStored(crypt, svc.ContextReader(ctx, r))
	if err != nil {
		return err
	}
	return a.extract(ctx, func(_ archiveFile, r io.Reader) error {
		_, err := io.Copy(io.Discard, r)
		return err
	})
}

// publish benennt die fertige Datei um, ohne je eine vorhandene zu ersetzen.
func publish(sub *os.Root, dfd int, part, name, ext string) (string, error) {
	for n := 1; n <= 100; n++ {
		final := name
		if n > 1 {
			final += "-" + strconv.Itoa(n)
		}
		final += ext
		err := unix.Renameat2(dfd, part, dfd, final, unix.RENAME_NOREPLACE)
		if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EOPNOTSUPP) {
			// Manche Dateisysteme (z. B. Netzlaufwerke) kennen NOREPLACE nicht.
			if _, e := sub.Lstat(final); e == nil {
				err = unix.EEXIST
			} else if errors.Is(e, os.ErrNotExist) {
				err = unix.Renameat(dfd, part, dfd, final)
			} else {
				err = e
			}
		}
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		return final, err
	}
	return "", svc.Conflict("backup_exists", "Für diese Sekunde gibt es schon zu viele Sicherungen. Bitte gleich noch einmal versuchen.")
}

func openSub(root *os.Root, id string) (*os.Root, error) {
	fi, err := root.Lstat(id)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, svc.Conflict("invalid_target", "Im Zielordner liegt unter „"+id+"“ kein normaler Ordner.")
	}
	return root.OpenRoot(id)
}

// Reste eines Absturzes. Ein Tag Abstand schützt andere oraOS-Geräte,
// die gerade in denselben Netzwerkordner sichern.
func removeStale(sub *os.Root, d *os.File, id string, now time.Time) {
	entries, _ := d.ReadDir(-1)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "."+id+"-") || !strings.HasSuffix(e.Name(), ".part") {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() && now.Sub(fi.ModTime()) > 24*time.Hour {
			sub.Remove(e.Name())
		}
	}
}

type foundBackup struct {
	id, name, at string
	n            int
}

func newestFirst(a, b foundBackup) int {
	return cmp.Or(cmp.Compare(b.at, a.at), cmp.Compare(b.n, a.n), cmp.Compare(a.id, b.id))
}

func findBackups(root *os.Root, id string) ([]foundBackup, error) {
	sub, err := openSub(root, id)
	if err != nil {
		return nil, err
	}
	defer sub.Close()
	d, err := sub.Open(".")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	var out []foundBackup
	for _, e := range entries {
		m := backupName.FindStringSubmatch(e.Name())
		if m == nil || m[1] != id || !e.Type().IsRegular() {
			continue
		}
		n, _ := strconv.Atoi(m[3])
		out = append(out, foundBackup{id, e.Name(), m[2], n})
	}
	slices.SortFunc(out, newestFirst)
	return out, err
}

// ListBackups liest aus jeder Sicherung nur das Manifest, neueste zuerst.
func (s *Service) ListBackups(ctx context.Context, dir string) ([]BackupInfo, error) {
	list := []BackupInfo{}
	root, err := backupdest.Open(dir, false)
	if errors.Is(err, os.ErrNotExist) {
		return list, nil // entsteht mit der ersten Sicherung
	} else if err != nil {
		return nil, svc.Internal("Der Ordner mit den Sicherungen ist nicht lesbar.", err)
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return nil, svc.Internal("Der Ordner mit den Sicherungen ist nicht lesbar.", err)
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil, svc.Internal("Der Ordner mit den Sicherungen ist nicht lesbar.", err)
	}
	var found []foundBackup
	for _, e := range entries {
		if _, err := sysexec.VMUnit(e.Name()); err != nil || !e.IsDir() {
			continue
		}
		some, err := findBackups(root, e.Name())
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, svc.Internal("Die Sicherungen sind nicht lesbar.", err)
		}
		found = append(found, some...)
	}
	slices.SortFunc(found, newestFirst)
	for _, b := range found[:min(len(found), maxListed)] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, fi, err := openBackup(root, b.id, b.name)
		if err != nil {
			continue // gerade gelöscht
		}
		info := BackupInfo{File: b.id + "/" + b.name, VM: b.id, Size: fi.Size(), Encrypted: strings.HasSuffix(b.name, backupcrypt.Ext)}
		if a, err := openStored(s.Crypt, f); err == nil {
			info.Name, info.Template, info.Disk, info.Created = a.Config.Name, a.Config.Template, a.Config.Disk, a.Created
		} else {
			// Sichtbar lassen, damit man die Datei löschen kann.
			info.Name, info.Problem = "Beschädigte Sicherung", problem(err)
			if info.Problem != "backup_invalid" {
				info.Name = "VM " + b.id
			}
			info.Created, _ = time.ParseInLocation(stamp, b.at, time.Local)
		}
		f.Close()
		list = append(list, info)
	}
	return list, nil
}

// problem übersetzt einen Lesefehler in den Code für die Liste.
func problem(err error) string {
	var known *svc.Error
	if errors.As(err, &known) {
		return known.Code
	}
	return "backup_unreadable"
}

func openBackup(root *os.Root, id, name string) (*os.File, os.FileInfo, error) {
	sub, err := openSub(root, id)
	if err != nil {
		return nil, nil, err
	}
	defer sub.Close()
	// os.Root löst Links selbst auf, O_NOFOLLOW allein reicht daher nicht.
	fi, err := sub.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, os.ErrNotExist
	}
	f, err := sub.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	fi, err = f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = os.ErrNotExist
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, fi, nil
}

// pick öffnet genau eine Sicherung aus der Liste.
func pick(dir, file string) (root *os.Root, f *os.File, id, name string, err error) {
	id, name, _ = strings.Cut(file, "/")
	if m := backupName.FindStringSubmatch(name); m == nil || m[1] != id {
		return nil, nil, "", "", svc.Bad("invalid_backup", "Diese Sicherung gibt es nicht.")
	}
	root, err = backupdest.Open(dir, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, "", "", svc.NotFound("backup_not_found", "Den Ordner mit den Sicherungen gibt es nicht (mehr).")
	}
	if err == nil {
		f, _, err = openBackup(root, id, name)
		if err != nil {
			root.Close()
		}
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ELOOP) {
		err = svc.NotFound("backup_not_found", "Diese Sicherung gibt es nicht (mehr).")
	}
	return root, f, id, name, backupErr(err, "Die Sicherung ist nicht lesbar.")
}

func (s *Service) DeleteBackup(ctx context.Context, a plans.Actor, dir, file string) error {
	if err := adminOnly(a); err != nil {
		return err
	}
	root, f, id, name, err := pick(dir, file)
	if err != nil {
		return err
	}
	defer root.Close()
	v := VM{ID: id, Config: Config{Name: name}}
	if m, err := openStored(s.Crypt, f); err == nil {
		v.Config = m.Config
	}
	f.Close()
	return s.audit(ctx, a, v, "backup_delete", "", func() error {
		if err := root.Remove(id + "/" + name); err != nil {
			return svc.Internal("Die Sicherung konnte nicht gelöscht werden.", err)
		}
		_ = root.Remove(id) // gelingt nur, wenn der Ordner leer ist
		return nil
	})
}

// PruneBackups behält die neuesten Sicherungen einer VM. skip nennt Dateien,
// die weder mitzählen noch gelöscht werden (bei der Prüfung aufgefallen).
func (s *Service) PruneBackups(dir, latest string, keep int, skip func(file string) bool) error {
	id, name, _ := strings.Cut(latest, "/")
	if _, err := sysexec.VMUnit(id); err != nil || keep < 1 {
		return svc.Bad("invalid_input", "Ungültige Aufbewahrung.")
	}
	root, err := backupdest.Open(dir, false)
	if err != nil {
		return err
	}
	defer root.Close()
	list, err := findBackups(root, id)
	if err != nil {
		return err
	}
	// Nur vom geprüften Archiv aus rückwärts zählen. So bleiben bei einer
	// Uhrkorrektur auch Archive mit einem späteren Zeitstempel erhalten.
	i := slices.IndexFunc(list, func(b foundBackup) bool { return b.name == name })
	if i < 0 {
		return errors.New("die gerade geprüfte Sicherung fehlt")
	}
	list = slices.DeleteFunc(list[i:], func(b foundBackup) bool {
		return skip != nil && b.name != name && skip(id+"/"+b.name)
	})
	var failed error
	for _, b := range list[min(keep, len(list)):] {
		if err := root.Remove(id + "/" + b.name); err != nil && !errors.Is(err, os.ErrNotExist) {
			failed = err
		}
	}
	return failed
}

// RestoreBackup legt aus einer Sicherung immer eine neue, ausgeschaltete VM
// an. Sichtbar wird sie erst, wenn alle Dateien vollständig und geprüft sind.
func (s *Service) RestoreBackup(ctx context.Context, a plans.Actor, dir, file, name string) (VM, error) {
	return s.RestoreBackupTo(ctx, a, dir, file, name, "")
}

func (s *Service) RestoreBackupTo(ctx context.Context, a plans.Actor, dir, file, name, storage string) (VM, error) {
	if err := adminOnly(a); err != nil {
		return VM{}, err
	}
	if !s.create.TryLock() {
		return VM{}, busy()
	}
	defer s.create.Unlock()
	h := s.probe()
	if !h.Available {
		return VM{}, svc.Unavailable("vm_unavailable", h.Reason, nil)
	}
	root, f, _, _, err := pick(dir, file)
	if err != nil {
		return VM{}, err
	}
	defer root.Close()
	defer f.Close()
	ar, err := openStored(s.Crypt, f)
	if err != nil {
		return VM{}, backupErr(err, "Die Sicherung ist nicht lesbar.")
	}
	c := ar.Config
	c.Storage = normalizeStorage(storage)
	// Eine importierte Kopie darf weder selbst starten noch im LAN erscheinen oder Geräte beanspruchen.
	c.Autostart, c.StartOrder, c.StartDelay, c.LAN, c.Devices = false, 0, 0, "", ""
	c.Name = name
	if err := fits(c, h); err != nil {
		return VM{}, err
	}
	required := ar.space()
	v := VM{ID: randomID(8), Config: c, State: "stopped"}
	v.MAC = macAddress(v.ID)
	_, free, err := s.storage(c.Storage, h.Free, true)
	if err != nil {
		return VM{}, err
	}
	if err := s.beginRestore(v, free, required); err != nil {
		return VM{}, err
	}
	defer s.endSaving()
	err = s.audit(ctx, a, v, "restore", "", func() error {
		err := s.restore(ctx, ar, v)
		if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) {
			return noRoom()
		}
		return backupErr(err, "Die VM konnte nicht wiederhergestellt werden.")
	})
	if err != nil {
		return VM{}, err
	}
	return v, nil
}

// fits prüft, ob die gesicherte VM auf dieses Gerät passt.
func fits(c Config, h Overview) error {
	if c.CPUs > h.MaxCPUs || c.Memory > h.MaxMemory {
		return svc.Bad("vm_size", fmt.Sprintf("Diese VM braucht %d Kerne und %d MiB RAM. Auf diesem Gerät sind höchstens %d Kerne und %d MiB möglich.", c.CPUs, c.Memory, h.MaxCPUs, h.MaxMemory))
	}
	return c.validate(h)
}

func noRoom() error {
	return svc.Conflict("vm_space", "Zu wenig Platz für die Dateien der VM und 2 GiB Reserve auf dem gewählten Speicher.")
}

func (s *Service) beginRestore(v VM, free, required uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkPower(); err != nil {
		return err
	}
	existing, err := s.inventory()
	if err != nil {
		return err
	}
	if len(existing) >= maxGuests {
		return svc.Conflict("vm_limit", "Es sind schon 64 Maschinen angelegt.")
	}
	for _, other := range existing {
		if strings.EqualFold(other.Name, v.Name) {
			return svc.Conflict("vm_exists", "Dieser Name wird bereits verwendet.")
		}
	}
	if free < required {
		return noRoom()
	}
	s.saving = v.ID
	return nil
}

func (s *Service) restore(ctx context.Context, ar *archive, v VM) error {
	return s.restoreGuest(ctx, ar, v, nil)
}

func (s *Service) restoreGuest(ctx context.Context, ar *archive, v VM, original *VM) error {
	root, _, err := s.storage(v.Storage, 0, false)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(root, ".create-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	err = ar.extract(ctx, func(f archiveFile, r io.Reader) error {
		return unpack(filepath.Join(dir, f.Name), f.Size, r)
	})
	if err != nil {
		return err
	}
	if original != nil {
		if err := s.keepMedia(*original, dir); err != nil {
			return err
		}
	}
	if err := config(dir, v.Config); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if original != nil {
		if err := s.unchanged(ctx, *original); err != nil {
			return err
		}
	}
	return s.publish(dir, v, original != nil)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
