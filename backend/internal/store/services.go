package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

func isForeignKey(err error) bool {
	return err != nil && strings.Contains(err.Error(), "FOREIGN KEY constraint failed")
}

// --- Freigaben -------------------------------------------------------------

// ShareAccess ist ein Zugriffsrecht auf eine Freigabe.
type ShareAccess struct {
	Kind  string `json:"kind"` // user, group, everyone
	ID    int64  `json:"id,omitempty"`
	Level string `json:"level"` // read, write
}

// Share ist eine Netzwerkfreigabe (SMB).
type Share struct {
	ID           int64         `json:"id"`
	Name         string        `json:"name"`
	Dataset      string        `json:"dataset"`
	FolderPath   string        `json:"folderPath,omitempty"`
	FolderSource string        `json:"-"`
	FolderInode  int64         `json:"-"`
	Comment      string        `json:"comment"`
	TimeMachine  bool          `json:"timeMachine"`
	TMQuota      int64         `json:"timeMachineQuotaBytes"`
	Guest        bool          `json:"guest"`
	Access       []ShareAccess `json:"access"`
	CreatedAt    int64         `json:"createdAt"`
}

// ListShares liefert alle Freigaben samt Rechten.
func (s *Store) ListShares(ctx context.Context) ([]Share, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, dataset, folder_path, folder_source, folder_inode, comment, time_machine, tm_quota, guest, created_at
		FROM shares ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	out := []Share{}
	idx := map[int64]int{}
	for rows.Next() {
		var sh Share
		if err := rows.Scan(&sh.ID, &sh.Name, &sh.Dataset, &sh.FolderPath, &sh.FolderSource, &sh.FolderInode, &sh.Comment, &sh.TimeMachine, &sh.TMQuota, &sh.Guest, &sh.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		sh.Access = []ShareAccess{}
		idx[sh.ID] = len(out)
		out = append(out, sh)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	a, err := s.db.QueryContext(ctx, "SELECT share_id, kind, principal_id, level FROM share_access ORDER BY kind, principal_id")
	if err != nil {
		return nil, err
	}
	defer a.Close()
	for a.Next() {
		var sid int64
		var acc ShareAccess
		if err := a.Scan(&sid, &acc.Kind, &acc.ID, &acc.Level); err != nil {
			return nil, err
		}
		if i, ok := idx[sid]; ok {
			out[i].Access = append(out[i].Access, acc)
		}
	}
	return out, a.Err()
}

// ShareByID sucht eine Freigabe.
func (s *Store) ShareByID(ctx context.Context, id int64) (Share, error) {
	all, err := s.ListShares(ctx)
	if err != nil {
		return Share{}, err
	}
	for _, sh := range all {
		if sh.ID == id {
			return sh, nil
		}
	}
	return Share{}, ErrNotFound
}

func setAccess(ctx context.Context, tx *sql.Tx, shareID int64, acc []ShareAccess) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM share_access WHERE share_id = ?", shareID); err != nil {
		return err
	}
	for _, a := range acc {
		id := a.ID
		if a.Kind == "everyone" {
			id = 0
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO share_access(share_id, kind, principal_id, level) VALUES (?, ?, ?, ?)
			ON CONFLICT(share_id, kind, principal_id) DO UPDATE SET level = excluded.level`, shareID, a.Kind, id, a.Level); err != nil {
			return err
		}
	}
	return nil
}

// SaveShare legt eine Freigabe an (ID 0) oder ändert sie.
func (s *Store) SaveShare(ctx context.Context, sh Share) (Share, error) {
	id := sh.ID
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if id == 0 {
			err = tx.QueryRowContext(ctx, `INSERT INTO shares(name, dataset, folder_path, folder_source, folder_inode, comment, time_machine, tm_quota, guest, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, unixepoch(), unixepoch()) RETURNING id`,
				sh.Name, sh.Dataset, sh.FolderPath, sh.FolderSource, sh.FolderInode, sh.Comment, sh.TimeMachine, sh.TMQuota, sh.Guest).Scan(&id)
		} else {
			var res sql.Result
			res, err = tx.ExecContext(ctx, `UPDATE shares SET name = ?, dataset = ?, folder_path = ?, folder_source = ?, folder_inode = ?, comment = ?, time_machine = ?, tm_quota = ?,
				guest = ?, updated_at = unixepoch() WHERE id = ?`,
				sh.Name, sh.Dataset, sh.FolderPath, sh.FolderSource, sh.FolderInode, sh.Comment, sh.TimeMachine, sh.TMQuota, sh.Guest, id)
			if err == nil {
				if n, _ := res.RowsAffected(); n != 1 {
					return ErrNotFound
				}
			}
		}
		if isUnique(err) {
			return ErrExists
		}
		if err != nil {
			return err
		}
		return setAccess(ctx, tx, id, sh.Access)
	})
	if err != nil {
		return Share{}, err
	}
	return s.ShareByID(ctx, id)
}

// DeleteShare löscht eine Freigabe (die Daten bleiben).
func (s *Store) DeleteShare(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM shares WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

// --- Schnappschuss-Regeln --------------------------------------------------

// SnapshotPolicy legt fest, wie viele automatische Schnappschüsse bleiben.
type SnapshotPolicy struct {
	Dataset string `json:"dataset"`
	Enabled bool   `json:"enabled"`
	Hourly  int    `json:"hourly"`
	Daily   int    `json:"daily"`
	Weekly  int    `json:"weekly"`
	Monthly int    `json:"monthly"`
}

// ListPolicies liefert alle Regeln.
func (s *Store) ListPolicies(ctx context.Context) ([]SnapshotPolicy, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT dataset, enabled, hourly, daily, weekly, monthly FROM snapshot_policies ORDER BY dataset")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SnapshotPolicy{}
	for rows.Next() {
		var p SnapshotPolicy
		if err := rows.Scan(&p.Dataset, &p.Enabled, &p.Hourly, &p.Daily, &p.Weekly, &p.Monthly); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetPolicy speichert eine Regel (anlegen oder ersetzen).
func (s *Store) SetPolicy(ctx context.Context, p SnapshotPolicy) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO snapshot_policies(dataset, enabled, hourly, daily, weekly, monthly, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, unixepoch())
		ON CONFLICT(dataset) DO UPDATE SET enabled = excluded.enabled, hourly = excluded.hourly, daily = excluded.daily,
		weekly = excluded.weekly, monthly = excluded.monthly, updated_at = excluded.updated_at`,
		p.Dataset, p.Enabled, p.Hourly, p.Daily, p.Weekly, p.Monthly)
	return err
}

// DeletePoliciesUnder entfernt die Regeln eines Ordners und aller Unterordner.
func (s *Store) DeletePoliciesUnder(ctx context.Context, dataset string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM snapshot_policies WHERE dataset = ? OR substr(dataset, 1, ?) = ?",
		dataset, len(dataset)+1, dataset+"/")
	return err
}

