package shares

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"golang.org/x/sys/unix"

	"oraos/internal/store"
	"oraos/internal/svc"
)

// Samba läuft als oraos-share und kann z. B. das übergeordnete RAID-Verzeichnis
// (root, 0700) nicht durchqueren. Nur den geöffneten Ordner einhängen. So
// gelangen auch keine vom Benutzer gewählten Pfadzeichen in die smb.conf.
const folderBase = "/run/oraos-smb"

func shareKey(sh store.Share) string {
	if sh.FolderPath != "" {
		return "@folder-" + strconv.FormatInt(sh.ID, 10)
	}
	return sh.Dataset
}

func (s *Service) folderPath(sh store.Share) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.folderPaths[sh.ID] == sh.FolderPath {
		return sh.FolderPath
	}
	return ""
}

func (s *Service) prepareFolder(ctx context.Context, sh *store.Share) error {
	dir, source, err := s.Folders(ctx)(sh.FolderPath)
	if err != nil {
		return err
	}
	defer dir.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &st); err != nil {
		return svc.Internal("", err)
	}
	sh.FolderSource, sh.FolderInode = source, int64(st.Ino)
	if s.Prepare != nil {
		err = s.Prepare(dir.Name())
	} else {
		err = prepareDirAt(int(dir.Fd()), ".")
	}
	if err != nil {
		return svc.Failed("Die Ordnerrechte für das Netzlaufwerk konnten nicht gesetzt werden.", err)
	}
	return nil
}

// Nie einen alten, aus der Konfiguration gelesenen Mount übernehmen. Auch
// nach einem Neustart müssen Speicher, Pfad und Ordner noch übereinstimmen.
func (s *Service) resolveFolders(ctx context.Context, all []store.Share, mounts map[string]string) map[int64]string {
	out := map[int64]string{}
	var open func(string) (*os.File, string, error)
	for _, sh := range all {
		if sh.FolderPath == "" {
			continue
		}
		key := shareKey(sh)
		delete(mounts, key)
		if s.Folders == nil || sh.Dataset != "" {
			continue
		}
		if open == nil {
			open = s.Folders(ctx)
		}
		dir, source, err := open(sh.FolderPath)
		if err != nil {
			s.warn("Netzlaufwerk ohne verfügbaren Ordner", "share", sh.Name, "err", err)
			continue
		}
		mount, err := folderMount(folderBase, sh, dir, source, s.Dev)
		dir.Close()
		if err != nil {
			s.warn("Unterordner nicht eingebunden", "share", sh.Name, "err", err)
			continue
		}
		mounts[key] = mount
		out[sh.ID] = sh.FolderPath
	}
	return out
}

func checkFolderBase(base string) error {
	var stat unix.Stat_t
	if err := unix.Lstat(base, &stat); err != nil {
		return err
	}
	if stat.Mode != unix.S_IFDIR|0711 || stat.Uid != 0 {
		return fmt.Errorf("unsicherer Mount-Ordner %s", base)
	}
	return nil
}

func folderMount(base string, sh store.Share, dir *os.File, source string, simulate bool) (string, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &st); err != nil {
		return "", err
	}
	if source == "" || sh.FolderSource != source || sh.FolderInode != int64(st.Ino) || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return "", errors.New("Ordner oder Laufwerk wurde ersetzt")
	}
	// Anderes Ziel -> anderer Samba-Pfad, damit shrunk alte Sitzungen trennt.
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d:%d", source, sh.FolderPath, st.Dev, st.Ino)))
	target := filepath.Join(base, fmt.Sprintf("folder-%x", digest))
	if simulate {
		return target, nil
	}
	if err := os.Mkdir(base, 0711); err == nil {
		if err := os.Chmod(base, 0711); err != nil {
			return "", err
		}
	} else if !os.IsExist(err) {
		return "", err
	}
	if err := checkFolderBase(base); err != nil {
		return "", err
	}
	if err := os.Mkdir(target, 0700); os.IsExist(err) {
		existing, err := os.Lstat(target)
		if err != nil {
			return "", err
		}
		want, err := dir.Stat()
		if err != nil {
			return "", err
		}
		if os.SameFile(existing, want) {
			return target, nil
		}
		// Ein unterbrochener Start kann einen leeren Mountpunkt hinterlassen.
		if !existing.IsDir() || existing.Mode().Perm() != 0700 {
			return "", errors.New("unerwarteter Mountpunkt")
		}
		if err := unix.Rmdir(target); err != nil {
			return "", err
		}
		if err := os.Mkdir(target, 0700); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	// Nicht rekursiv, keine fremden Submounts oder zukünftigen Einhängungen.
	tree, err := unix.OpenTree(int(dir.Fd()), "", unix.AT_EMPTY_PATH|unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC)
	if err == nil {
		defer unix.Close(tree)
		err = unix.MountSetattr(tree, "", unix.AT_EMPTY_PATH, &unix.MountAttr{Propagation: unix.MS_PRIVATE})
		if err == nil {
			err = unix.MoveMount(tree, "", unix.AT_FDCWD, target, unix.MOVE_MOUNT_F_EMPTY_PATH)
		}
	}
	if err != nil {
		_ = unix.Rmdir(target)
		return "", err
	}
	return target, nil
}

var folderAlias = regexp.MustCompile("^folder-[0-9a-f]{64}$")

// Ausschließlich eigene Einhängungen lösen, nie den Ordnerinhalt löschen.
func cleanFolderMounts(base string, conf []byte) error {
	if err := checkFolderBase(base); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, sh := range parseConf(conf) {
		keep[sh.path] = true
	}
	var result error
	for _, entry := range entries {
		p := filepath.Join(base, entry.Name())
		if !entry.IsDir() || !folderAlias.MatchString(entry.Name()) || keep[p] {
			continue
		}
		if err := unix.Unmount(p, unix.MNT_DETACH|unix.UMOUNT_NOFOLLOW); err != nil && !errors.Is(err, unix.EINVAL) {
			result = errors.Join(result, err)
			continue
		}
		result = errors.Join(result, unix.Rmdir(p))
	}
	return result
}
