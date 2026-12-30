package single

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
	"oraos/internal/sysexec"
)

// Disarm the request before copying. A crash even after RENAME_EXCHANGE
// must re-bind the SSD, not start a second copy, until ready is durable.
func (m *Manager) returnToSystem(c Config, copyData func() error) (Config, error) {
	c.ReturnBoot = ""
	c.Error = "Rückumzug unterbrochen. /DATA bleibt auf dem Einzellaufwerk."
	if err := m.save(c); err != nil {
		// Both the old and new state point to the SSD. Do not copy, but
		// keep serving the original even when the system disk is full.
		slog.Error("Rückumzug konnte nicht gestartet werden", "err", err)
		return c, nil
	}
	if err := copyData(); err != nil {
		slog.Error("Rückumzug abgebrochen", "err", err)
		c.Error = "Kopie oder Prüfung fehlgeschlagen. /DATA bleibt auf dem Einzellaufwerk. Speicherplatz und Einhängepunkte prüfen."
		if errors.Is(err, errReturnSpace) || errors.Is(err, unix.ENOSPC) {
			c.Error = errReturnSpace.Error()
		}
		// The interrupted state above is already safe, even on a full disk.
		if saveErr := m.save(c); saveErr != nil {
			slog.Error("Rückumzug nicht protokolliert", "err", saveErr)
		}
		return c, nil
	}
	c.State, c.Returned, c.Error = "ready", true, ""
	return c, m.save(c)
}

var errReturnSpace = errors.New("Zu wenig Platz für die vollständige Kopie auf der Systemplatte. /DATA bleibt auf dem Einzellaufwerk.")

// Run only before apps start. Account for sparse files and hard links like
// rsync -SH. Leave space for the OS, in addition to reserved blocks.
func checkReturnSpace(ctx context.Context, src string, cap Capacity) error {
	reserve := min(cap.Total/20, 1<<30)
	if cap.Available <= reserve {
		return errReturnSpace
	}
	left := cap.Available - reserve
	links := map[uint64]bool{}
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		st := info.Sys().(*syscall.Stat_t)
		if !d.IsDir() && st.Nlink > 1 {
			if links[st.Ino] {
				return nil
			}
			links[st.Ino] = true
		}
		size := uint64(st.Blocks) * 512
		if size > left {
			return errReturnSpace
		}
		left -= size
		return nil
	})
}

func checkReturnDir() error {
	var st unix.Stat_t
	if err := unix.Lstat(sysexec.ReturnDir, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != 0 || st.Mode&0777 != 0700 {
		return errors.New("Ungeschützter Ordner für den Rückumzug.")
	}
	return freeTree(sysexec.ReturnDir)
}

func copyBack(ctx context.Context, c Config, run sysexec.Runner) error {
	const dir, stage = sysexec.ReturnDir, sysexec.ReturnStage
	check := func(context.Context, sysexec.Cmd) error {
		if !c.mounted() || !realDir(private) || !realDir(data) {
			return errors.New("Einzellaufwerk fehlt")
		}
		if err := checkSource(); err != nil {
			return err
		}
		if err := freeTree(private); err != nil {
			return err
		}
		return checkReturnDir()
	}
	if err := ensureDir(dir, 0700); err != nil {
		return err
	}
	if err := check(ctx, sysexec.Cmd{}); err != nil {
		return err
	}
	cap, err := capacity("/")
	if err != nil {
		return err
	}
	if err = checkReturnSpace(ctx, data, cap); err != nil {
		return err
	}
	// A prior exchange leaves the former system tree at stage. Never
	// discard it, including after a power cut at either side of the swap.
	if _, err = os.Lstat(stage); err == nil {
		if !realDir(stage) {
			return errors.New("Unerwartetes Rückumzugsziel.")
		}
		if err = unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, dir+"/retained-"+c.ReturnBoot, unix.RENAME_NOREPLACE); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = os.Mkdir(stage, 0700); err != nil {
		return err
	}
	created, err := os.Lstat(stage)
	if err != nil {
		return err
	}
	guard := func(ctx context.Context, cmd sysexec.Cmd) error {
		if err := check(ctx, cmd); err != nil {
			return err
		}
		info, err := os.Lstat(stage)
		if err != nil || !os.SameFile(info, created) {
			return errors.New("Zielordner geändert")
		}
		return nil
	}
	ctx = sysexec.WithOp(ctx, "data.return", guard)
	if err = copyAndVerify(ctx, run, sysexec.ReturnSystemData); err != nil {
		if guard(ctx, sysexec.Cmd{}) == nil {
			_ = os.RemoveAll(stage)
		}
		return err
	}
	if err = guard(ctx, sysexec.Cmd{}); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	parent, err := os.Open("/")
	if err != nil {
		return err
	}
	defer parent.Close()
	if err = unix.Syncfs(int(d.Fd())); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, system, unix.RENAME_EXCHANGE); err != nil {
		return err
	}
	// stage now holds the original, behind a root-only parent.
	return errors.Join(d.Sync(), parent.Sync())
}
