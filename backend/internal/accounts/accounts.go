// Package accounts verwaltet Benutzer und Gruppen. Neue Webkonten bekommen ein
// Linux-Konto ohne Anmelde-Shell (nur für Samba) und ein Samba-Passwort.
// Gruppen gibt es nur in oraOS – in der Samba-Konfiguration werden sie zu
// Namenslisten aufgelöst.
package accounts

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"oraos/internal/auth"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Account ist ein Benutzerkonto, wie es die Oberfläche sieht.
type Account struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Role      string  `json:"role"`
	Disabled  bool    `json:"disabled"`
	Groups    []int64 `json:"groups"`
	CreatedAt string  `json:"createdAt"`
}

// CreateInput beschreibt ein neues Konto.
type CreateInput struct {
	Name     string  `json:"name"`
	Password string  `json:"password"`
	Role     string  `json:"role"`
	Groups   []int64 `json:"groups"`
}

// UpdateInput ändert ein Konto; nil heißt „unverändert“.
type UpdateInput struct {
	Password *string  `json:"password"`
	Role     *string  `json:"role"`
	Disabled *bool    `json:"disabled"`
	Groups   *[]int64 `json:"groups"`
}

// GroupInput beschreibt eine Gruppe.
type GroupInput struct {
	Name    string  `json:"name"`
	Members []int64 `json:"members"`
}

// Service verwaltet die Konten.
type Service struct {
	Store  *store.Store
	Run    sysexec.Runner
	Log    *slog.Logger
	Events svc.Publisher
	// Passwd liefert die vorhandenen Linux-Konten (Name → Kommentarfeld).
	// Ohne Angabe wird /etc/passwd gelesen.
	Passwd func(ctx context.Context) (map[string]string, error)
	// OnChange wird nach jeder Änderung aufgerufen (Freigaben neu schreiben).
	OnChange func(ctx context.Context)
}

var groupRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func (s *Service) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

func (s *Service) changed(ctx context.Context) {
	if s.OnChange != nil {
		s.OnChange(ctx)
	}
}

// Bereits gespeicherte Änderungen auch nach einem Verbindungsabbruch
// protokollieren und mit Samba abgleichen.
func (s *Service) recordChange(ctx context.Context, a plans.Actor, action, event string, detail any) {
	ctx = context.WithoutCancel(ctx)
	_ = svc.Audit(ctx, s.Store, s.log(), a, action, event, detail)
	s.changed(ctx)
}

// ReadPasswd liest eine passwd-Datei (Name → Kommentarfeld).
func ReadPasswd(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Split(sc.Text(), ":")
		if len(parts) >= 5 && parts[0] != "" {
			out[parts[0]] = parts[4]
		}
	}
	return out, sc.Err()
}

func (s *Service) passwd(ctx context.Context) (map[string]string, error) {
	if s.Passwd != nil {
		return s.Passwd(ctx)
	}
	return ReadPasswd("/etc/passwd")
}

func toAccount(u store.User, groups []int64) Account {
	if groups == nil {
		groups = []int64{}
	}
	return Account{ID: u.ID, Name: u.Name, Role: u.Role, Disabled: u.Disabled, Groups: groups,
		CreatedAt: time.Unix(u.CreatedAt, 0).UTC().Format(time.RFC3339)}
}

// List liefert alle Konten.
func (s *Service) List(ctx context.Context) ([]Account, error) {
	us, err := s.Store.ListUsers(ctx)
	if err != nil {
		return nil, svc.Internal("", err)
	}
	ug, err := s.Store.UserGroups(ctx)
	if err != nil {
		return nil, svc.Internal("", err)
	}
	out := make([]Account, 0, len(us))
	for _, u := range us {
		out = append(out, toAccount(u, ug[u.ID]))
	}
	return out, nil
}

func (s *Service) get(ctx context.Context, id int64) (Account, error) {
	u, err := s.Store.UserByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return Account{}, svc.NotFound("user_not_found", "Dieses Konto gibt es nicht.")
	}
	if err != nil {
		return Account{}, svc.Internal("", err)
	}
	ug, err := s.Store.UserGroups(ctx)
	if err != nil {
		return Account{}, svc.Internal("", err)
	}
	return toAccount(u, ug[u.ID]), nil
}

