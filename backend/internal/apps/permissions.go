package apps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/dirperm"
	"oraos/internal/plans"
	"oraos/internal/safeopen"
	"oraos/internal/store"
	"oraos/internal/svc"
)

type PermissionFolder struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	UID  uint32 `json:"uid"`
}

const (
	permissionOp   = "permissions"
	JobPermissions = "app." + permissionOp
)

type PermissionInput struct {
	SetPermissions       []string `json:"setPermissions"`
	RecursivePermissions []string `json:"recursivePermissions,omitempty"`
}

// Eingaben und Ergebnis gehören zu einem einzigen Auftrag. Im Job werden
// nur Anzahlen gespeichert, keine Dateinamen oder Berechtigungslisten.
type permissionPlan struct {
	PermissionInput
	// Automatik und Nachholen im Editor prüfen die UID der Dienste.
	// Ältere Clients können weiterhin explizite Installations-IDs senden.
	automatic, saved              bool
	changed, skipped, unavailable int
}

func installPermissions(auto bool, ids, recursive []string) (permissionPlan, error) {
	in := PermissionInput{SetPermissions: ids, RecursivePermissions: recursive}
	if !in.valid() || (auto && len(recursive) > 0) {
		return permissionPlan{}, svc.Bad("invalid_permissions", "Bitte die Ordnerberechtigungen erneut prüfen.")
	}
	if auto {
		in.RecursivePermissions = ids
	}
	return permissionPlan{PermissionInput: in, automatic: auto}, nil
}

func (p *permissionPlan) result(id string) any {
	if len(p.SetPermissions) == 0 {
		return nil
	}
	return map[string]any{"appId": id, "permissionsChanged": p.changed, "permissionsSkipped": p.skipped, "permissionsUnavailable": p.unavailable}
}

type AppPermissionOptions struct {
	PermissionFolders []PermissionFolder `json:"permissionFolders"`
}

func (in PermissionInput) valid() bool {
	if !validPermissionIDs(in.SetPermissions) || !validPermissionIDs(in.RecursivePermissions) {
		return false
	}
	for _, id := range in.RecursivePermissions {
		if !slices.Contains(in.SetPermissions, id) {
			return false
		}
	}
	return true
}

// Für bestehende Apps nur die gespeicherten Bind-Mounts auflösen.
// Keine Änderungen an der Konfiguration oder am Zustand der Container.
func (s *Service) PermissionOptions(ctx context.Context, a plans.Actor, id string) (AppPermissionOptions, error) {
	out := AppPermissionOptions{PermissionFolders: []PermissionFolder{}}
	if _, err := s.editable(ctx, a, id); err != nil {
		return out, err
	}
	cfg, err := s.composeConfig(ctx, id)
	if err != nil {
		return out, userErr(err)
	}
	mounts := s.permissionBinds(ctx, cfg)
	for _, folder := range s.permissionOptions(ctx, id, mounts.writable) {
		if mounts.matches(folder) {
			out.PermissionFolders = append(out.PermissionFolders, folder)
		}
	}
	return out, nil
}

func (s *Service) SetPermissions(ctx context.Context, a plans.Actor, id string, in PermissionInput) (store.Job, error) {
	app, err := s.editable(ctx, a, id)
	if err != nil {
		return store.Job{}, err
	}
	if len(in.SetPermissions) == 0 || !in.valid() {
		return store.Job{}, svc.Bad("invalid_permissions", "Bitte die Ordnerberechtigungen erneut prüfen.")
	}
	if err := s.acquireChange(ctx, app, permissionOp); err != nil {
		return store.Job{}, err
	}
	s.audit(ctx, a, JobPermissions, "started", map[string]any{"id": id, "permissionFolders": len(in.SetPermissions), "recursiveFolders": len(in.RecursivePermissions)})
	return s.startJob(ctx, a, JobPermissions, id, func(ctx context.Context, progress progressFn) (any, error) {
		progress(0.1, "Gespeicherte Einbindungen werden geprüft …")
		cfg, err := s.composeConfig(ctx, id)
		if err != nil {
			return nil, err
		}
		progress(0.3, "Ordnerberechtigungen werden gesetzt …")
		plan := permissionPlan{PermissionInput: in, saved: true}
		err = s.withFolderAccess(ctx, id, cfg, &plan, permissionProgress(progress, 0.3), ctx.Err)
		return plan.result(id), err
	}, "Ordnerberechtigungen konnten nicht gesetzt werden.")
}