// --- Benachrichtigungen ----------------------------------------------------

// Channel ist ein Benachrichtigungsweg. Secret ist verschlüsselt (siehe notify).
type Channel struct {
	ID        int64             `json:"id"`
	Kind      string            `json:"kind"`
	Name      string            `json:"name"`
	MinLevel  string            `json:"minLevel"`
	Enabled   bool              `json:"enabled"`
	Config    map[string]string `json:"config"`
	Secret    string            `json:"-"`
	LastError string            `json:"lastError,omitempty"`
	CreatedAt int64             `json:"-"`
	// Categories schränkt die Themen ein; leer = alle (Altbestand).
	Categories []string `json:"categories,omitempty"`
}

// Die Themen liegen als reservierter Schlüssel in der Konfiguration. Ein
// Unterstrich am Anfang ist in keiner Kanalart als Eingabe erlaubt.
const channelCategories = "_categories"

const channelCols = "id, kind, name, min_level, enabled, config, secret, last_error, created_at"

func scanChannel(row interface{ Scan(...any) error }) (Channel, error) {
	var c Channel
	var cfg string
	err := row.Scan(&c.ID, &c.Kind, &c.Name, &c.MinLevel, &c.Enabled, &cfg, &c.Secret, &c.LastError, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Channel{}, ErrNotFound
	}
	if err != nil {
		return Channel{}, err
	}
	c.Config = map[string]string{}
	if err := json.Unmarshal([]byte(cfg), &c.Config); err != nil {
		return Channel{}, err
	}
	if v := c.Config[channelCategories]; v != "" {
		c.Categories = strings.Split(v, ",")
	}
	delete(c.Config, channelCategories)
	return c, nil
}