// SettingISOConsole enthält nur bei Neuinstallationen per ISO den Namen des
// zugehörigen sudo-Kontos. Ein gleicher Name allein erlaubt keinen Zugriff.
const SettingISOConsole = "accounts.isoConsole"

func (s *Service) isoConsole(ctx context.Context, name, gecos string) bool {
	if gecos != sysexec.AdminComment {
		return false
	}
	console, ok, err := s.Store.Setting(ctx, SettingISOConsole)
	return err == nil && ok && console == name
}

// Bei einer Neuanlage darf auch ein ehemaliger ISO-Benutzername nicht
// übernommen werden. Nur die Anmeldung bzw. Änderung des vorhandenen Kontos
// darf dessen Samba-Passwort setzen.
func (s *Service) managedAccount(ctx context.Context, name, gecos string) bool {
	if gecos == sysexec.AccountComment {
		return true
	}
	if !s.isoConsole(ctx, name, gecos) {
		return false
	}
	_, err := s.Store.UserByName(ctx, name)
	return err == nil
}

// ensureSystem legt bei Bedarf das Linux-Konto an und setzt das
// Samba-Passwort. Fremde Linux-Konten (nicht von oraOS) werden nie benutzt.
func (s *Service) ensureSystem(ctx context.Context, name, password string) error {
	pw, err := s.passwd(ctx)
	if err != nil {
		return svc.Failed("Die Systemkonten konnten nicht gelesen werden.", err)
	}
	if gecos, ok := pw[name]; ok {
		if !s.managedAccount(ctx, name, gecos) {
			return svc.Conflict("name_taken", "Dieser Name wird vom System schon benutzt. Bitte wähle einen anderen.")
		}
	} else {
		c, err := sysexec.UseraddCmd(name)
		if err != nil {
			return svc.Bad("invalid_name", "Dieser Name ist ungültig.")
		}
		if _, err := svc.Do(ctx, s.Run, "user.create", c); err != nil {
			return svc.Failed("Das Konto konnte im System nicht angelegt werden.", err)
		}
	}
	c, err := sysexec.SmbpasswdSet(name, password)
	if err != nil {
		return svc.Bad("weak_password", "Dieses Passwort kann nicht verwendet werden.")
	}
	if _, err := svc.Do(ctx, s.Run, "user.password", c); err != nil {
		return svc.Failed("Das Passwort für Netzlaufwerke konnte nicht gesetzt werden.", err)
	}
	return nil
}

// removeSystem entfernt Samba- und Linux-Konto (nur eigene Konten).
func (s *Service) removeSystem(ctx context.Context, name string) {
	pw, err := s.passwd(ctx)
	if err != nil {
		s.log().Error("Systemkonten nicht lesbar", "err", err)
		return
	}
	gecos, ok := pw[name]
	if !ok || (gecos != sysexec.AccountComment && !s.isoConsole(ctx, name, gecos)) {
		return
	}
	if c, err := sysexec.SmbpasswdDelete(name); err == nil {
		if _, err := svc.Do(ctx, s.Run, "user.delete", c); err != nil {
			s.log().Warn("Samba-Konto nicht gelöscht", "user", name, "err", err)
		}
	}
	// Das lokale sudo-Konto bleibt unabhängig vom Webkonto bestehen.
	if gecos != sysexec.AccountComment {
		return
	}
	if c, err := sysexec.UserdelCmd(name); err == nil {
		if _, err := svc.Do(ctx, s.Run, "user.delete", c); err != nil {
			s.log().Warn("Linux-Konto nicht gelöscht", "user", name, "err", err)
		}
	}
}

// Provision richtet das Systemkonto für ein schon gespeichertes Konto ein
// (z. B. das erste Admin-Konto aus der Einrichtung). Fehler werden nur
// geloggt – die Anmeldung an der Oberfläche funktioniert trotzdem.
func (s *Service) Provision(ctx context.Context, name, password string) {
	if err := s.ensureSystem(ctx, name, password); err != nil {
		s.log().Error("Systemkonto nicht eingerichtet", "user", name, "err", err)
	}
	s.changed(context.WithoutCancel(ctx))
}

func checkRole(role string) error {
	if role != store.RoleAdmin && role != store.RoleUser {
		return svc.Bad("invalid_role", "Unbekannte Rolle.")
	}
	return nil
}

