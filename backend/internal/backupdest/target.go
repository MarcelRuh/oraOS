// Package backupdest macht bereits eingehängte externe Speicher für die
// App- und VM-Sicherung verfügbar. Zugangsdaten bleiben beim Host.
package backupdest

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
	"oraos/internal/safeopen"
	"oraos/internal/svc"
)

const prefix = "@backup:"
const folder = "oraos-backups"

type Target struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	mountID uint64
}

// MountID prefers the unique ID because Linux can recycle ordinary mount
// IDs immediately. Callers also record observed disconnects on older kernels.
func (t Target) MountID() (uint64, error) {
	d, err := t.OpenSyncDisk()
	if err != nil {
		return 0, err
	}
	defer d.Close()
	var st unix.Statx_t
	if err := unix.Statx(int(d.Fd()), "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID_UNIQUE, &st); err == nil && st.Mask&unix.STATX_MNT_ID_UNIQUE != 0 {
		return st.Mnt_id, nil
	}
	return t.mountID, nil
}

func External(sel string) bool { return strings.HasPrefix(sel, prefix) }

// Keine flüchtigen Gerätenamen wie /dev/sdb1 als Kennung verwenden.
func diskIDs() map[string]string {
	ids := map[string]string{}
	paths, _ := filepath.Glob("/dev/disk/by-uuid/*")
	for _, name := range paths {
		var st unix.Stat_t
		if unix.Stat(name, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFBLK {
			ids[fmt.Sprintf("%d:%d", unix.Major(st.Rdev), unix.Minor(st.Rdev))] = filepath.Base(name)
			if dev, err := filepath.EvalSymlinks(name); err == nil {
				ids[dev] = filepath.Base(name)
			}
		}
	}
	return ids
}

var unescape = strings.NewReplacer("\\"+"040", " ", "\\"+"011", "\t", "\\"+"012", "\n", "\\"+"134", "\\")

// mountinfo maskiert Leerzeichen und Backslashes. Nur Wurzeln von
// Dateisystemen zulassen, keine Bind-Mounts von Unterverzeichnissen.
func parse(raw string, disks map[string]string) []Target {
	out := []Target{}
	mounts := strings.Split(raw, "\n")
	system := map[string]bool{}
	for _, line := range mounts {
		f := strings.Fields(line)
		if len(f) > 4 && (f[4] == "/" || f[4] == "/DATA" || f[4] == "/var" || f[4] == "/var/lib/oraos") {
			system[f[2]] = true
			if _, right, ok := strings.Cut(line, " - "); ok {
				if parts := strings.Fields(right); len(parts) > 1 && strings.HasPrefix(parts[1], "/dev/") {
					system[parts[1]] = true
				}
			}
		}
	}
	for _, line := range mounts {
		left, right, ok := strings.Cut(line, " - ")
		f, r := strings.Fields(left), strings.Fields(right)
		if !ok || len(f) < 6 || len(r) < 3 || f[3] != "/" || system[f[2]] || system[r[1]] {
			continue
		}
		path := unescape.Replace(f[4])
		if filepath.Clean(path) != path || strings.ContainsAny(path, "\t\n\r") || !(strings.HasPrefix(path, "/mnt/") || strings.HasPrefix(path, "/media/")) {
			continue
		}
		n, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil || n == 0 {
			continue
		}
		kind, source := "", r[1]
		switch r[0] {
		case "nfs", "nfs4", "smb3", "cifs":
			kind = "nas"
		case "fuse.rclone", "fuse.davfs", "davfs", "davfs2", "fuse.davfs2", "fuse.s3fs", "fuse.gcsfuse":
			if strings.HasPrefix(r[0], "fuse.") && !strings.Contains(","+r[2]+",", ",user_id=0,") {
				continue
			}
			kind = "cloud"
		case "ext4", "ext3", "exfat", "vfat", "btrfs", "xfs", "ntfs3", "ntfs", "fuseblk":
			source = disks[f[2]]
			// Btrfs und FUSE können anonyme Gerätenummern melden.
			if source == "" && (r[0] == "btrfs" || r[0] == "fuseblk") {
				source = disks[unescape.Replace(r[1])]
			}
			if source == "" {
				continue
			}
			kind = "disk"
		default:
			continue
		}
		// Keine Quellen (Server, Benutzer, Remote-Namen) an den Browser senden.
		sum := sha256.Sum256([]byte(path + "\x00" + r[0] + "\x00" + source))
		out = append(out, Target{ID: fmt.Sprintf("%s%x", prefix, sum[:16]), Name: path, Kind: kind, mountID: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func List() ([]Target, error) {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, svc.Internal("Die externen Sicherungsziele konnten nicht ermittelt werden.", err)
	}
	return parse(string(raw), diskIDs()), nil
}

func unavailable() error {
	return svc.Conflict("target_offline", "Das externe Sicherungsziel ist nicht verfügbar. Bitte den richtigen Speicher wieder einhängen.")
}

// Open löst die Kennung bei jedem Zugriff neu auf, auch nach Wartezeiten
// in einem Auftrag. Ein ausgehängtes Ziel hat keinen lokalen Ersatz.
func Open(sel string, create bool) (*os.Root, error) {
	if !External(sel) {
		return os.OpenRoot(sel)
	}
	targets, err := List()
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if t.ID == sel {
			return t.open(create)
		}
	}
	return nil, unavailable()
}

// Check behält die Kennung für spätere Aufrufe bei. Beim Anzeigen oder
// Speichern des Zeitplans darf der Unterordner noch fehlen.
func Check(sel string, create bool) (string, error) {
	r, err := Open(sel, create)
	if err == nil {
		r.Close()
	} else if create || !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return sel, nil
}

// OpenSyncDisk returns a pinned mount directory. Sync never opens the
// backup archive directory or falls back to the underlying host directory.
func (t Target) OpenSyncDisk() (*os.File, error) {
	if t.Kind != "disk" || t.mountID == 0 {
		return nil, unavailable()
	}
	return t.openMount()
}

func (t Target) openMount() (*os.File, error) {
	// Den Einhängepunkt am offenen Deskriptor prüfen und auch beim Anlegen
	// nie erneut über einen absoluten Pfad darauf zugreifen.
	fd, err := safeopen.Open(unix.AT_FDCWD, t.Name, &unix.OpenHow{Flags: unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_PATH, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, unavailable()
	}

	var st unix.Statx_t
	if unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &st) != nil || st.Mnt_id != t.mountID {
		unix.Close(fd)
		return nil, unavailable()
	}

	return os.NewFile(uintptr(fd), t.Name), nil
}

func (t Target) open(create bool) (*os.Root, error) {

	mount, err := t.openMount()
	if err != nil {
		return nil, err
	}
	defer mount.Close()
	fd := int(mount.Fd())
	if create {
		if err := unix.Mkdirat(fd, folder, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, svc.Conflict("target_read_only", "Der Sicherungsordner lässt sich auf dem externen Ziel nicht anlegen. Bitte Schreibrechte und Speicherplatz prüfen.")
		}
	}
	sub, err := safeopen.Open(fd, folder, &unix.OpenHow{Flags: unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_PATH, Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if errors.Is(err, unix.ENOENT) && !create {
		return nil, os.ErrNotExist
	}
	if err != nil {
		return nil, unavailable()
	}
	defer unix.Close(sub)
	return os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", sub))
}