// ListChannels liefert alle Benachrichtigungswege.
func (s *Store) ListChannels(ctx context.Context) ([]Channel, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+channelCols+" FROM notify_channels ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Channel{}
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ChannelByID sucht einen Benachrichtigungsweg.
func (s *Store) ChannelByID(ctx context.Context, id int64) (Channel, error) {
	return scanChannel(s.db.QueryRowContext(ctx, "SELECT "+channelCols+" FROM notify_channels WHERE id = ?", id))
}

// SaveChannel legt einen Weg an (ID 0) oder ändert ihn.
func (s *Store) SaveChannel(ctx context.Context, c Channel) (Channel, error) {
	stored := make(map[string]string, len(c.Config)+1)
	for k, v := range c.Config {
		stored[k] = v
	}
	delete(stored, channelCategories)
	if len(c.Categories) > 0 {
		stored[channelCategories] = strings.Join(c.Categories, ",")
	}
	cfg, err := json.Marshal(stored)
	if err != nil {
		return Channel{}, err
	}
	if c.ID == 0 {
		return scanChannel(s.db.QueryRowContext(ctx, `INSERT INTO notify_channels(kind, name, min_level, enabled, config, secret, created_at)
			VALUES (?, ?, ?, ?, ?, ?, unixepoch()) RETURNING `+channelCols, c.Kind, c.Name, c.MinLevel, c.Enabled, string(cfg), c.Secret))
	}
	return scanChannel(s.db.QueryRowContext(ctx, `UPDATE notify_channels SET kind = ?, name = ?, min_level = ?, enabled = ?,
		config = ?, secret = ?, last_error = '' WHERE id = ? RETURNING `+channelCols,
		c.Kind, c.Name, c.MinLevel, c.Enabled, string(cfg), c.Secret, c.ID))
}

// DeleteChannel löscht einen Weg.
func (s *Store) DeleteChannel(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM notify_channels WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

// SetChannelError merkt sich den letzten Zustellfehler (leer = ok).
func (s *Store) SetChannelError(ctx context.Context, id int64, msg string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE notify_channels SET last_error = ? WHERE id = ?", msg, id)
	return err
}

// Notification ist eine gespeicherte Meldung.
type Notification struct {
	ID      int64  `json:"id"`
	At      int64  `json:"at"`
	Level   string `json:"level"`
	Title   string `json:"title"`
	Message string `json:"message"`
	Source  string `json:"source"`
}

// notificationKeep: so viele Meldungen bleiben gespeichert.
const notificationKeep = 1000

// AddNotification speichert eine Meldung und räumt alte auf.
func (s *Store) AddNotification(ctx context.Context, n Notification) (Notification, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `INSERT INTO notifications(at, level, title, message, source)
			VALUES (unixepoch(), ?, ?, ?, ?) RETURNING id, at`, n.Level, n.Title, n.Message, n.Source).Scan(&n.ID, &n.At); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM notifications WHERE id <= ?", n.ID-notificationKeep)
		return err
	})
	return n, err
}

// ListNotifications liefert die neuesten Meldungen zuerst.
func (s *Store) ListNotifications(ctx context.Context, limit int) ([]Notification, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, at, level, title, message, source FROM notifications ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.At, &n.Level, &n.Title, &n.Message, &n.Source); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// --- Apps ------------------------------------------------------------------