func groupErr(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return svc.Bad("unknown_group", "Eine der gewählten Gruppen gibt es nicht mehr.")
	default:
		return svc.Internal("", err)
	}
}

func (s *Service) checkGroups(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	groups, err := s.Store.ListGroups(ctx)
	if err != nil {
		return groupErr(err)
	}
	known := make(map[int64]bool, len(groups))
	for _, g := range groups {
		known[g.ID] = true
	}
	for _, id := range ids {
		if !known[id] {
			return groupErr(store.ErrNotFound)
		}
	}
	return nil
}

// Create legt ein Konto an.
func (s *Service) Create(ctx context.Context, a plans.Actor, in CreateInput) (Account, error) {
	if err := auth.CheckUserName(in.Name); err != nil {
		return Account{}, svc.Bad("invalid_name", err.Error())
	}
	if err := auth.CheckPassword(in.Password); err != nil {
		return Account{}, svc.Bad("weak_password", err.Error())
	}
	if err := checkRole(in.Role); err != nil {
		return Account{}, err
	}
	if _, err := s.Store.UserByName(ctx, in.Name); err == nil {
		return Account{}, svc.Conflict("user_exists", "Ein Konto mit diesem Namen gibt es schon.")
	}
	if err := s.checkGroups(ctx, in.Groups); err != nil {
		return Account{}, err
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return Account{}, svc.Internal("", err)
	}
	if err := s.ensureSystem(ctx, in.Name, in.Password); err != nil {
		return Account{}, err
	}
	u, err := s.Store.CreateUser(ctx, in.Name, hash, in.Role)
	if err != nil {
		s.removeSystem(ctx, in.Name)
		if errors.Is(err, store.ErrExists) {
			return Account{}, svc.Conflict("user_exists", "Ein Konto mit diesem Namen gibt es schon.")
		}
		return Account{}, svc.Internal("", err)
	}
	if len(in.Groups) > 0 {
		if err := s.Store.SetUserGroups(ctx, u.ID, in.Groups); err != nil {
			s.log().Warn("Gruppen nicht gesetzt", "user", u.Name, "err", err)
		}
	}
	s.recordChange(ctx, a, "user.create", "done", map[string]any{"user": u.Name, "role": u.Role})
	return s.get(ctx, u.ID)
}

// Update ändert Passwort, Rolle, Sperre oder Gruppen eines Kontos.
func (s *Service) Update(ctx context.Context, a plans.Actor, id int64, in UpdateInput) (Account, error) {
	cur, err := s.Store.UserByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return Account{}, svc.NotFound("user_not_found", "Dieses Konto gibt es nicht.")
	}
	if err != nil {
		return Account{}, svc.Internal("", err)
	}
	if id == a.UserID && ((in.Disabled != nil && *in.Disabled) || (in.Role != nil && *in.Role != store.RoleAdmin)) {
		return Account{}, svc.Forbidden("self", "Das eigene Konto kannst du nicht sperren oder herabstufen.")
	}
	if in.Role != nil {
		if err := checkRole(*in.Role); err != nil {
			return Account{}, err
		}
	}
	if in.Password != nil {
		if err := auth.CheckPassword(*in.Password); err != nil {
			return Account{}, svc.Bad("weak_password", err.Error())
		}
	}
	if in.Groups != nil {
		if err := s.checkGroups(ctx, *in.Groups); err != nil {
			return Account{}, err
		}
	}

	// Die Schritte schreiben getrennt. Auch wenn z. B. eine Gruppe nach
	// der Prüfung verschwindet, bleibt eine gespeicherte Sperre wirksam.
	changes := map[string]any{}
	done := false
	defer func() {
		event := "done"
		if !done {
			if len(changes) == 0 {
				return
			}
			event = "failed"
			changes["partial"] = true
		}
		changes["user"] = cur.Name
		s.recordChange(ctx, a, "user.update", event, changes)
	}()

	if in.Password != nil {
		hash, err := auth.HashPassword(*in.Password)
		if err != nil {
			return Account{}, svc.Internal("", err)
		}
		if err := s.ensureSystem(ctx, cur.Name, *in.Password); err != nil {
			return Account{}, err
		}
		var keepID int64
		if id == a.UserID {
			keepID = a.SessionID
		}
		if err := s.Store.SetPasswordHash(ctx, id, hash, keepID); err != nil {
			return Account{}, svc.Internal("", err)
		}
		changes["password"] = true
	}
	if in.Role != nil || in.Disabled != nil {
		u, err := s.Store.UpdateUser(ctx, id, in.Role, in.Disabled)
		if errors.Is(err, store.ErrLastAdmin) {
			return Account{}, svc.Conflict("last_admin", "Mindestens ein aktives Admin-Konto muss bleiben.")
		}
		if err != nil {
			return Account{}, svc.Internal("", err)
		}
		if in.Disabled != nil && *in.Disabled != cur.Disabled {
			if c, err := sysexec.SmbpasswdToggle(u.Name, !u.Disabled); err == nil {
				if _, err := svc.Do(ctx, s.Run, "user.update", c); err != nil {
					s.log().Warn("Samba-Konto nicht umgeschaltet", "user", u.Name, "err", err)
				}
			}
		}
		if in.Disabled != nil {
			changes["disabled"] = u.Disabled
		}
		if in.Role != nil {
			changes["role"] = u.Role
		}
	}
	if in.Groups != nil {
		if err := s.Store.SetUserGroups(ctx, id, *in.Groups); err != nil {
			return Account{}, groupErr(err)
		}
		changes["groups"] = *in.Groups
	}
	done = true
	return s.get(ctx, id)
}

