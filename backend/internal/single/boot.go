package single

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/sysexec"
)

// Reject existing binds as well as different filesystems. In particular,
// rsync -x alone would silently omit nested mounts or follow same-device binds.
func freeTree(p string) error { return checkTree(p, false) }

func checkTree(p string, allowRoot bool) error {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	return checkMounts(p, string(b), allowRoot)
}
func checkMounts(p, info string, allowRoot bool) error {
	for _, line := range strings.Split(strings.TrimSpace(info), "\n") {
		f := strings.Fields(line)
		if len(f) < 6 {
			return errors.New("Einhängepunkte nicht erkennbar.")
		}
		if !allowRoot && f[4] == p || strings.HasPrefix(f[4], p+"/") {
			return fmt.Errorf("Unter %s ist bereits ein Dateisystem eingehängt.", p)
		}
	}
	return nil
}
func checkSource() error {
	if !realDir(system) {
		return errors.New("/DATA fehlt oder ist ein Verweis.")
	}
	return freeTree(system)
}
func emptyMountpoint(p string) error {
	if err := freeTree(p); err != nil {
		return err
	}
	entries, err := os.ReadDir(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !realDir(p) || len(entries) != 0 {
		return errors.New("Der Einhängepunkt des Einzellaufwerks ist belegt.")
	}
	return nil
}
func ensureDir(p string, mode os.FileMode) error {
	if err := os.Mkdir(p, mode); err == nil {
		return os.Chmod(p, mode)
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	if !realDir(p) {
		return fmt.Errorf("%s ist kein Ordner", p)
	}
	return nil
}

func (c Config) mount(wait time.Duration) error {
	if !c.mounted() {
		if err := emptyMountpoint(root); err != nil {
			return err
		}
		if err := ensureDir(root, 0755); err != nil {
			return err
		}
		deadline := time.Now().Add(wait)
		for {
			if _, ok := c.device(); ok {
				break
			}
			if time.Now().After(deadline) {
				return errors.New("Gerätekennung und ext4-UUID nicht gefunden")
			}
			time.Sleep(250 * time.Millisecond)
		}
		if err := unix.Mount(c.ByID, root, "ext4", unix.MS_NOSUID|unix.MS_NODEV, ""); err != nil {
			return err
		}
		if !c.mounted() {
			return errors.New("falsches Laufwerk am Einhängepunkt")
		}
	}
	if err := ensureDir(Files, 0755); err != nil {
		return err
	}
	if err := ensureDir(private, 0700); err != nil {
		return err
	}
	return os.Chmod(private, 0700)
}

// Only the early boot unit runs this path. No migration from a live API call.
func (m *Manager) Boot(ctx context.Context, run sysexec.Runner) error {
	c, err := m.read()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	id, err := bootID()
	if err != nil {
		return err
	}
	if c.State == "pending" && c.Boot == id {
		return nil
	}
	if err = c.mount(30 * time.Second); err != nil {
		slog.Error("Einzellaufwerk nicht verfügbar", "err", err)
		if !c.mounted() {
			if e := mask(root); e != nil {
				return e
			}
		}
		if c.State == "active" {
			return mask(system)
		}
		if c.State == "pending" {
			return m.fail(c, "Einzellaufwerk beim Start nicht verfügbar.")
		}
		return nil
	}
	if c.State == "pending" {
		if err = m.copy(ctx, c, run); err != nil {
			slog.Error("Datenumzug abgebrochen", "err", err)
			return m.fail(c, "Kopieren oder Prüfung fehlgeschlagen. Die Originaldaten bleiben aktiv. Speicherplatz und Einhängepunkte prüfen.")
		}
		// From here on, never copy a stale system directory over newer SSD data.
		c.State, c.Boot, c.Error = "active", "", ""
		if err = m.save(c); err != nil {
			return err
		}
	}
	if c.State != "active" || same(system, data) {
		return nil
	}
	if err = checkSource(); err != nil {
		return err
	}
	if !realDir(data) || !c.mounted() {
		return mask(system)
	}
	if c.ReturnBoot != "" && c.ReturnBoot != id {
		c, err = m.returnToSystem(c, func() error { return copyBack(ctx, c, run) })
		if err != nil || c.Returned {
			return err
		}
		// On failure, serve only the original. Never expose the old system tree.
		if !realDir(data) || !c.mounted() {
			return mask(system)
		}
		if err = checkSource(); err != nil {
			return err
		}
	}
	if err = unix.Mount(data, system, "", unix.MS_BIND, ""); err != nil {
		return err
	}
	if !c.online() {
		return errors.New("Datenordner wurde nicht übernommen")
	}
	return nil
}

func (m *Manager) fail(c Config, msg string) error {
	c.State, c.Error, c.Boot = "failed", msg, ""
	return m.save(c)
}

// A missing active SSD must never reveal the old writable system copy.
// The UI stays available. A failure to install this guard blocks consumers.
func mask(p string) error {
	if err := freeTree(p); err != nil {
		return err
	}
	if err := ensureDir(p, 0755); err != nil {
		return err
	}
	return unix.Mount("oraos-offline", p, "tmpfs", unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "size=4k,mode=000")
}

func (m *Manager) copy(ctx context.Context, c Config, run sysexec.Runner) error {
	const stage = sysexec.SingleStage
	if err := checkSource(); err != nil {
		return err
	}
	if err := freeTree(private); err != nil {
		return err
	}
	// After power loss, only the reserved staging area can be incomplete.
	// A fully renamed copy is never overwritten or deleted.
	if _, err := os.Lstat(data); err == nil {
		if !realDir(data) {
			return errors.New("unerwartetes Umzugsziel")
		}
		if err := unix.Renameat2(unix.AT_FDCWD, data, unix.AT_FDCWD, private+"/retained-"+c.Boot, unix.RENAME_NOREPLACE); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	if err := os.Mkdir(stage, 0700); err != nil {
		return err
	}
	check := func(context.Context, sysexec.Cmd) error {
		if !c.mounted() || !realDir(stage) {
			return errors.New("Laufwerk fehlt")
		}
		if err := freeTree(private); err != nil {
			return err
		}
		return checkSource()
	}
	ctx = sysexec.WithOp(ctx, "data.migrate", check)
	if err := copyAndVerify(ctx, run, sysexec.CopySystemData); err != nil {
		if check(ctx, sysexec.Cmd{}) == nil {
			_ = os.RemoveAll(stage)
		}
		return err
	}
	if err := check(ctx, sysexec.Cmd{}); err != nil {
		return err
	}
	d, err := os.Open(private)
	if err != nil {
		return err
	}
	defer d.Close()
	if err = unix.Syncfs(int(d.Fd())); err != nil {
		return err
	}
	if err = unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, data, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return d.Sync()
}

func copyAndVerify(ctx context.Context, run sysexec.Runner, command func(bool) sysexec.Cmd) error {
	if _, err := run.Run(ctx, command(false)); err != nil {
		return err
	}
	result, err := run.Run(ctx, command(true))
	if err != nil {
		return err
	}
	if len(result.Stdout) != 0 {
		return errors.New("Prüfsummen oder Metadaten weichen ab")
	}
	return nil
}