// Große Medienordner haben keine bekannte Gesamtzahl. Nur gelegentlich
// einen Zähler veröffentlichen, ohne den Baum vorab zu durchlaufen.
func permissionProgress(progress progressFn, phase float64) func(int) {
	last := time.Now()
	return func(n int) {
		if time.Since(last) >= time.Second {
			progress(phase, fmt.Sprintf("Berechtigungen werden gesetzt … %d Einträge geprüft", n))
			last = time.Now()
		}
	}
}

const maxGrantFolders = 64

func validPermissionIDs(ids []string) bool {
	if len(ids) > maxGrantFolders {
		return false
	}
	for i, id := range ids {
		if len(id) != sha256.Size*2 || strings.ToLower(id) != id || slices.Contains(ids[:i], id) {
			return false
		}
		if _, err := hex.DecodeString(id); err != nil {
			return false
		}
	}
	return true
}

// Die Rechtevergabe verwendet ausschließlich aufgelöste Bind-Mounts aus
// dem geprüften Projekt. Die Anfrage kann weder Pfade noch UIDs vorgeben.
type permissionMounts struct {
	writable, readOnly []string
	binds              []customBind
}

func (s *Service) permissionBinds(ctx context.Context, cfg []byte) permissionMounts {
	pol := Policy{Shared: s.sharedRoots(ctx), Deny: s.denyDirs(ctx)}
	m := permissionMounts{binds: resolvedBinds(cfg)}
	for _, b := range m.binds {
		if b.readOnly {
			m.readOnly = append(m.readOnly, b.source)
		} else if b.dataFolder(pol) {
			m.writable = append(m.writable, b.source)
		}
	}
	return m
}

// Maßgeblich ist die Benutzer-ID des Dienstes aus der aufgelösten
// Konfiguration. Bei gemischter Nutzung keine Rechte in andere
// Einbindungen hinein vergeben, auch nicht über einen Elternordner.
func (m permissionMounts) matches(folder PermissionFolder) bool {
	uid := strconv.FormatUint(uint64(folder.UID), 10)
	found := false
	for _, b := range m.binds {
		if b.readOnly || b.conflict || b.uid != uid {
			if Overlaps(folder.Path, []string{b.source}) {
				return false
			}
		} else if b.source == folder.Path {
			found = true
		}
	}
	return found
}

// Die ID ist ein Abgleich mit der Vorschau, keine Autorisierung.
// Mit der Erstellzeit auch die Wiederverwendung einer Inode erkennen.
func permissionID(app, source string, f *os.File, uid uint32) (string, error) {
	fd := int(f.Fd())
	mount, err := safeopen.MountID(fd)
	if err != nil {
		return "", err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return "", unix.ENOTDIR
	}
	sec, nsec := int64(st.Ctim.Sec), int64(st.Ctim.Nsec)
	var sx unix.Statx_t
	if unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &sx) == nil && sx.Mask&unix.STATX_BTIME != 0 {
		sec, nsec = sx.Btime.Sec, int64(sx.Btime.Nsec)
	}
	key := fmt.Sprintf("%q %q %q %d %d %d %d %d %d %d %d %d", app, source, f.Name(), uid, mount, st.Dev, st.Ino, sec, nsec, st.Uid, st.Gid, st.Mode)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key))), nil
}

type folderGrant struct {
	PermissionFolder
	file *os.File
}

// Für die Vorschau sofort schließen. Beim Installieren ausschließlich die
// ausgewählten Verzeichnisse bis zum Ende des Startversuchs offen halten.
func (s *Service) permissionFolders(ctx context.Context, app string, paths, selected []string) []folderGrant {
	if len(paths) == 0 || s.PermissionRoots == nil || s.ShareIDs == nil {
		return nil
	}
	u, _ := s.ShareIDs()
	uid, err := strconv.ParseUint(u, 10, 32)
	if err != nil || uid == 0 || uid == uint64(^uint32(0)) {
		return nil
	}
	open := s.PermissionRoots(ctx)
	var out []folderGrant
	slices.Sort(paths)
	for _, p := range slices.Compact(paths) {
		if ctx.Err() != nil || len(out) >= maxGrantFolders {
			break
		}
		f, source, err := open(p)
		if err != nil {
			continue
		}
		id, err := permissionID(app, source, f, uint32(uid))
		if err != nil || f.Name() != p || len(selected) > 0 && !slices.Contains(selected, id) {
			f.Close()
			continue
		}
		if len(selected) == 0 {
			f.Close()
			f = nil
		}
		out = append(out, folderGrant{PermissionFolder{id, p, uint32(uid)}, f})
	}
	return out
}

