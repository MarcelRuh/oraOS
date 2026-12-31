package vms

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/backupcrypt"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

// Lokale Offline-Snapshots liegen als geprüfte, komprimierte Archive bei
// der VM. Die ISO gehört nicht dazu. Ein VM-Backup enthält keine Snapshots.
type Snapshot struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Created time.Time `json:"createdAt"`
	Size    int64     `json:"sizeBytes"`
	Disk    int       `json:"diskGiB"`
}

func snapshotFile(id string) string { return "snapshot-" + id + ".tar.gz" }

func snapshotID(name string) string {
	id := strings.TrimSuffix(strings.TrimPrefix(name, "snapshot-"), ".tar.gz")
	if !vmID.MatchString(id) || name != snapshotFile(id) {
		return ""
	}
	return id
}

func (s *Service) openSnapshot(v VM, id string) (*os.File, *archive, error) {
	if !vmID.MatchString(id) {
		return nil, nil, svc.Bad("vm_snapshot", "Ungültige Snapshot-Kennung.")
	}
	f, err := os.OpenFile(filepath.Join(s.dir, v.ID, snapshotFile(id)), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, svc.NotFound("vm_snapshot", "Dieser Snapshot existiert nicht mehr.")
	}
	if err != nil {
		return nil, nil, err
	}
	ar, err := openArchive(f)
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if ar.ID != v.ID || ar.Config.Template != v.Template || ar.Config.ISO != "" {
		f.Close()
		return nil, nil, svc.Bad("vm_snapshot", "Dieser Snapshot passt nicht zur VM.")
	}
	return f, ar, nil
}

func (s *Service) snapshot(v VM, id string) (Snapshot, error) {
	f, ar, err := s.openSnapshot(v, id)
	if err != nil {
		// Ein defekter Kopf darf weder andere Snapshots blockieren noch
		// das gezielte Löschen der beschädigten Datei verhindern.
		if vmID.MatchString(id) {
			fi, statErr := os.Lstat(filepath.Join(s.dir, v.ID, snapshotFile(id)))
			if statErr == nil && fi.Mode().IsRegular() {
				return Snapshot{ID: id, Name: "Beschädigter Snapshot " + id, Created: fi.ModTime().UTC(), Size: fi.Size()}, nil
			}
		}
		return Snapshot{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{ID: id, Name: ar.Config.Name, Created: ar.Created, Size: fi.Size(), Disk: ar.Config.Disk}, nil
}

func (s *Service) Snapshots(id string) ([]Snapshot, error) {
	if h := s.probe(); !h.Available {
		return nil, svc.Unavailable("vm_unavailable", h.Reason, nil)
	}
	v, err := s.load(id)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(s.dir, id))
	if err != nil {
		return nil, err
	}
	list := []Snapshot{}
	for _, d := range entries {
		sid := snapshotID(d.Name())
		if sid == "" {
			continue
		}
		snap, err := s.snapshot(v, sid)
		if err != nil {
			return nil, err
		}
		list = append(list, snap)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Created.After(list[j].Created) })
	return list, nil
}

func (s *Service) unchanged(ctx context.Context, v VM) error {
	now, err := s.current(ctx, v.ID)
	if err != nil {
		return err
	}
	if off(now) != nil || now.Config != v.Config || now.invocation != v.invocation {
		return svc.Conflict("vm_changed", "Die VM wurde zwischenzeitlich verändert. Der Vorgang wurde verworfen.")
	}
	return ctx.Err()
}

