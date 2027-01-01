package apps

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Nur lokal bekannte Katalogprojekte am selben Ort dürfen ihre alte Vorlage
// weiterverwenden. Ein externes Archiv allein belegt deren Herkunft nicht.
func projectKey(man BackupManifest, dir string, files fileSnap) string {
	raw, _ := json.Marshal([]any{man.App, man.CatalogID, man.Pool, dir, man.Ports, man.Settings, files})
	return fmt.Sprintf("apps.protected.%x", sha256.Sum256(raw))
}

func (s *Service) restoreProjectConfig(ctx context.Context, a plans.Actor, app store.App, dir string, man BackupManifest, files fileSnap) (string, error) {
	if len(man.Images) == 0 || app.Custom || app.Pool != man.Pool || app.CatalogID != man.CatalogID {
		return s.rebuild(ctx, a, app, dir)
	}
	_, known, err := s.Store.Setting(ctx, projectKey(man, dir, files))
	if err != nil {
		return "", err
	}
	if !known {
		return s.rebuild(ctx, a, app, dir)
	}
	if err := Precheck(files["compose.yaml"]); err != nil {
		return "", err
	}
	cat, err := s.catalog()
	if err != nil {
		return "", err
	}
	m, ok := cat.Get(app.CatalogID)
	if !ok {
		return "", svc.Conflict("app_not_in_catalog", "Diese App gibt es nicht mehr im Katalog.")
	}
	// Geräte und Zugriffsrechte aus dem heutigen Katalog prüfen.
	roots := []string{dir}
	var folders []string
	for k, v := range man.Settings {
		if strings.HasPrefix(k, FolderKey("")) && v != "" {
			folders = append(folders, v)
		}
	}
	ov, err := s.loadOverride(app.ID)
	if err != nil {
		return "", err
	}
	if !ov.empty() {
		for _, f := range ov.Folders {
			folders = append(folders, f.Folder)
		}
	}
	for _, sel := range folders {
		p, err := s.pickFolder(ctx, app.ID, app.Pool, sel, true)
		if err != nil {
			return "", err
		}
		roots = append(roots, p)
	}
	exists := s.DeviceExists
	if exists == nil {
		exists = deviceExists
	}
	pol := Policy{Project: "oraos-" + app.ID, Dir: filepath.Join(s.Dir, app.ID), Roots: roots,
		Devices: presentDevices(m.Requirements.Devices, exists), HostNetwork: m.Requirements.HostNetwork, NetAdmin: m.Requirements.NetAdmin}
	return man.Version, s.verify(ctx, app.ID, pol, app.Ports)
}

// Erst ein gelungenes Update darf ältere Schutzsicherungen verdrängen.
type updateGuard struct {
	dest, folder string
	backup       BackupResult
	pins, refs   map[string]string
}

func (g *updateGuard) completed(ctx context.Context, s *Service) {
	if g.backup.File == "" {
		return
	}
	var skip func(string) bool
	if s.FailedBackups != nil {
		skip = s.FailedBackups(ctx, g.folder)
	}
	if _, err := pruneBackups(s.Crypt, g.dest, g.backup, 3, s.now(), skip); err != nil {
		s.log().Warn("Alte Schutzsicherungen konnten nicht entfernt werden", "app", g.backup.App, "err", err)
	}
}

