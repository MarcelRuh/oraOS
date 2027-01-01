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

	"golang.org/x/sys/unix"
	"oraos/internal/dirperm"
	"oraos/internal/safeopen"
)

type PermissionFolder struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	UID  uint32 `json:"uid"`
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

// Die Installation verwendet ausschließlich aufgelöste Bind-Mounts aus
// dem geprüften Projekt. Die Anfrage kann weder Pfade noch UIDs vorgeben.
func (s *Service) writableBinds(ctx context.Context, cfg []byte) []string {
	pol := Policy{Shared: s.sharedRoots(ctx), Deny: s.denyDirs(ctx)}
	var paths []string
	for _, b := range customBinds(cfg, pol) {
		if !b.readOnly {
			paths = append(paths, b.source)
		}
	}
	return paths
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
func (s *Service) withFolderAccess(ctx context.Context, app string, cfg []byte, selected []string, start func() error) (err error) {
	s.permissionMu.Lock()
	defer s.permissionMu.Unlock()
	if len(selected) == 0 || !validPermissionIDs(selected) {
		return errPermissionSelection
	}
	grants := s.permissionFolders(ctx, app, s.writableBinds(ctx, cfg), selected)
	for _, g := range grants {
		defer g.file.Close()
	}
	if len(grants) != len(selected) {
		return &appStepError{errPermissionSelection, "Die Ordnerauswahl ist nicht mehr gültig. Bitte vor der Installation erneut prüfen.", "The folder selection has changed. Check the folders again before installing."}
	}
	var undo []func() error
	defer func() {
		if err == nil {
			return
		}
		for i := len(undo) - 1; i >= 0; i-- {
			if e := undo[i](); e != nil {
				s.log().Error("Ordnerberechtigung konnte nicht zurückgesetzt werden", "app", app, "err", e)
				err = &appStepError{err, "Ordnerberechtigungen konnten nicht vollständig zurückgesetzt werden. Bitte prüfen.", "Could not fully restore folder permissions. Please review them."}
			}
		}
	}()
	for _, g := range grants {
		if err := ctx.Err(); err != nil {
			return err
		}
		restore, e := dirperm.GrantAccess(g.file, g.UID)
		if errors.Is(e, dirperm.ErrMasked) {
			return &appStepError{errors.Join(errPermissionSelection, e), "Die vorhandene ACL beschränkt andere Konten. Bitte die Ordnerrechte manuell prüfen.", "The current ACL restricts other accounts. Review folder permissions manually."}
		}
		if e != nil {
			return &appStepError{errors.Join(errPermissionSelection, e), "Berechtigung konnte nicht gesetzt werden. Bitte Schreibschutz und POSIX-ACLs des Speichers prüfen.", "Could not grant access. Check write protection and POSIX ACL support."}
		}
		undo = append(undo, restore)
	}
	return start()
}