func (s *Service) CreateSnapshot(ctx context.Context, a plans.Actor, id, name string) (Snapshot, error) {
	if !validName.MatchString(name) || strings.TrimSpace(name) != name {
		return Snapshot{}, svc.Bad("vm_name", "Wähle einen Snapshot-Namen mit bis zu 40 Zeichen.")
	}
	if !s.create.TryLock() {
		return Snapshot{}, busy()
	}
	defer s.create.Unlock()
	v, err := s.beginBackup(ctx, id)
	if err != nil {
		return Snapshot{}, err
	}
	defer s.endSaving()
	list, err := s.Snapshots(id)
	if err != nil {
		return Snapshot{}, err
	}
	for _, item := range list {
		if strings.EqualFold(name, item.Name) {
			return Snapshot{}, svc.Conflict("vm_exists", "Ein Snapshot mit diesem Namen existiert schon.")
		}
	}
	root, free, err := s.storage(v.Storage, s.probe().Free, false)
	if err != nil {
		return Snapshot{}, err
	}
	if free < reserve+64<<20 {
		return Snapshot{}, noRoom()
	}
	sid := randomID(8)
	var out Snapshot
	err = s.audit(ctx, a, v, "snapshot-create", sid, func() error {
		stage, err := os.MkdirTemp(root, ".create-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		live := filepath.Join(s.dir, id)
		source := v
		source.Name, source.ISO = name, ""
		file, err := writeBackup(ctx, stage, live, source, reserve+64<<20, nil, backupcrypt.Plan{}, func() error { return s.unchanged(ctx, v) })
		if err != nil {
			return err
		}
		if err := s.unchanged(ctx, v); err != nil {
			return err
		}
		if err := unix.Renameat2(unix.AT_FDCWD, filepath.Join(stage, file.File), unix.AT_FDCWD, filepath.Join(live, snapshotFile(sid)), unix.RENAME_NOREPLACE); err != nil {
			return err
		}
		s.mu.Lock()
		s.invalidate(id)
		s.mu.Unlock()
		if err := syncDir(live); err != nil {
			return err
		}
		out, err = s.snapshot(v, sid)
		return err
	})
	return out, backupErr(err, "Der Snapshot konnte nicht erstellt werden.")
}

func (s *Service) changeSnapshot(ctx context.Context, a plans.Actor, id string, r Request) error {
	if !s.create.TryLock() {
		return busy()
	}
	defer s.create.Unlock()
	v, err := s.beginBackup(ctx, id)
	if err != nil {
		return err
	}
	defer s.endSaving()
	s.mu.Lock()
	err = s.confirm(a, v, r)
	if err == nil {
		s.invalidate(id)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.audit(ctx, a, v, r.Action, r.SnapshotID, func() error {
		if r.Action == "snapshot-delete" {
			if !vmID.MatchString(r.SnapshotID) {
				return svc.Bad("vm_snapshot", "Ungültige Snapshot-Kennung.")
			}
			dir := filepath.Join(s.dir, id)
			if err := os.Remove(filepath.Join(dir, snapshotFile(r.SnapshotID))); err != nil {
				return err
			}
			return syncDir(dir)
		}
		f, ar, err := s.openSnapshot(v, r.SnapshotID)
		if err != nil {
			return err
		}
		defer f.Close()
		restored := v
		restored.CPUs, restored.Memory, restored.Disk = ar.Config.CPUs, ar.Config.Memory, ar.Config.Disk
		h := s.probe()
		if err := restored.Config.validate(h); err != nil {
			return err
		}
		need := uint64(reserve)
		for _, file := range ar.Files {
			need += uint64(file.Size)
		}
		_, free, err := s.storage(v.Storage, h.Free, false)
		if err != nil {
			return err
		}
		if free < need {
			return noRoom()
		}
		return backupErr(s.restoreGuest(ctx, ar, restored, &v), "Der Snapshot konnte nicht wiederhergestellt werden.")
	})
}

// Ausschließlich unveränderliche Dateien verlinken. Die bisherige VM
// bleibt bis zum atomaren Tausch vollständig und startfähig.
func (s *Service) keepMedia(v VM, stage string) error {
	live := filepath.Join(s.dir, v.ID)
	entries, err := os.ReadDir(live)
	if err != nil {
		return err
	}
	for _, d := range entries {
		if snapshotID(d.Name()) == "" {
			continue
		}
		if !d.Type().IsRegular() {
			return errors.New("ungültige Snapshot-Datei")
		}
		if err := os.Link(filepath.Join(live, d.Name()), filepath.Join(stage, d.Name())); err != nil {
			return err
		}
	}
	if v.ISO != "" {
		return os.Link(filepath.Join(live, "boot.iso"), filepath.Join(stage, "boot.iso"))
	}
	return nil
}