// protectUpdate läuft für manuelle und automatische Updates unter derselben
// App-Sperre. Bei einem Fehler darf kein Pull gestartet werden.
func (s *Service) protectUpdate(ctx context.Context, a plans.Actor, app store.App, progress progressFn, guard *updateGuard) error {
	if s.UpdateFolder == nil {
		return nil
	}
	folder, err := s.UpdateFolder(ctx)
	if err == nil && folder == "" {
		return nil
	}
	failed := func(err error) error {
		s.log().Warn("Update-Schutz fehlgeschlagen", "app", app.ID, "err", err)
		reason := message(err, "Bitte Ziel, Speicherplatz und App-Daten prüfen.")
		s.audit(context.WithoutCancel(ctx), a, JobBackup, "failed", map[string]any{"id": app.ID, "updateProtection": true, "error": reason})
		return svc.Conflict("update_backup_failed", "Update abgebrochen, weil die Schutzsicherung nicht gelungen ist. "+reason)
	}
	if err != nil {
		return failed(err)
	}
	progress(0.01, "Sicherungsziel und installierte Images werden geprüft …")
	dest, err := s.BackupFolder(ctx, folder, true)
	if err != nil {
		return failed(err)
	}
	pins, running, err := s.installedImages(ctx, app.ID)
	if err != nil {
		s.log().Warn("Image-Version nicht bestimmbar", "app", app.ID, "err", err)
		return failed(svc.Conflict("image_unknown", "Die bisherige Image-Version ist nicht eindeutig. Bitte die Container und ihre Registry prüfen."))
	}
	// Der tatsächliche Zustand kann vom zuletzt gespeicherten abweichen.
	if running {
		app.State = StateRunning
	} else {
		app.State = StateStopped
	}
	progress(0.03, "App wird vor dem Update gesichert …")
	s.audit(ctx, a, JobBackup, "started", map[string]any{"id": app.ID, "updateProtection": true})
	res, err := s.backupLocked(ctx, app, dest, true, pins)
	if err != nil {
		return failed(err)
	}
	s.audit(ctx, a, JobBackup, "done", map[string]any{"id": app.ID, "updateProtection": true, "file": res.File, "size": res.Size})
	if running {
		current, err := s.Store.AppByID(ctx, app.ID)
		if err != nil {
			return err
		}
		if current.State != StateRunning {
			return svc.Conflict("backup_restart_failed", "App gesichert, aber der Neustart ist fehlgeschlagen. Das Update wurde abgebrochen.")
		}
	}
	guard.dest, guard.folder, guard.backup, guard.pins = dest, folder, res, pins
	svc.Publish(s.Events, "backups", map[string]any{"app": app.ID})
	return ctx.Err()
}

// Änderungen können ebenfalls Images nachladen. Unveränderte Referenzen
// behalten die installierte Version, insbesondere nach einer Rücksetzung.
func (s *Service) prepareEdit(ctx context.Context, a plans.Actor, app store.App, progress progressFn) (updateGuard, error) {
	var g updateGuard
	if err := s.protectUpdate(ctx, a, app, progress, &g); err != nil {
		return g, err
	}
	if len(g.pins) == 0 {
		g.pins, _, _ = s.installedImages(ctx, app.ID)
	}
	if len(g.pins) > 0 {
		raw, err := s.composeConfig(ctx, app.ID)
		if err != nil {
			return g, err
		}
		g.refs, _, err = composeImages(raw, app.ID)
		return g, err
	}
	return g, nil
}

func (g *updateGuard) deployEdit(ctx context.Context, s *Service, id string, progress progressFn, permissions *permissionPlan) error {
	if len(g.pins) > 0 {
		raw, err := s.composeConfig(ctx, id)
		if err != nil {
			return &pullError{err}
		}
		refs, _, err := composeImages(raw, id)
		if err != nil {
			return &pullError{err}
		}
		if maps.Equal(refs, g.refs) {
			return s.deployProject(ctx, id, JobEdit, progress, g.pins, permissions)
		}
	}
	return s.deployProject(ctx, id, JobEdit, progress, nil, permissions)
}

// Ein vorhandenes Image lässt sich auch bei ausgefallener Registry starten.
func (s *Service) localImages(ctx context.Context, pins map[string]string) bool {
	for _, ref := range pins {
		li, err := s.inspectImage(ctx, ref)
		if err != nil || !slices.Contains(li.RepoDigests, ref) {
			return false
		}
	}
	return len(pins) > 0
}

// Vor dem Entfernen der Container deren genaue Version für den Fehlerfall
// ablegen. Die Datei enthält keine Compose-Anweisungen und bleibt lokal.
func (s *Service) recoveryFile(id string) string {
	return filepath.Join(s.Dir, id, ".oraos-recovery-images.json")
}

func (s *Service) saveRecovery(ctx context.Context, id string) error {
	pins, _, err := s.installedImages(ctx, id)
	if err != nil {
		return nil // ältere Installationen ohne bekannte Digests
	}
	raw, err := json.Marshal(pins)
	if err != nil {
		return err
	}
	return writeFileAtomic(s.recoveryFile(id), raw, 0600)
}

func (s *Service) recoveryImages(id string) (map[string]string, error) {
	b, err := os.ReadFile(s.recoveryFile(id))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var pins map[string]string
	if json.Unmarshal(b, &pins) != nil || len(pins) == 0 {
		return nil, badBackup("Gespeicherte Image-Versionen sind ungültig")
	}
	return pins, nil
}

// Nach einem Abbruch keine aktuellen Tags aus dem Netz über die alten
// Daten installieren. Wenn verfügbar, die vorigen Digests erzwingen.
func (s *Service) localUp(ctx context.Context, id string) error {
	if err := s.localCompose(ctx, id, "app.start", sysexec.ComposeLocalUp, sysexec.RestoreUp); err != nil {
		return err
	}
	_ = os.Remove(s.recoveryFile(id))
	return nil
}

