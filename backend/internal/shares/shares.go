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
	"errors"
	"fmt"
	"log/slog"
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
	mu       sync.Mutex
}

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
		ID: sh.ID, Name: sh.Name, Dataset: sh.Dataset, Comment: sh.Comment,
		TimeMachine: sh.TimeMachine, TimeMachineQuotaBytes: sh.TMQuota, Guest: sh.Guest,
		Access: acc, Path: mount,
		URL:         "smb://" + h + ".local/" + url.PathEscape(sh.Name),
		WindowsPath: `\\` + h + `\` + sh.Name,
		CreatedAt:   time.Unix(sh.CreatedAt, 0).UTC().Format(time.RFC3339),
	}
}

func (s *Service) mounts(ctx context.Context) map[string]string {
	out := map[string]string{}
	if s.Storage == nil {
		return out
	}
	ds, err := s.Storage.Datasets(ctx)
	if err != nil {
		s.log().Warn("Ordner nicht lesbar", "err", err)
		return out
	}
	for _, d := range ds {
		out[d.Name] = d.Mountpoint
	}
	return out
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
	m := s.mounts(ctx)
	out := []Share{}
	for _, sh := range all {
		if !a.Admin && !visible(sh, a.UserID, mine) {
			continue
		}
		out = append(out, s.toShare(sh, m[sh.Dataset]))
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
		out[sh.Dataset] = append(out[sh.Dataset], sh.Name)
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
	if id != 0 {
		if _, err := s.Store.ShareByID(ctx, id); err != nil {
			return Share{}, storeErr(err)
		}
	}
	if taken, err := s.nameTaken(ctx, in.Name, id); err != nil {
		return Share{}, svc.Internal("", err)
	} else if taken {
		return Share{}, svc.Conflict("share_exists", "Ein Netzlaufwerk mit diesem Namen gibt es schon.")
	}
	d, err := s.dataset(ctx, a, in.Dataset)
	if err != nil {
		return Share{}, err
	}
	if err := s.prepare(d.Mountpoint); err != nil {
		s.log().Warn("Ordnerrechte nicht gesetzt", "path", d.Mountpoint, "err", err)
	}
	sh, err := s.Store.SaveShare(ctx, store.Share{
		ID: id, Name: in.Name, Dataset: d.Name, Comment: in.Comment,
		TimeMachine: in.TimeMachine, TMQuota: in.TimeMachineQuotaBytes, Guest: in.Guest, Access: in.Access,
	})
	if err != nil {
		return Share{}, storeErr(err)
	}
	action := "share.update"
	if id == 0 {
		action = "share.create"
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, action, "done", map[string]any{
		"id": sh.ID, "name": sh.Name, "dataset": sh.Dataset, "guest": sh.Guest, "timeMachine": sh.TimeMachine, "access": sh.Access})
	if err := s.Apply(ctx); err != nil {
		return Share{}, err
	}
	return s.toShare(sh, d.Mountpoint), nil
}

// Delete entfernt eine Freigabe. Die Dateien bleiben im Ordner.
func (s *Service) Delete(ctx context.Context, a plans.Actor, id int64) error {
	sh, err := s.Store.ShareByID(ctx, id)
	if err != nil {
		return storeErr(err)
	}
	if err := s.Store.DeleteShare(ctx, id); err != nil {
		return storeErr(err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "share.delete", "done", map[string]any{"id": id, "name": sh.Name})
	return s.Apply(ctx)
}

func (s *Service) prepare(dir string) error {
	if s.Prepare != nil {
		return s.Prepare(dir)
	}
	return PrepareDir(dir)
}

// PrepareDir gibt einen Ordner dem Samba-Konto (Gruppe erbt, 2770).
func PrepareDir(dir string) error {
	u, err := user.Lookup(ShareUser)
	if err != nil {
		return err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	if err := os.Chown(dir, uid, gid); err != nil {
		return err
	}
	return os.Chmod(dir, 0o770|os.ModeSetgid)
}

// Apply schreibt die Samba-Konfiguration neu und lässt Samba sie laden.
func (s *Service) Apply(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	conf, err := s.Render(ctx)
	if err != nil {
		return svc.Internal("", err)
	}
	path := s.ConfPath
	if path == "" {
		path = DefaultConf
	}
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, conf) {
		svc.Publish(s.Events, "shares.changed", nil)
		return nil
	}
	if err := writeAtomic(path, conf); err != nil {
		return svc.Internal("Die Einstellungen für Netzlaufwerke konnten nicht gespeichert werden.", err)
	}
	if _, err := svc.Do(ctx, s.Run, "share.apply", sysexec.SmbReload()); err != nil {
		// Läuft Samba gerade nicht, liest es die Datei beim nächsten Start.
		s.log().Warn("Samba hat die Einstellungen nicht neu geladen", "err", err)
	}
	svc.Publish(s.Events, "shares.changed", nil)
	return nil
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

// Render erzeugt die Samba-Konfiguration aus der Datenbank.
func (s *Service) Render(ctx context.Context) ([]byte, error) {
	all, err := s.Store.ListShares(ctx)
	if err != nil {
		return nil, err
	}
	users, err := s.Store.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := s.Store.ListGroups(ctx)
	if err != nil {
		return nil, err
	}
	m := s.mounts(ctx)
	return render(all, users, groups, m), nil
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
		path := mounts[sh.Dataset]
		if path == "" {
			fmt.Fprintf(&b, "\n# %s: Ordner %s ist nicht verfügbar\n", sh.Name, sh.Dataset)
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
		fmt.Fprintf(&b, "\n[%s]\n", sh.Name)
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
