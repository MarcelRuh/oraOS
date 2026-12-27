package apps

import (
	"context"
	"maps"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

const cleanupKey = "apps.cleanup.enabled"

func (s *Service) CleanupEnabled(ctx context.Context) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	val, _, err := s.Store.Setting(ctx, cleanupKey)
	return val == "1", err
}

func (s *Service) SetCleanup(ctx context.Context, a plans.Actor, on bool) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return err
	}
	v := "0"
	if on {
		v = "1"
	}
	if err := s.Store.SetSetting(ctx, cleanupKey, v); err != nil {
		return err
	}
	s.audit(ctx, a, "app.cleanup", "done", map[string]bool{"enabled": on})
	return nil
}

// Docker prüft bei der Ausführung, ob ein Image noch verwendet wird.
// Nie Volumes, Container, Netzwerke oder mit einem Tag versehene Images löschen.
func (u *UpdateChecker) cleanup(ctx context.Context) {
	s := u.S
	if on, err := s.CleanupEnabled(ctx); err != nil || !on {
		return
	}
	day := u.now().In(u.loc(ctx)).Format(time.DateOnly)
	last, _, err := s.Store.Setting(ctx, "apps.cleanup.last")
	if err != nil || last >= day || s.Busy() || u.Busy != nil && u.Busy(ctx) != "" {
		return
	}
	if s.Store.SetSetting(ctx, "apps.cleanup.last", day) != nil {
		return
	}
	if _, err := svc.Do(ctx, s.Run, "app.prune", sysexec.PruneOldImages()); err != nil {
		s.audit(ctx, SystemActor, "app.prune", "failed", nil)
		s.notify(ctx, "warning", "Docker-Bereinigung fehlgeschlagen", "Alte Images konnten nicht entfernt werden.")
		return
	}
	s.audit(ctx, SystemActor, "app.prune", "done", nil)
}

func (u *UpdateChecker) scheduled(ctx context.Context) {
	ids := u.S.autoUpdateIDs(ctx)
	var due []string
	now := u.now().In(u.loc(ctx))
	for _, id := range ids {
		c, err := u.S.careConfig(ctx, id)
		if err == nil && c.Time != "" && c.scheduled(now) {
			due = append(due, id)
		}
	}
	if len(due) > 0 {
		u.runDue(ctx, due, true)
	}
}

// Das Tagesdatum verhindert doppelte Aufträge nach einem Neustart oder
// beim Zurückstellen der Uhr. Bei Speicherfehlern keine Automatik starten.
func (u *UpdateChecker) claim(ctx context.Context, id string, custom bool) bool {
	c, err := u.S.careConfig(ctx, id)
	if err != nil || custom != (c.Time != "") {
		return false
	}
	now := u.now().In(u.loc(ctx))
	if !c.scheduled(now) {
		return false
	}
	if !custom {
		return true
	}
	day := now.Format(time.DateOnly)
	key := "apps.slot." + id
	prev, _, err := u.S.Store.Setting(ctx, key)
	return err == nil && prev < day && u.S.Store.SetSetting(ctx, key, day) == nil
}

// Bei einem Startfehler nur das soeben erzeugte Archiv dieser App zulassen.
// Der Fingerabdruck wird beim Entpacken vor dem Datentausch geprüft.
type rollbackDigest struct{}

func (s *Service) recoverUpdate(ctx context.Context, a plans.Actor, app store.App, g updateGuard, progress progressFn) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTimeout)
	defer cancel()
	progress(0.86, "Start fehlgeschlagen. Vorherige Version wird wiederhergestellt …")
	err := s.restoreGuard(ctx, a, app, g, func(p float64, msg string) { progress(0.86+0.13*p, msg) })
	if err != nil {
		s.log().Error("Automatische Wiederherstellung fehlgeschlagen", "app", app.ID, "err", err)
		s.audit(ctx, a, JobRestore, "failed", map[string]string{"id": app.ID})
		msg := "Update und automatische Wiederherstellung fehlgeschlagen. Bitte die Schutzsicherung und die App prüfen."
		s.notify(ctx, "warning", app.Name, msg)
		return svc.Conflict("rollback_failed", msg)
	}
	s.audit(ctx, a, JobRestore, "done", map[string]string{"id": app.ID, "file": g.backup.File})
	msg := "Start nach dem Update fehlgeschlagen. Die vorherige Version und die gesicherten App-Daten wurden wiederhergestellt."
	s.notify(ctx, "warning", app.Name, msg)
	return svc.Conflict("update_reverted", msg)
}

func (s *Service) restoreGuard(ctx context.Context, a plans.Actor, app store.App, g updateGuard, progress progressFn) error {
	bad := badBackup("Die Schutzsicherung hat sich geändert.")
	if g.backup.verified == nil || len(g.backup.digest) == 0 || len(g.pins) == 0 {
		return bad
	}
	if err := s.checkRestore(ctx, app); err != nil {
		return err
	}
	f, err := OpenBackupFile(g.dest, g.backup.File)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !sameBackup(g.backup.verified, fi) {
		return bad
	}
	ar, err := openArchive(ctx, s.Crypt, f)
	if err != nil {
		return err
	}
	man := ar.man
	ar.Close()
	if man.matches(g.backup.File) != nil || man.App != app.ID || man.Custom != app.Custom || !maps.Equal(man.Images, g.pins) {
		return bad
	}
	s.audit(ctx, a, JobRestore, "started", map[string]string{"id": app.ID, "file": g.backup.File})
	return s.runRestore(context.WithValue(ctx, rollbackDigest{}, g.backup.digest), a, app, true, g.dest, g.backup.File, man, progress)
}
