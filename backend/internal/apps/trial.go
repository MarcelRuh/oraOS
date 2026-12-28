package apps

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// TestBoot unpacks under the same lock as TestRestore, then boots only
// allowlisted binaries with a disposable copy of their configuration.
func (s *Service) TestBoot(ctx context.Context, dir, file string) error {
	return s.testRestore(ctx, dir, file, true)
}
func (s *Service) trial(ctx context.Context, stage string, m BackupManifest) error {
	skipped := svc.Conflict("trial_unsupported", "Kein Startprofil für diese Sicherung. Nur Wiederherstellung geprüft.")
	if m.Custom || !m.HasData {
		return skipped
	}
	config := filepath.Join(stage, "data", "config")
	cmd, e := sysexec.TrialStart(m.CatalogID, config)
	if e != nil {
		return skipped
	}
	// No links or special files, including at the mount root.
	st, e := os.Lstat(config)
	if e != nil || !st.IsDir() {
		return skipped
	}
	e = filepath.WalkDir(config, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if d.IsDir() {
			mode = 0700
		} else if !d.Type().IsRegular() {
			return skipped
		}
		if err = os.Lchown(p, 65532, 65532); err != nil {
			return err
		}
		return os.Chmod(p, mode)
	})
	if e != nil {
		return skipped
	}
	result, e := svc.Do(ctx, s.Run, "backup.trial", cmd)
	if e != nil {
		return svc.Conflict("trial_unavailable", "Der isolierte Start war nicht möglich. Lokales App-Image und Docker prüfen.")
	}
	id := strings.TrimSpace(string(result.Stdout))
	probe, e := sysexec.TrialProbe(m.CatalogID, id)
	if e != nil {
		return svc.Conflict("trial_failed", "Docker hat keinen Testcontainer bestätigt.")
	}
	stop, e := sysexec.ContainerAction(id, "stop")
	if e != nil {
		return e
	}
	timeout, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	ok := false
	for timeout.Err() == nil {
		out, e := svc.Do(timeout, s.Run, "backup.trial", probe)
		if e == nil && strings.HasSuffix(string(out.Stdout), " http=200") {
			ok = true
			break
		}
		select {
		case <-timeout.Done():
		case <-time.After(2 * time.Second):
		}
	}
	cleanup, end := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer end()
	if _, e = svc.Do(cleanup, s.Run, "backup.trial", stop); e != nil || !ok {
		return svc.Conflict("trial_failed", "Teststart oder Beenden nicht bestätigt. Die App muss intern am Standardport antworten.")
	}
	return nil
}
