package files

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"oraos/internal/auth"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

// MaxLinks begrenzt die gleichzeitig gültigen Freigabelinks.
const MaxLinks = 100

// MaxLinkAge ist die längste Laufzeit eines Freigabelinks.
const MaxLinkAge = 365 * 24 * time.Hour

const linksKey = "files.links"

// Link ist ein öffentlicher Freigabelink auf genau eine Datei, wie ihn die
// Verwaltung sieht. Der geheime Teil steht nicht darin.
type Link struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Name      string `json:"name"`
	Password  bool   `json:"password"`
	CreatedAt string `json:"createdAt"`
	ExpiresAt string `json:"expiresAt"`
	CreatedBy string `json:"createdBy"`
	// Active ist falsch, wenn der Link gerade nichts liefert (Datei fehlt oder
	// wurde ersetzt, Ersteller ist kein Administrator mehr); Problem sagt warum.
	Active  bool   `json:"active"`
	Problem string `json:"problem,omitempty"`
}

// storedLink steht in den Einstellungen. Vom Geheimnis gibt es nur den Hash:
// Wer die Datenbank liest, kann daraus keinen Link bauen.
type storedLink struct {
	ID       string `json:"id"`
	Hash     string `json:"hash"`
	Path     string `json:"path"`
	Real     string `json:"real"`
	Password string `json:"password,omitempty"`
	UserID   int64  `json:"userId"`
	UserName string `json:"userName"`
	Created  int64  `json:"created"`
	Expires  int64  `json:"expires"`
}

// SharedFile ist die Datei hinter einem gültigen Freigabelink.
type SharedFile struct {
	*os.File
	LinkID    string
	Info      fs.FileInfo
	ExpiresAt time.Time
}

func linkNotFound() error {
	return svc.NotFound("link_not_found", "Dieser Link ist ungültig, abgelaufen oder wurde zurückgezogen.")
}

func linkAdmin(a plans.Actor) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Dafür brauchst du Administratorrechte.")
	}
	return nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// CreateLink gibt eine Datei öffentlich frei. Das zurückgegebene Geheimnis
// lässt sich später nicht mehr anzeigen.
func (s *Service) CreateLink(ctx context.Context, a plans.Actor, p, password string, expires time.Time) (Link, string, error) {
	if err := linkAdmin(a); err != nil {
		return Link{}, "", err
	}
	now := s.now()
	if !expires.After(now.Add(time.Minute)) || expires.After(now.Add(MaxLinkAge)) {
		return Link{}, "", svc.Bad("link_expiry", "Das Ablaufdatum muss in der Zukunft und höchstens ein Jahr entfernt liegen.")
	}
	f, _, err := s.Open(withSystemFiles(ctx), p)
	if err != nil {
		return Link{}, "", err
	}
	real := realDir(f, "")
	f.Close()
	if real == "" {
		return Link{}, "", svc.Internal("Die Datei konnte nicht freigegeben werden.", errors.New("tatsächlicher Pfad unbekannt"))
	}
	l := storedLink{
		Path: path.Clean(p), Real: real, UserID: a.UserID, UserName: a.UserName,
		Created: now.Unix(), Expires: expires.Unix(),
	}
	if password != "" {
		if err := auth.CheckPassword(password); err != nil {
			return Link{}, "", svc.Bad("weak_password", err.Error())
		}
		s.linkHash.Lock()
		l.Password, err = auth.HashPassword(password)
		s.linkHash.Unlock()
		if err != nil {
			return Link{}, "", svc.Internal("", err)
		}
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return Link{}, "", svc.Internal("", err)
	}
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	l.Hash = hashToken(token)
	l.ID = l.Hash[:16]

	s.linkMu.Lock()
	links, err := s.links(ctx)
	if err == nil && len(links) >= MaxLinks {
		err = svc.Conflict("link_limit", fmt.Sprintf("Es gibt schon %d Freigabelinks. Ziehe zuerst einen zurück.", MaxLinks))
	}
	if err == nil {
		err = s.saveLinks(ctx, append(links, l))
	}
	s.linkMu.Unlock()
	s.audit(ctx, a, "files.link_create", err, map[string]any{
		"id": l.ID, "path": l.Path, "password": l.Password != "", "expiresAt": rfc3339(l.Expires),
	})
	if err != nil {
		return Link{}, "", mapErr(err)
	}
	return l.view(""), token, nil
}

// Links listet die gültigen Freigabelinks, die neuesten zuerst.
func (s *Service) Links(ctx context.Context) ([]Link, error) {
	s.linkMu.Lock()
	links, err := s.links(ctx)
	s.linkMu.Unlock()
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]Link, 0, len(links))
	for _, l := range slices.Backward(links) {
		problem := ""
		if f, err := s.openShared(ctx, l); err == nil {
			f.Close()
		} else {
			problem = "Der Link ist gerade nicht nutzbar."
			var se *svc.Error
			if errors.As(err, &se) && se.Message != "" {
				problem = se.Message
			}
		}
		out = append(out, l.view(problem))
	}
	return out, nil
}

// RevokeLink zieht einen Freigabelink zurück; er gilt ab sofort nicht mehr.
func (s *Service) RevokeLink(ctx context.Context, a plans.Actor, id string) error {
	if err := linkAdmin(a); err != nil {
		return err
	}
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	links, err := s.links(ctx)
	if err != nil {
		return mapErr(err)
	}
	i := slices.IndexFunc(links, func(l storedLink) bool { return l.ID == id })
	if i < 0 {
		return svc.NotFound("link_not_found", "Diesen Freigabelink gibt es nicht mehr.")
	}
	p := links[i].Path
	err = s.saveLinks(ctx, slices.Delete(links, i, i+1))
	s.audit(ctx, a, "files.link_revoke", err, map[string]any{"id": id, "path": p})
	return mapErr(err)
}