func (s *Service) permissionOptions(ctx context.Context, app string, paths []string) []PermissionFolder {
	var out []PermissionFolder
	for _, g := range s.permissionFolders(ctx, app, paths, nil) {
		out = append(out, g.PermissionFolder)
	}
	return out
}

var errPermissionSelection = errors.New("Ordnerberechtigungen erneut prüfen")

// Keine automatische Wiederholung bei Updates. Auch zwei verschiedene
// Apps dürfen sich nicht gegenseitig die Änderung zurücksetzen.
func (s *Service) withFolderAccess(ctx context.Context, app string, cfg []byte, in *permissionPlan, progress func(int), start func() error) (err error) {
	s.permissionMu.Lock()
	defer s.permissionMu.Unlock()
	selected := in.SetPermissions
	if len(selected) == 0 || !in.valid() {
		return errPermissionSelection
	}
	mounts := s.permissionBinds(ctx, cfg)
	grants := s.permissionFolders(ctx, app, mounts.writable, selected)
	for _, g := range grants {
		defer g.file.Close()
	}
	if len(grants) != len(selected) {
		return &appStepError{errPermissionSelection, "Die Ordnerauswahl ist nicht mehr gültig. Bitte die Ordner erneut prüfen.", "The folder selection has changed. Check the folders again."}
	}
	for _, g := range grants {
		if !in.automatic && !in.saved && slices.Contains(in.RecursivePermissions, g.ID) && Overlaps(g.Path, mounts.readOnly) {
			return &appStepError{errPermissionSelection, "Die Auswahl überschneidet sich mit einer schreibgeschützten Einbindung. Bitte den Ordner ohne Unterordner wählen.", "This selection overlaps a read-only mount. Select the folder without its contents."}
		}
	}
	var changes dirperm.Batch
	defer func() {
		if err != nil {
			if e := changes.Undo(); e != nil {
				s.log().Error("Ordnerberechtigung konnte nicht zurückgesetzt werden", "app", app, "err", e)
				err = &appStepError{err, "Ordnerberechtigungen konnten nicht vollständig zurückgesetzt werden. Bitte prüfen.", "Could not fully restore folder permissions. Please review them."}
			}
		}
	}()
	for _, g := range grants {
		if (in.automatic || in.saved) && !mounts.matches(g.PermissionFolder) {
			in.skipped++
			continue
		}
		var e error
		if in.automatic {
			var unavailable bool
			unavailable, e = changes.GrantAutomatic(ctx, g.file, g.UID, progress)
			if unavailable {
				in.unavailable++
			}
		} else {
			e = changes.Grant(ctx, g.file, g.UID, slices.Contains(in.RecursivePermissions, g.ID), progress)
		}
		if errors.Is(e, dirperm.ErrLimit) {
			return &appStepError{errors.Join(errPermissionSelection, e), "Der Ordner ist zu groß oder zu tief verschachtelt. Bitte kleinere Unterordner separat einbinden.", "The folder is too large or deeply nested. Mount smaller folders separately."}
		}
		if errors.Is(e, dirperm.ErrMasked) {
			return &appStepError{errors.Join(errPermissionSelection, e), "Die vorhandene ACL beschränkt andere Konten. Bitte die Ordnerrechte manuell prüfen.", "The current ACL restricts other accounts. Review folder permissions manually."}
		}
		if e != nil {
			return &appStepError{errors.Join(errPermissionSelection, e), "Berechtigung konnte nicht gesetzt werden. Bitte Schreibschutz und POSIX-ACLs des Speichers prüfen.", "Could not grant access. Check write protection and POSIX ACL support."}
		}
	}
	changed, skipped := changes.Counts()
	in.changed, in.skipped = changed, in.skipped+skipped
	if err := ctx.Err(); err != nil {
		return errors.Join(errPermissionSelection, err)
	}
	return start()
}
