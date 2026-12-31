// Package shares verwaltet die Netzlaufwerke (SMB). Aus der Datenbank wird
// /etc/samba/oraos-shares.conf erzeugt; die Haupt-smb.conf bindet sie ein.
//
// Rechte: Samba greift immer als Konto „oraos-share“ auf die Dateien zu
// (force user/group). Wer was darf, regeln valid users / write list. Gruppen
// werden dabei zu Namenslisten aufgelöst. Admins dürfen immer lesen und
// schreiben. Gäste dürfen höchstens lesen.
package shares

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"oraos/internal/dirperm"
	"oraos/internal/plans"
	"oraos/internal/storage"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// ShareUser ist das Konto, als das Samba auf die Dateien zugreift.
const ShareUser = "oraos-share"

// DefaultConf ist die erzeugte Samba-Konfiguration.
const DefaultConf = "/etc/samba/oraos-shares.conf"

// Share ist eine Freigabe, wie sie die Oberfläche sieht.
type Share struct {
	ID                    int64               `json:"id"`
	Name                  string              `json:"name"`
	Dataset               string              `json:"dataset"`
	FolderPath            string              `json:"folderPath,omitempty"`
	Comment               string              `json:"comment"`
	TimeMachine           bool                `json:"timeMachine"`
	TimeMachineQuotaBytes int64               `json:"timeMachineQuotaBytes"`
	Guest                 bool                `json:"guest"`
	Access                []store.ShareAccess `json:"access"`
	Path                  string              `json:"path"`
	URL                   string              `json:"url"`
	WindowsPath           string              `json:"windowsPath,omitempty"`
	CreatedAt             string              `json:"createdAt"`
}

// Input beschreibt eine neue oder geänderte Freigabe.
type Input struct {
	Name                  string              `json:"name"`
	Dataset               string              `json:"dataset"`
	FolderPath            string              `json:"folderPath,omitempty"`
	Comment               string              `json:"comment"`
	TimeMachine           bool                `json:"timeMachine"`
	TimeMachineQuotaBytes int64               `json:"timeMachineQuotaBytes"`
	Guest                 bool                `json:"guest"`
	Access                []store.ShareAccess `json:"access"`
}

// Service verwaltet die Freigaben.
type Service struct {
	Store    *store.Store
	Run      sysexec.Runner
	Storage  *storage.Service
	Log      *slog.Logger
	Events   svc.Publisher
	ConfPath string                 // Standard: DefaultConf
	Hostname func() string          // für smb://<name>.local/…
	Prepare  func(dir string) error // Ordnerrechte setzen; Standard: PrepareDir

	// Folders öffnet vorhandene Unterordner über die Speicherübersicht aus Dateien.
	Folders func(context.Context) func(string) (*os.File, string, error)
	// Dev simuliert nur die Bind-Mounts der Ordnerfreigaben.
	Dev bool

	mu sync.Mutex // schützt Apply und die Felder darunter
	// loaded: Samba hat die Datei in ihrem jetzigen Stand geladen. Nach dem
	// Start unbekannt, deshalb lädt das erste Apply immer neu.
	loaded      bool
	folderPaths map[int64]string // Zuletzt erfolgreich eingebundene Unterordner
	// synced: Die Datei entspricht der Datenbank und den Ordnern.
	synced bool
	// closing: Freigaben, deren bestehende Verbindungen noch zu trennen sind.
	// Steht auch in der Datenbank (closingSaved), damit ein Neustart nichts
	// vergisst; nil heißt: noch nicht gelesen.
	closing      map[string]bool
	closingSaved string
	// lastConf und lastMounts: zuletzt geschriebene Datei und zuletzt bekannte
	// Ordner (Dataset → Pfad).
	lastConf   []byte
	lastMounts map[string]string
	// retried, quiet: Ein Fehler, der bleibt, soll nicht jede Minute im
	// Protokoll stehen.
	retried, quiet bool
}

// closingKey ist die Einstellung mit den noch zu trennenden Freigaben.
const closingKey = "shares.closing"