// LinkID liefert zu einem Geheimnis die Kennung eines gültigen Links, z. B.
// um Versuche je Link zu begrenzen.
func (s *Service) LinkID(ctx context.Context, token string) (string, error) {
	l, err := s.findLink(ctx, token)
	return l.ID, err
}

// OpenLink prüft Geheimnis und Passwort und öffnet die freigegebene Datei.
func (s *Service) OpenLink(ctx context.Context, token, password string) (*SharedFile, error) {
	l, err := s.findLink(ctx, token)
	if err != nil {
		return nil, err
	}
	if l.Password != "" {
		if password == "" {
			return nil, svc.Forbidden("link_password_required", "Dieser Link ist mit einem Passwort geschützt.")
		}
		// Argon2id braucht viel Speicher: von außen nie mehrere auf einmal.
		s.linkHash.Lock()
		ok, _, err := auth.VerifyPassword(l.Password, password)
		s.linkHash.Unlock()
		if err != nil {
			return nil, svc.Internal("", err)
		}
		if !ok {
			return nil, svc.Forbidden("link_password_wrong", "Das Passwort stimmt nicht.")
		}
	}
	return s.openShared(ctx, l)
}

// LinkActive sagt, ob ein Link noch gilt (für laufende Downloads).
func (s *Service) LinkActive(ctx context.Context, id string) bool {
	s.linkMu.Lock()
	links, err := s.links(ctx)
	s.linkMu.Unlock()
	if err != nil {
		return false
	}
	i := slices.IndexFunc(links, func(l storedLink) bool { return l.ID == id })
	return i >= 0 && s.linkOwner(ctx, links[i]) == nil
}

// AuditLink vermerkt einen Download über einen Freigabelink.
func (s *Service) AuditLink(ctx context.Context, f *SharedFile, ip string) {
	s.audit(ctx, svc.System, "files.link_download", nil, map[string]any{
		"id": f.LinkID, "name": f.Info.Name(), "bytes": f.Info.Size(), "ip": ip,
	})
}

func (s *Service) findLink(ctx context.Context, token string) (storedLink, error) {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return storedLink{}, linkNotFound()
	}
	s.linkMu.Lock()
	links, err := s.links(ctx)
	s.linkMu.Unlock()
	if err != nil {
		return storedLink{}, mapErr(err)
	}
	hash := []byte(hashToken(token))
	for _, l := range links {
		if subtle.ConstantTimeCompare([]byte(l.Hash), hash) == 1 {
			if s.linkOwner(ctx, l) != nil {
				return storedLink{}, linkNotFound()
			}
			return l, nil
		}
	}
	return storedLink{}, linkNotFound()
}

// linkOwner: Ein Link kann nie mehr, als sein Ersteller gerade darf.
func (s *Service) linkOwner(ctx context.Context, l storedLink) error {
	u, err := s.Store.UserByID(ctx, l.UserID)
	if err != nil || !u.IsAdmin() || u.Name != l.UserName {
		return svc.Forbidden("link_owner", "Das Konto, das den Link erstellt hat, ist kein aktiver Administrator mehr.")
	}
	return nil
}

func (s *Service) openShared(ctx context.Context, l storedLink) (*SharedFile, error) {
	if err := s.linkOwner(ctx, l); err != nil {
		return nil, err
	}
	f, fi, err := s.Open(withSystemFiles(ctx), l.Path)
	if err != nil {
		var se *svc.Error
		if errors.As(err, &se) && se.Code == "folder_offline" {
			return nil, err
		}
		return nil, svc.NotFound("link_file", "Die freigegebene Datei ist nicht (mehr) da.")
	}
	// Wer in den Ordner schreiben darf, könnte die Datei gegen einen Link auf
	// eine fremde tauschen. Der Pfad auf dem Rechner muss derselbe sein.
	if realDir(f, "") != l.Real {
		f.Close()
		return nil, svc.NotFound("link_file", "Die freigegebene Datei liegt nicht mehr am ursprünglichen Ort.")
	}
	return &SharedFile{File: f, LinkID: l.ID, Info: fi, ExpiresAt: time.Unix(l.Expires, 0)}, nil
}

// links liest die gespeicherten Links ohne abgelaufene (linkMu gehalten).
func (s *Service) links(ctx context.Context) ([]storedLink, error) {
	if s.Store == nil {
		return nil, svc.Unavailable("links_unavailable", "Freigabelinks sind gerade nicht verfügbar.", nil)
	}
	raw, ok, err := s.Store.Setting(ctx, linksKey)
	if err != nil || !ok || raw == "" {
		return nil, err
	}
	var links []storedLink
	if err := json.Unmarshal([]byte(raw), &links); err != nil {
		return nil, fmt.Errorf("Freigabelinks nicht lesbar: %w", err)
	}
	now := s.now().Unix()
	return slices.DeleteFunc(links, func(l storedLink) bool { return l.Expires <= now }), nil
}

func (s *Service) saveLinks(ctx context.Context, links []storedLink) error {
	raw, err := json.Marshal(links)
	if err != nil {
		return err
	}
	return s.Store.SetSetting(ctx, linksKey, string(raw))
}

func (l storedLink) view(problem string) Link {
	return Link{
		ID: l.ID, Path: l.Path, Name: path.Base(l.Path), Password: l.Password != "",
		CreatedAt: rfc3339(l.Created), ExpiresAt: rfc3339(l.Expires), CreatedBy: l.UserName,
		Active: problem == "", Problem: strings.TrimSpace(problem),
	}
}

func rfc3339(sec int64) string { return time.Unix(sec, 0).UTC().Format(time.RFC3339) }