// App ist eine installierte App (Docker Compose).
type App struct {
	ID        string            `json:"id"`
	CatalogID string            `json:"catalogId"`
	Name      string            `json:"name"`
	Custom    bool              `json:"custom"`
	Pool      string            `json:"pool"`
	Dataset   string            `json:"dataset"`
	Ports     map[string]int    `json:"ports"`
	Settings  map[string]string `json:"-"`
	Version   string            `json:"version"`
	State     string            `json:"state"`
	Message   string            `json:"message"`
	CreatedAt int64             `json:"createdAt"`
}

const appCols = "id, catalog_id, name, custom, pool, dataset, ports, settings, version, state, message, created_at"

func scanApp(row interface{ Scan(...any) error }) (App, error) {
	var a App
	var ports, settings string
	err := row.Scan(&a.ID, &a.CatalogID, &a.Name, &a.Custom, &a.Pool, &a.Dataset, &ports, &settings, &a.Version, &a.State, &a.Message, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return App{}, ErrNotFound
	}
	if err != nil {
		return App{}, err
	}
	a.Ports, a.Settings = map[string]int{}, map[string]string{}
	if err := json.Unmarshal([]byte(ports), &a.Ports); err != nil {
		return App{}, err
	}
	if err := json.Unmarshal([]byte(settings), &a.Settings); err != nil {
		return App{}, err
	}
	return a, nil
}

// ListApps liefert alle Apps.
func (s *Store) ListApps(ctx context.Context) ([]App, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+appCols+" FROM apps ORDER BY name COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []App{}
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AppByID sucht eine App.
func (s *Store) AppByID(ctx context.Context, id string) (App, error) {
	return scanApp(s.db.QueryRowContext(ctx, "SELECT "+appCols+" FROM apps WHERE id = ?", id))
}

// CreateApp legt eine App an (ErrExists, wenn die ID vergeben ist).
func (s *Store) CreateApp(ctx context.Context, a App) (App, error) {
	ports, _ := json.Marshal(a.Ports)
	settings, _ := json.Marshal(a.Settings)
	out, err := scanApp(s.db.QueryRowContext(ctx, `INSERT INTO apps(id, catalog_id, name, custom, pool, dataset, ports, settings, version,
		state, message, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, unixepoch(), unixepoch()) RETURNING `+appCols,
		a.ID, a.CatalogID, a.Name, a.Custom, a.Pool, a.Dataset, string(ports), string(settings), a.Version, a.State, a.Message))
	if isUnique(err) {
		return App{}, ErrExists
	}
	return out, err
}

// SetAppState setzt Zustand und Meldung einer App.
func (s *Store) SetAppState(ctx context.Context, id, state, msg string) error {
	res, err := s.db.ExecContext(ctx, "UPDATE apps SET state = ?, message = ?, updated_at = unixepoch() WHERE id = ?", state, msg, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

// SetAppVersion merkt sich die installierte Version.
func (s *Store) SetAppVersion(ctx context.Context, id, version string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE apps SET version = ?, updated_at = unixepoch() WHERE id = ?", version, id)
	return err
}

// UpdateAppPorts speichert die Ports einer App.
func (s *Store) UpdateAppPorts(ctx context.Context, id string, ports map[string]int) error {
	raw, err := json.Marshal(ports)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE apps SET ports = ?, updated_at = unixepoch() WHERE id = ?", string(raw), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

// UpdateAppSettings speichert Ports und Einstellungen einer App.
func (s *Store) UpdateAppSettings(ctx context.Context, id string, ports map[string]int, settings map[string]string) error {
	rawPorts, err := json.Marshal(ports)
	if err != nil {
		return err
	}
	rawSettings, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE apps SET ports = ?, settings = ?, updated_at = unixepoch() WHERE id = ?",
		string(rawPorts), string(rawSettings), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

// SetAppCustom macht aus einer Katalog-App eine eigene App (oder umgekehrt beim Rückbau).
func (s *Store) SetAppCustom(ctx context.Context, id string, custom bool, version string) error {
	res, err := s.db.ExecContext(ctx, "UPDATE apps SET custom = ?, version = ?, updated_at = unixepoch() WHERE id = ?", custom, version, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

// DeleteApp entfernt den Eintrag einer App.
func (s *Store) DeleteApp(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM apps WHERE id = ?", id)
	return err
}