// Delete löscht ein Konto. Die Dateien in den Freigaben bleiben erhalten.
func (s *Service) Delete(ctx context.Context, a plans.Actor, id int64) error {
	if id == a.UserID {
		return svc.Forbidden("self", "Das eigene Konto kannst du nicht löschen.")
	}
	cur, err := s.Store.UserByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return svc.NotFound("user_not_found", "Dieses Konto gibt es nicht.")
	}
	if err != nil {
		return svc.Internal("", err)
	}
	if err := s.Store.DeleteUser(ctx, id); err != nil {
		if errors.Is(err, store.ErrLastAdmin) {
			return svc.Conflict("last_admin", "Mindestens ein aktives Admin-Konto muss bleiben.")
		}
		return svc.Internal("", err)
	}
	s.removeSystem(ctx, cur.Name)
	s.recordChange(ctx, a, "user.delete", "done", map[string]string{"user": cur.Name})
	return nil
}

// ChangeOwnPassword ändert das eigene Passwort (bisheriges nötig). Andere
// Sitzungen des Kontos werden beendet.
func (s *Service) ChangeOwnPassword(ctx context.Context, a plans.Actor, current, next string, m *auth.Manager) error {
	u, err := s.Store.UserByID(ctx, a.UserID)
	if err != nil {
		return svc.Internal("", err)
	}
	if err := m.ConfirmPassword(ctx, u, current, auth.Client{IP: a.IP}); err != nil {
		var ae *auth.Error
		if !errors.As(err, &ae) || ae.Code != "wrong_password" {
			return err
		}
		_ = svc.Audit(ctx, s.Store, s.log(), a, "auth.password", "failed", map[string]string{"user": u.Name})
		return svc.Forbidden("wrong_password", "Das bisherige Passwort stimmt nicht.")
	}
	if err := auth.CheckPassword(next); err != nil {
		return svc.Bad("weak_password", err.Error())
	}
	hash, err := auth.HashPassword(next)
	if err != nil {
		return svc.Internal("", err)
	}
	if err := s.ensureSystem(ctx, u.Name, next); err != nil {
		return err
	}
	if err := s.Store.SetPasswordHash(ctx, u.ID, hash, a.SessionID); err != nil {
		return svc.Internal("", err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "auth.password", "done", map[string]string{"user": u.Name})
	return nil
}

// --- Gruppen -----------------------------------------------------------------

// Groups liefert alle Gruppen.
func (s *Service) Groups(ctx context.Context) ([]store.Group, error) {
	gs, err := s.Store.ListGroups(ctx)
	if err != nil {
		return nil, svc.Internal("", err)
	}
	for i := range gs {
		if gs[i].Members == nil {
			gs[i].Members = []int64{}
		}
	}
	return gs, nil
}

func checkGroup(in GroupInput) error {
	if !groupRe.MatchString(in.Name) {
		return svc.Bad("invalid_name", "Der Gruppenname darf nur Kleinbuchstaben, Ziffern, - und _ enthalten und muss mit einem Buchstaben beginnen.")
	}
	return nil
}

func (s *Service) memberErr(ctx context.Context, a plans.Actor, action string, detail any, err error) error {
	switch {
	case errors.Is(err, store.ErrExists):
		return svc.Conflict("group_exists", "Eine Gruppe mit diesem Namen gibt es schon.")
	case errors.Is(err, store.ErrNotFound):
		return svc.Bad("unknown_user", "Eines der gewählten Konten gibt es nicht mehr.")
	default:
		// Der Store liest die Gruppe nach dem Commit erneut. Bei einem
		// Lesefehler können die neuen Rechte bereits wirksam sein.
		s.recordChange(ctx, a, action, "failed", detail)
		return svc.Internal("", err)
	}
}

// CreateGroup legt eine Gruppe an.
func (s *Service) CreateGroup(ctx context.Context, a plans.Actor, in GroupInput) (store.Group, error) {
	if err := checkGroup(in); err != nil {
		return store.Group{}, err
	}
	g, err := s.Store.CreateGroup(ctx, in.Name, in.Members)
	if err != nil {
		return store.Group{}, s.memberErr(ctx, a, "group.create", in, err)
	}
	s.recordChange(ctx, a, "group.create", "done", in)
	return s.groupByID(ctx, g.ID)
}

func (s *Service) groupByID(ctx context.Context, id int64) (store.Group, error) {
	g, err := s.Store.GroupByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Group{}, svc.NotFound("group_not_found", "Diese Gruppe gibt es nicht.")
	}
	if err != nil {
		return store.Group{}, svc.Internal("", err)
	}
	if g.Members == nil {
		g.Members = []int64{}
	}
	return g, nil
}

