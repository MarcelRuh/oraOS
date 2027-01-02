package installer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"oraos/internal/accounts"
	"oraos/internal/auth"
	"oraos/internal/config"
	"oraos/internal/store"
)

// installWebAdmin läuft nur beim Einrichten des frisch formatierten Ziels.
// Die Webanmeldung braucht weder eine vorab geöffnete Sitzung noch einen
// Einrichtungscode. Nur der Passwort-Hash landet in der Datenbank.
func (in *Installer) installWebAdmin(ctx context.Context, name, password string) (err error) {
	dir := in.path(config.Default().DataDir)
	if !filepath.IsAbs(in.env.Root) || filepath.Clean(in.env.Root) == "/" {
		return errors.New("ungültiges Installationsziel")
	}
	root, err := os.OpenRoot(in.env.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	rel, err := filepath.Rel(in.env.Root, dir)
	if err != nil {
		return err
	}
	if err := root.MkdirAll(rel, 0700); err != nil {
		return err
	}
	// Eine vorhandene Datenbank niemals migrieren oder um einen Admin ergänzen.
	file, err := root.OpenFile(filepath.Join(rel, store.FileName), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	st, err := store.Open(ctx, dir, nil)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()

	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	user, err := st.CreateUser(ctx, name, hash, store.RoleAdmin)
	if err != nil {
		return err
	}
	// Beim ersten erfolgreichen Login steht das Passwort für Samba bereit.
	names, _ := json.Marshal([]string{name})
	if err := st.SetSettings(ctx, map[string]string{
		accounts.SettingISOConsole: name,
		accounts.SettingResync:     string(names),
	}); err != nil {
		return err
	}
	detail, _ := json.Marshal(map[string]string{"name": name, "source": "iso"})
	_, err = st.AppendAudit(ctx, store.AuditEntry{UserID: user.ID, UserName: name, Action: "auth.setup", Event: "admin_created", Detail: detail})
	return err
}