var (
	nameRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _-]{0,47}$`)
	commentRe = regexp.MustCompile(`^[^\x00-\x1f\x7f%\\]{0,120}$`)
	// Samba reserviert diese Abschnittsnamen.
	reserved = []string{"global", "homes", "printers", "print$", "ipc$"}
)

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

func (s *Service) host() string {
	if s.Hostname != nil {
		if h := s.Hostname(); h != "" {
			return h
		}
	}
	return "oraos"
}

func (s *Service) toShare(sh store.Share, mount string) Share {
	acc := sh.Access
	if acc == nil {
		acc = []store.ShareAccess{}
	}
	h := s.host()
	return Share{
		ID: sh.ID, Name: sh.Name, Dataset: sh.Dataset, FolderPath: sh.FolderPath, Comment: sh.Comment,
		TimeMachine: sh.TimeMachine, TimeMachineQuotaBytes: sh.TMQuota, Guest: sh.Guest,
		Access: acc, Path: mount,
		URL:         "smb://" + h + ".local/" + url.PathEscape(sh.Name),
		WindowsPath: `\\` + h + `\` + sh.Name,
		CreatedAt:   time.Unix(sh.CreatedAt, 0).UTC().Format(time.RFC3339),
	}
}

func (s *Service) mounts(ctx context.Context) (map[string]string, error) {
	if s.Storage == nil {
		return map[string]string{}, nil
	}
	return s.Storage.Mounts(ctx)
}

// List liefert die Freigaben. Für Nicht-Admins nur die, auf die sie
// zugreifen dürfen.
func (s *Service) List(ctx context.Context, a plans.Actor) ([]Share, error) {
	all, err := s.Store.ListShares(ctx)
	if err != nil {
		return nil, svc.Internal("", err)
	}
	var mine map[int64]bool
	if !a.Admin {
		ug, err := s.Store.UserGroups(ctx)
		if err != nil {
			return nil, svc.Internal("", err)
		}
		mine = map[int64]bool{}
		for _, g := range ug[a.UserID] {
			mine[g] = true
		}
	}
	m, _ := s.mounts(ctx) // Anzeige: ohne Ordner lieber als „nicht verfügbar“
	out := []Share{}
	for _, sh := range all {
		if !a.Admin && !visible(sh, a.UserID, mine) {
			continue
		}
		mount := m[sh.Dataset]
		if sh.FolderPath != "" {
			mount = s.folderPath(sh)
		}
		out = append(out, s.toShare(sh, mount))
	}
	return out, nil
}

func visible(sh store.Share, uid int64, groups map[int64]bool) bool {
	if sh.Guest {
		return true
	}
	for _, ac := range sh.Access {
		switch ac.Kind {
		case "everyone":
			return true
		case "user":
			if ac.ID == uid {
				return true
			}
		case "group":
			if groups[ac.ID] {
				return true
			}
		}
	}
	return false
}

// SharesByDataset liefert je Dataset die Namen seiner Freigaben.
func (s *Service) SharesByDataset(ctx context.Context) map[string][]string {
	out := map[string][]string{}
	all, err := s.Store.ListShares(ctx)
	if err != nil {
		return out
	}
	for _, sh := range all {
		key := sh.Dataset
		if sh.FolderPath != "" {
			key = sh.FolderSource
			if strings.HasPrefix(key, "/") || strings.HasPrefix(key, "single:") {
				continue
			}
		}
		out[key] = append(out[key], sh.Name)
	}
	return out
}

func (s *Service) check(ctx context.Context, in *Input) error {
	in.Name = strings.TrimSpace(in.Name)
	if !nameRe.MatchString(in.Name) || slices.Contains(reserved, strings.ToLower(in.Name)) {
		return svc.Bad("invalid_name", "Der Name darf Buchstaben, Ziffern, Leerzeichen, - und _ enthalten (höchstens 48 Zeichen).")
	}
	if !commentRe.MatchString(in.Comment) {
		return svc.Bad("invalid_comment", "Die Beschreibung ist zu lang oder enthält unerlaubte Zeichen (% oder \\).")
	}
	if in.TimeMachineQuotaBytes < 0 {
		return svc.Bad("invalid_quota", "Die Größe für Time Machine ist ungültig.")
	}
	if !in.TimeMachine {
		in.TimeMachineQuotaBytes = 0
	}
	seen := map[string]bool{}
	clean := []store.ShareAccess{}
	for _, ac := range in.Access {
		if ac.Level != "read" && ac.Level != "write" {
			return svc.Bad("invalid_access", "Unbekannte Berechtigung.")
		}
		switch ac.Kind {
		case "everyone":
			ac.ID = 0
		case "user":
			if _, err := s.Store.UserByID(ctx, ac.ID); err != nil {
				return svc.Bad("unknown_user", "Eines der gewählten Konten gibt es nicht mehr.")
			}
		case "group":
			if _, err := s.Store.GroupByID(ctx, ac.ID); err != nil {
				return svc.Bad("unknown_group", "Eine der gewählten Gruppen gibt es nicht mehr.")
			}
		default:
			return svc.Bad("invalid_access", "Unbekannte Berechtigung.")
		}
		key := ac.Kind + "/" + strconv.FormatInt(ac.ID, 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		clean = append(clean, ac)
	}
	in.Access = clean
	return nil
}

// dataset sucht den Ordner oder legt ihn an.
func (s *Service) dataset(ctx context.Context, a plans.Actor, name string) (storage.Dataset, error) {
	if s.Storage == nil {
		return storage.Dataset{}, svc.Unavailable("storage_unavailable", "Die Speicherverwaltung ist nicht verfügbar.", nil)
	}
	ds, err := sysexec.ParseDatasetName(name)
	if err != nil {
		return storage.Dataset{}, svc.Bad("invalid_dataset", "Der Ordner ist ungültig.")
	}
	d, err := s.Storage.Dataset(ctx, string(ds))
	var se *svc.Error
	if errors.As(err, &se) && se.Status == 404 {
		d, err = s.Storage.CreateDatasetKind(ctx, a, string(ds), 0, "folder")
	}
	if err != nil {
		return storage.Dataset{}, err
	}
	if d.Kind != "folder" {
		return storage.Dataset{}, svc.Bad("invalid_dataset", "Freigeben lassen sich nur eigene Ordner, nicht der ganze Speicher oder App-Daten.")
	}
	if d.Mountpoint == "" || !filepath.IsAbs(d.Mountpoint) {
		return storage.Dataset{}, svc.Bad("invalid_dataset", "Dieser Ordner ist nicht eingehängt.")
	}
	return d, nil
}

func storeErr(err error) error {
	switch {
	case errors.Is(err, store.ErrExists):
		return svc.Conflict("share_exists", "Ein Netzlaufwerk mit diesem Namen gibt es schon.")
	case errors.Is(err, store.ErrNotFound):
		return svc.NotFound("share_not_found", "Dieses Netzlaufwerk gibt es nicht.")
	default:
		return svc.Internal("", err)
	}
}

func (s *Service) nameTaken(ctx context.Context, name string, except int64) (bool, error) {
	all, err := s.Store.ListShares(ctx)
	if err != nil {
		return false, err
	}
	for _, sh := range all {
		if sh.ID != except && strings.EqualFold(sh.Name, name) {
			return true, nil
		}
	}
	return false, nil
}

// Save legt eine Freigabe an (id 0) oder ändert sie.
func (s *Service) Save(ctx context.Context, a plans.Actor, id int64, in Input) (Share, error) {
	if err := s.check(ctx, &in); err != nil {
		return Share{}, err
	}
	var old store.Share
	if id != 0 {
		var err error
		old, err = s.Store.ShareByID(ctx, id)
		if err != nil {
			return Share{}, storeErr(err)
		}
	}
	if taken, err := s.nameTaken(ctx, in.Name, id); err != nil {
		return Share{}, svc.Internal("", err)
	} else if taken {
		return Share{}, svc.Conflict("share_exists", "Ein Netzlaufwerk mit diesem Namen gibt es schon.")
	}
	sh := store.Share{
		ID: id, Name: in.Name, Dataset: in.Dataset, FolderPath: in.FolderPath, Comment: in.Comment,
		TimeMachine: in.TimeMachine, TMQuota: in.TimeMachineQuotaBytes, Guest: in.Guest, Access: in.Access,
	}
	var mount string
	if in.FolderPath != "" {
		if in.Dataset != "" || s.Folders == nil {
			return Share{}, svc.Bad("invalid_share_folder", "Wähle genau einen Ordner für das Netzlaufwerk.")
		}
		// Rechte auch offline ändern können. Beim Speichern desselben Pfads
		// niemals unbemerkt einen Ersatzordner übernehmen oder umberechtigen.
		if old.FolderPath == sh.FolderPath {
			sh.FolderSource, sh.FolderInode = old.FolderSource, old.FolderInode
		} else if err := s.prepareFolder(ctx, &sh); err != nil {
			return Share{}, err
		}
	} else {
		d, err := s.dataset(ctx, a, in.Dataset)
		if err != nil {
			return Share{}, err
		}
		sh.Dataset, mount = d.Name, d.Mountpoint
		if err := s.prepare(mount); err != nil {
			s.log().Warn("Ordnerrechte nicht gesetzt", "path", mount, "err", err)
		}
	}
	// Ab hier zu Ende führen, auch wenn der Browser weg ist: Sonst wäre ein
	// Entzug gespeichert, aber nicht angewendet.
	ctx = context.WithoutCancel(ctx)
	sh, err := s.Store.SaveShare(ctx, sh)
	if err != nil {
		s.unsure(err)
		return Share{}, storeErr(err)
	}
	action := "share.update"
	if id == 0 {
		action = "share.create"
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, action, "done", map[string]any{
		"id": sh.ID, "name": sh.Name, "dataset": sh.Dataset, "folderPath": sh.FolderPath, "guest": sh.Guest, "timeMachine": sh.TimeMachine, "access": sh.Access})
	if err := s.Apply(ctx); err != nil {
		return Share{}, err
	}
	if sh.FolderPath != "" {
		mount = s.folderPath(sh)
		if mount == "" && old.FolderPath != sh.FolderPath {
			return Share{}, svc.Unavailable("share_folder_offline", "Das Netzlaufwerk wurde gespeichert, aber der Ordner konnte nicht eingebunden werden.", nil)
		}
	}
	return s.toShare(sh, mount), nil
}

// Delete entfernt eine Freigabe. Die Dateien bleiben im Ordner.
func (s *Service) Delete(ctx context.Context, a plans.Actor, id int64) error {
	sh, err := s.Store.ShareByID(ctx, id)
	if err != nil {
		return storeErr(err)
	}
	ctx = context.WithoutCancel(ctx) // wie in Save
	if err := s.Store.DeleteShare(ctx, id); err != nil {
		s.unsure(err)
		return storeErr(err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "share.delete", "done", map[string]any{"id": id, "name": sh.Name})
	return s.Apply(ctx)
}

// unsure merkt nach einem Datenbankfehler einen Abgleich vor: Die Änderung
// kann trotzdem gespeichert sein.
func (s *Service) unsure(err error) {
	if errors.Is(err, store.ErrExists) || errors.Is(err, store.ErrNotFound) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.synced = false
}

func (s *Service) prepare(dir string) error {
	if s.Prepare != nil {
		return s.Prepare(dir)
	}
	return PrepareDir(dir)
}

// PrepareDir gibt dem Samba-Konto und seiner Gruppe exklusiv Zugriff (0770, wenn möglich 2770).
func PrepareDir(dir string) error {
	return prepareDirAt(unix.AT_FDCWD, dir)
}

func prepareDirAt(fd int, dir string) error {
	u, err := user.Lookup(ShareUser)
	if err != nil {
		return err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return err
	}
	return dirperm.SetAt(fd, dir, uid, gid, 0o770|os.ModeSetgid)
}

// Apply schreibt die Samba-Konfiguration neu, lässt Samba sie laden und
// trennt bestehende Verbindungen zu Freigaben, bei denen Rechte weggefallen
// sind. Ein abgebrochener Aufruf (Browser zu) hält das nicht auf: Die
// Datenbank ist dann schon geändert, und alte Rechte dürfen nicht bleiben.
func (s *Service) Apply(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retried, s.quiet = false, false
	_, err := s.apply(context.WithoutCancel(ctx))
	if err == nil {
		svc.Publish(s.Events, "shares.changed", nil)
	}
	return err
}

// RunRetry holt nach, was Apply nicht geschafft hat (Samba hat nicht
// geantwortet, Ordner waren nicht lesbar). Unterordner regelmäßig neu prüfen.
func (s *Service) RunRetry(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = s.retry(ctx) // steht schon im Protokoll
		}
	}
}

func (s *Service) retry(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.synced && s.loaded && len(s.closing) == 0 && len(s.folderPaths) == 0 {
		return nil
	}
	s.retried, s.quiet = true, s.retried
	changed, err := s.apply(context.WithoutCancel(ctx))
	if err != nil {
		s.warn("Freigaben konnten nicht aktualisiert werden", "err", err)
	}
	if changed {
		svc.Publish(s.Events, "shares.changed", nil)
	}
	return err
}

func (s *Service) warn(msg string, args ...any) {
	if s.quiet {
		s.log().Debug(msg, args...)
		return
	}
	s.log().Warn(msg, args...)
}

// apply meldet, ob sich die Datei geändert hat.
func (s *Service) apply(ctx context.Context) (changed bool, err error) {
	s.synced = false
	if err := s.loadClosing(ctx); err != nil {
		return false, svc.Internal("", err)
	}
	path := s.ConfPath
	if path == "" {
		path = DefaultConf
	}
	old, readErr := os.ReadFile(path)
	before := old
	if readErr != nil {
		// Ohne den alten Stand bliebe unklar, wem etwas entzogen wird.
		if s.lastConf == nil && !errors.Is(readErr, os.ErrNotExist) {
			return false, svc.Internal("Die bisherigen Einstellungen für Netzlaufwerke sind nicht lesbar.", readErr)
		}
		before = s.lastConf
	}
	mounts, mountErr := s.mounts(ctx)
	switch {
	case mountErr == nil:
		s.lastMounts = mounts
	case storage.NoZFS(mountErr):
		// Ohne ZFS ist kein Speicher eingehängt. Unter den alten Pfaden läge
		// dann die Systemplatte, deshalb lieber nichts freigeben.
		// Auch ein späterer Lesefehler darf die alten Pfade nicht zurückholen.
		mounts = map[string]string{}
		s.lastMounts = mounts
	default:
		// Ein Lesefehler heißt nicht, dass die Ordner weg sind. Mit den
		// zuletzt bekannten Pfaden bleiben die Netzlaufwerke erreichbar, und
		// eine Sperre wirkt trotzdem.
		if mounts = s.lastMounts; mounts == nil {
			mounts = confMounts(before)
		}
	}
	conf, shares, missing, folders, err := s.render(ctx, mounts)
	if err != nil {
		return false, svc.Internal("", err)
	}
	if mountErr != nil && shares > 0 {
		s.warn("Ordner nicht lesbar", "err", mountErr)
	}
	if readErr != nil || !bytes.Equal(old, conf) {
		// Erst vormerken, dann schreiben: Danach ist der Unterschied nicht
		// mehr zu sehen.
		prev := maps.Clone(s.closing)
		for _, name := range shrunk(before, conf) {
			s.closing[name] = true
		}
		if err := s.saveClosing(ctx); err != nil {
			// Es gilt weiter die alte Datei. Der nächste Versuch rechnet neu.
			s.closing = prev
			return false, svc.Internal("", err)
		}
		s.loaded = false
		if err := writeAtomic(path, conf); err != nil {
			return false, svc.Internal("Die Einstellungen für Netzlaufwerke konnten nicht gespeichert werden.", err)
		}
		changed = true
	}
	s.lastConf = conf
	s.folderPaths = folders
	if s.Folders != nil && !s.Dev {
		if err := cleanFolderMounts(folderBase, conf); err != nil {
			s.warn("Alte Ordnereinbindung nicht entfernt", "err", err)
			missing++
		}
	}
	// Fehlt ein Ordner (Pool noch nicht da, nicht eingehängt), sieht RunRetry
	// weiter nach.
	s.synced = missing == 0 && (mountErr == nil || shares == 0)
	s.reload(ctx)
	if err := s.saveClosing(ctx); err != nil {
		// Sonst würden nach einem Neustart alle noch einmal getrennt.
		s.synced = false
		s.warn("Ausstehende Trennungen nicht gespeichert", "err", err)
	}
	return changed, nil
}

// reload lädt die Datei in Samba und trennt danach die ausstehenden
// Verbindungen. Was scheitert, bleibt für RunRetry vorgemerkt.
func (s *Service) reload(ctx context.Context) {
	if !s.loaded {
		if _, err := svc.Do(ctx, s.Run, "share.apply", sysexec.SmbReload()); err != nil {
			if notRunning(err) {
				// Ohne Samba gibt es keine Verbindungen; beim nächsten Start
				// liest es die Datei ohnehin.
				s.log().Info("Samba läuft nicht, die Freigaben gelten ab dem nächsten Start")
				s.loaded, s.closing = true, map[string]bool{}
				return
			}
			s.warn("Samba hat die Einstellungen nicht neu geladen", "err", err)
			return
		}
		s.loaded = true
	}
	// Samba prüft Rechte nur beim Verbinden. Wer schon verbunden ist, könnte
	// sonst nach dem Entzug weiter lesen und schreiben. Das trennt auch
	// Berechtigte dieser Freigabe, deshalb nur dort, wo wirklich etwas
	// wegfiel; deren Geräte verbinden sich neu.
	for _, n := range slices.Sorted(maps.Keys(s.closing)) {
		cmd, err := sysexec.SmbCloseShare(n)
		if err != nil {
			s.log().Warn("Freigabename nicht verwendbar", "share", n, "err", err)
			delete(s.closing, n)
			continue
		}
		if _, err := svc.Do(ctx, s.Run, "share.close", cmd); err != nil && !notRunning(err) {
			s.warn("Bestehende Verbindungen nicht getrennt", "share", n, "err", err)
			continue
		}
		delete(s.closing, n)
	}
}

// loadClosing liest beim ersten Mal, was vor dem Neustart offen blieb.
func (s *Service) loadClosing(ctx context.Context) error {
	if s.closing != nil {
		return nil
	}
	v, _, err := s.Store.Setting(ctx, closingKey)
	if err != nil {
		return err
	}
	var names []string
	if v != "" {
		if err := json.Unmarshal([]byte(v), &names); err != nil {
			s.log().Warn("Vorgemerkte Trennungen nicht lesbar", "err", err)
		}
	}
	s.closing, s.closingSaved = set(names), v
	return nil
}

func (s *Service) saveClosing(ctx context.Context) error {
	v := ""
	if len(s.closing) > 0 {
		b, _ := json.Marshal(slices.Sorted(maps.Keys(s.closing)))
		v = string(b)
	}
	if v == s.closingSaved {
		return nil
	}
	if err := s.Store.SetSetting(ctx, closingKey, v); err != nil {
		return err
	}
	s.closingSaved = v
	return nil
}

// notRunning erkennt, dass Samba nicht läuft. Fehlt nur smbcontrol, ist das
// kein Beweis dafür.
func notRunning(err error) bool {
	var ee *sysexec.ExitError
	return errors.As(err, &ee) && strings.Contains(ee.Stderr, "Can't find pid for destination")
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".oraos-shares-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// render erzeugt die Samba-Konfiguration aus der Datenbank und zählt die
// Dataset-Freigaben. missing umfasst alle fehlenden Ziele.
func (s *Service) render(ctx context.Context, mounts map[string]string) (conf []byte, shares, missing int, folders map[int64]string, err error) {
	all, err := s.Store.ListShares(ctx)
	if err != nil {
		return nil, 0, 0, nil, err
	}
	users, err := s.Store.ListUsers(ctx)
	if err != nil {
		return nil, 0, 0, nil, err
	}
	groups, err := s.Store.ListGroups(ctx)
	if err != nil {
		return nil, 0, 0, nil, err
	}
	mounts = maps.Clone(mounts)
	if mounts == nil {
		mounts = map[string]string{}
	}
	folders = s.resolveFolders(ctx, all, mounts)
	for _, sh := range all {
		if sh.FolderPath == "" {
			shares++
		}
		if mounts[shareKey(sh)] == "" {
			missing++
		}
	}
	return render(all, users, groups, mounts), shares, missing, folders, nil
}

func render(all []store.Share, users []store.User, groups []store.Group, mounts map[string]string) []byte {
	byID := map[int64]store.User{}
	var everyone, admins []string
	for _, u := range users {
		byID[u.ID] = u
		if u.Disabled {
			continue
		}
		everyone = append(everyone, u.Name)
		if u.IsAdmin() {
			admins = append(admins, u.Name)
		}
	}
	members := map[int64][]string{}
	for _, g := range groups {
		for _, id := range g.Members {
			if u, ok := byID[id]; ok && !u.Disabled {
				members[g.ID] = append(members[g.ID], u.Name)
			}
		}
	}

	var b strings.Builder
	b.WriteString("# Von oraOS erzeugt – bitte nicht von Hand ändern.\n# Änderungen bitte in der oraOS-Oberfläche vornehmen.\n")
	for _, sh := range all {
		key := shareKey(sh)
		path := mounts[key]
		if path == "" {
			fmt.Fprintf(&b, "\n# %s: Ordner %s ist nicht verfügbar\n", sh.Name, key)
			continue
		}
		readers, writers := set(admins), set(admins)
		for _, ac := range sh.Access {
			var names []string
			switch ac.Kind {
			case "everyone":
				names = everyone
			case "user":
				if u, ok := byID[ac.ID]; ok && !u.Disabled {
					names = []string{u.Name}
				}
			case "group":
				names = members[ac.ID]
			}
			for _, n := range names {
				readers[n] = true
				if ac.Level == "write" {
					writers[n] = true
				}
			}
		}
		fmt.Fprintf(&b, "\n[%s]\n%s%s\n", sh.Name, datasetMark, key)
		fmt.Fprintf(&b, "   path = %s\n", path)
		if sh.Comment != "" {
			fmt.Fprintf(&b, "   comment = %s\n", sh.Comment)
		}
		b.WriteString("   browseable = yes\n   read only = yes\n")
		fmt.Fprintf(&b, "   force user = %s\n   force group = %s\n", ShareUser, ShareUser)
		b.WriteString("   create mask = 0660\n   force create mode = 0660\n   directory mask = 2770\n   force directory mode = 2770\n")
		// Auch „Alle“ bekommt eine feste Liste: Sonst käme jedes Samba-Konto
		// hinein – auch ein gesperrtes oder gelöschtes, falls smbpasswd -d/-x
		// gescheitert ist, oder eines, das nicht von oraOS stammt.
		if sh.Guest {
			b.WriteString("   guest ok = yes\n")
		} else {
			fmt.Fprintf(&b, "   valid users = %s\n", list(readers))
		}
		if len(writers) > 0 {
			fmt.Fprintf(&b, "   write list = %s\n", list(writers))
		}
		if sh.TimeMachine {
			b.WriteString("   fruit:time machine = yes\n")
			if sh.TMQuota > 0 {
				mb := sh.TMQuota / (1 << 20)
				if mb < 1 {
					mb = 1
				}
				fmt.Fprintf(&b, "   fruit:time machine max size = %dM\n", mb)
			}
		}
	}
	return []byte(b.String())
}

func set(names []string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}

func list(m map[string]bool) string {
	out := make([]string, 0, len(m))
	for n := range m {
		if sysexec.ValidAccountName(n) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	if len(out) == 0 {
		return "root"
	}
	return strings.Join(out, " ")
}