// UpdateGroup ändert Name und Mitglieder einer Gruppe.
func (s *Service) UpdateGroup(ctx context.Context, a plans.Actor, id int64, in GroupInput) (store.Group, error) {
	if err := checkGroup(in); err != nil {
		return store.Group{}, err
	}
	if _, err := s.groupByID(ctx, id); err != nil {
		return store.Group{}, err
	}
	detail := map[string]any{"id": id, "name": in.Name, "members": in.Members}
	if _, err := s.Store.UpdateGroup(ctx, id, in.Name, in.Members); err != nil {
		return store.Group{}, s.memberErr(ctx, a, "group.update", detail, err)
	}
	s.recordChange(ctx, a, "group.update", "done", detail)
	return s.groupByID(ctx, id)
}

// DeleteGroup löscht eine Gruppe (die Konten bleiben).
func (s *Service) DeleteGroup(ctx context.Context, a plans.Actor, id int64) error {
	g, err := s.groupByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteGroup(ctx, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return svc.NotFound("group_not_found", "Diese Gruppe gibt es nicht.")
		}
		return svc.Internal("", err)
	}
	s.recordChange(ctx, a, "group.delete", "done", map[string]any{"id": id, "name": g.Name})
	return nil
}

// SettingResync listet (als JSON) Konten, deren Systemkonto und
// Samba-Passwort beim nächsten Anmelden neu gesetzt werden – z. B. nach
// dem Wiederherstellen einer Sicherung (Passwörter stehen dort nur als Hash).
const SettingResync = "accounts.resync"

// AfterLogin gleicht nach erfolgreicher Anmeldung bei Bedarf das
// Systemkonto ab. Fehler landen nur im Log.
func (s *Service) AfterLogin(ctx context.Context, name, password string) {
	v, ok, err := s.Store.Setting(ctx, SettingResync)
	if err != nil || !ok || v == "" {
		return
	}
	var names []string
	if json.Unmarshal([]byte(v), &names) != nil {
		return
	}
	i := slices.Index(names, name)
	if i < 0 {
		return
	}
	if err := s.ensureSystem(ctx, name, password); err != nil {
		s.log().Error("Systemkonto nach Anmeldung nicht abgeglichen", "user", name, "err", err)
		return
	}
	names = slices.Delete(names, i, i+1)
	b, _ := json.Marshal(names)
	if err := s.Store.SetSetting(ctx, SettingResync, string(b)); err != nil {
		s.log().Warn("Abgleich nicht gespeichert", "err", err)
	}
	s.changed(ctx)
}