// localCompose legt die Container aus den vorhandenen Images an: mit pinned
// aus genau den bisherigen, ohne bekannte Digests mit plain.
func (s *Service) localCompose(ctx context.Context, id, op string, plain, pinned func(sysexec.ComposeProject) (sysexec.Cmd, error)) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	pins, err := s.recoveryImages(id)
	if err != nil {
		return err
	}
	if len(pins) == 0 {
		pins, _, _ = s.installedImages(ctx, id)
	}
	build := plain
	if len(pins) > 0 {
		if err := s.pinImages(ctx, id, p, pins); err != nil {
			return err
		}
		defer os.Remove(p.PinFile())
		build = pinned
	}
	c, err := build(p)
	if err != nil {
		return err
	}
	_, err = svc.Do(ctx, s.Run, op, c)
	return err
}

func (s *Service) projectEntries(ctx context.Context, id string) ([]psEntry, error) {
	p, err := s.project(id)
	if err != nil {
		return nil, err
	}
	c, err := sysexec.ComposePs(p)
	if err != nil {
		return nil, err
	}
	res, err := s.Run.Run(ctx, c)
	if err != nil {
		return nil, err
	}
	return parsePsEntries(res.Stdout)
}

func (s *Service) containerImage(ctx context.Context, id string) (string, error) {
	c, err := sysexec.ContainerImage(id)
	if err != nil {
		return "", err
	}
	result, err := s.Run.Run(ctx, c)
	if err != nil {
		return "", err
	}
	image := strings.TrimSpace(string(result.Stdout))
	if !digestRe.MatchString(image) {
		return "", fmt.Errorf("ungültige Image-ID")
	}
	return image, nil
}

// Ein Tag kann bereits durch ein anderes Projekt neu belegt sein. Daher die
// Container-ID auflösen und nur Digests des erwarteten Repositorys übernehmen.
func (s *Service) installedImages(ctx context.Context, id string) (map[string]string, bool, error) {
	raw, err := s.composeConfig(ctx, id)
	if err != nil {
		return nil, false, err
	}
	images, _, err := composeImages(raw, id)
	if err != nil {
		return nil, false, err
	}
	entries, err := s.projectEntries(ctx, id)
	if err != nil {
		return nil, false, err
	}
	pins := map[string]string{}
	running := false
	for _, c := range entries {
		ref, ok := images[c.Service]
		if !ok {
			continue
		}
		switch c.State {
		case "running":
			running = true
		case "created", "exited":
		default:
			return nil, false, fmt.Errorf("Container %s ist %s", c.Service, c.State)
		}
		iid, err := s.containerImage(ctx, c.ID)
		if err != nil {
			return nil, false, err
		}
		li, err := s.inspectImage(ctx, iid)
		if err != nil {
			return nil, false, err
		}
		pin := ""
		for _, rd := range li.RepoDigests {
			if matchesRepo(ref, rd) {
				pin = rd
				break
			}
		}
		if pin == "" || pins[c.Service] != "" && pins[c.Service] != pin {
			return nil, false, fmt.Errorf("kein eindeutiger Digest für %s", c.Service)
		}
		pins[c.Service] = pin
	}
	if len(pins) == 0 || len(pins) != len(images) {
		return nil, false, fmt.Errorf("nicht alle Dienste haben Container")
	}
	return pins, running, nil
}

func matchesRepo(ref, pin string) bool {
	k, d, ok := repoDigest(pin)
	if !ok {
		return false
	}
	if key, digest, ok := repoDigest(ref); ok {
		return key == k && d == digest
	}
	ir, ok := parseImageRef(ref)
	return ok && ir.key() == k
}

// Die reguläre Compose-Prüfung ist bereits durchgelaufen. Die zweite Datei
// darf ausschließlich Images derselben Dienste und Repositorys festlegen.
// Der ursprüngliche Tag bleibt für das nächste gewollte Update erhalten.
func (s *Service) pinImages(ctx context.Context, id string, p sysexec.ComposeProject, pins map[string]string) error {
	raw, err := s.composeConfig(ctx, id)
	if err != nil {
		return err
	}
	images, _, err := composeImages(raw, id)
	if err != nil || len(images) != len(pins) {
		return badBackup("Dienste passen nicht zur App")
	}
	services := map[string]map[string]string{}
	for name, ref := range images {
		pin := pins[name]
		if !matchesRepo(ref, pin) {
			return badBackup("Image passt nicht zur App")
		}
		services[name] = map[string]string{"image": pin}
	}
	b, err := json.Marshal(map[string]any{"services": services})
	if err != nil {
		return err
	}
	return writeFileAtomic(p.PinFile(), b, 0600)
}
