package files

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"

	"golang.org/x/sys/unix"
	"oraos/internal/safeopen"
)

type CopyOptions struct {
	OnConflict   string `json:"onConflict,omitempty"`
	ReplaceToken string `json:"replaceToken,omitempty"`
}

type CopyResult struct {
	Path     string        `json:"path,omitempty"`
	Conflict *CopyConflict `json:"conflict,omitempty"`
}

type CopyConflict struct {
	Kind         string `json:"kind"`
	ReplaceToken string `json:"replaceToken,omitempty"`
}

func entryKind(st unix.Stat_t) string {
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		return KindDir
	case unix.S_IFREG:
		return KindFile
	default:
		return KindOther
	}
}

// conflict prüft ohne Schreibzugriff. Das Token bezeichnet eine konkrete
// Kollision. Es ersetzt weder die Rechteprüfung noch die Schutzregeln.
func (x *fileCopy) conflict(ctx context.Context, src, dst *target) (*CopyConflict, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fd := int(dst.dir.Fd())
	err := unix.Fstatat(fd, dst.name, &dst.st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c := &CopyConflict{Kind: entryKind(dst.st)}
	if c.Kind == KindOther || c.Kind != entryKind(src.st) || within(src.host, dst.host) ||
		dst.st.Dev != dst.parent.Dev || x.s.guard(ctx, dst, false) != nil {
		return c, nil
	}
	if !dst.isDir() {
		if _, ok := containsProtected(dst.host, x.s.protected(ctx, dst.r)); ok {
			return c, nil
		}
	}
	h := sha256.New()
	fmt.Fprintf(h, "%q %q %d %d %d %d %v %v %d\n", src.host, dst.host, src.r.mountID, dst.r.mountID,
		dst.parent.Dev, dst.parent.Ino, ref("", src.st), src.st.Ctim, src.st.Mode)
	if err := conflictTree(ctx, h, src, fd, dst.name, dst.st, 0); err != nil {
		// Ein unlesbares oder eingehängtes Ziel kann man weiterhin behalten.
		return c, ctx.Err()
	}
	c.ReplaceToken = fmt.Sprintf("%x", h.Sum(nil))
	return c, nil
}

// Auch eine geänderte Datei tief im Zielordner soll eine neue Rückfrage
// auslösen. Dazu nur Metadaten lesen, keine Links oder Mounts verfolgen.
func conflictTree(ctx context.Context, h hash.Hash, src *target, parent int, name string, st unix.Stat_t, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth > 128 || reserved(name) || temporaryEntry(name) || name == ".zfs" ||
		(st.Dev == src.st.Dev && st.Ino == src.st.Ino) || (st.Dev == src.parent.Dev && st.Ino == src.parent.Ino) {
		return badCopyDestination()
	}
	fmt.Fprintf(h, "%d %q %v %v %d\n", depth, name, ref("", st), st.Ctim, st.Mode)
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return nil
	}
	fd, err := safeopen.Open(parent, name, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_BENEATH | unix.RESOLVE_NO_XDEV,
	})
	if err != nil {
		return err
	}
	d := os.NewFile(uintptr(fd), name)
	defer d.Close()
	for {
		names, err := d.Readdirnames(128)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		for _, n := range names {
			var child unix.Stat_t
			if err := unix.Fstatat(fd, n, &child, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return err
			}
			if err := conflictTree(ctx, h, src, fd, n, child, depth+1); err != nil {
				return err
			}
		}
	}
}

func (x *fileCopy) replace(ctx context.Context, src, dst *target, stage int, dest string) (*CopyConflict, error) {
	x.s.trashMu.Lock()
	defer x.s.trashMu.Unlock()
	p := path.Join(dest, dst.name)
	bases, err := x.s.trashBases(ctx)
	if err != nil {
		return nil, err
	}
	if _, ok := findBase(bases, p); ok {
		return nil, noTrash()
	}
	b, ok := baseFor(bases, p)
	if !ok || b.r.host != dst.r.host || b.r.mountID != dst.r.mountID {
		return nil, noTrash()
	}

	// Den Zielinhalt erst nach der möglicherweise langsamen Speicherabfrage erneut prüfen.
	c, err := x.conflict(ctx, src, dst)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, fileChanged()
	}
	if c.ReplaceToken != x.opt.ReplaceToken {
		return c, nil
	}

	// Die neue Kopie zuerst in den reservierten Papierkorb-Eintrag legen.
	// EXCHANGE tauscht dann beide Namen atomar. Das Original landet niemals
	// im temporären Verzeichnis, das bei Abbruch aufgeräumt wird.
	return nil, withTrashSlot(dst, b, p, func(idfd int) error {
		dfd, name := int(dst.dir.Fd()), dst.name
		if err := ctx.Err(); err != nil {
			return err
		}
		if dst.r.offlineAt(dst.dir, dest, name) || realDir(dst.dir, "") != filepath.Dir(dst.host) {
			return offlineErr()
		}
		var now unix.Stat_t
		if err := unix.Fstatat(dfd, name, &now, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		if ref("", now) != ref("", dst.st) || now.Ctim != dst.st.Ctim || now.Mode != dst.st.Mode {
			return fileChanged()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := unix.Renameat2(stage, name, idfd, name, unix.RENAME_NOREPLACE); err != nil {
			return err
		}
		if err := unix.Renameat2(idfd, name, dfd, name, unix.RENAME_EXCHANGE); err != nil {
			return errors.Join(err, unix.Renameat2(idfd, name, stage, name, unix.RENAME_NOREPLACE))
		}
		return nil
	})
}
