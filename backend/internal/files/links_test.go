package files

import (
	"context"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
)

const linkPassword = "ein langes Passwort"

func newLinkEnv(t *testing.T) (*env, plans.Actor) {
	t.Helper()
	e := newEnv(t)
	st, err := store.Open(t.Context(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var a plans.Actor
	for _, name := range []string{"admin", "zweite"} {
		u, err := st.CreateUser(t.Context(), name, "x", store.RoleAdmin)
		if err != nil {
			t.Fatal(err)
		}
		a = plans.Actor{UserID: u.ID, UserName: u.Name, Admin: true}
	}
	e.s.Store = st
	write(t, filepath.Join(e.tank, "bild.png"), "Inhalt")
	return e, a
}

func TestLinkLifecycle(t *testing.T) {
	e, a := newLinkEnv(t)
	ctx := t.Context()
	now := time.Now()
	e.s.Now = func() time.Time { return now }
	l, token, err := e.s.CreateLink(ctx, a, "/tank/bild.png", linkPassword, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := e.s.Store.Setting(ctx, linksKey)
	if err != nil || strings.Contains(raw, token) || strings.Contains(raw, linkPassword) {
		t.Fatalf("Geheimnis gespeichert (%v): %s", err, raw)
	}
	if list, err := e.s.Links(ctx); err != nil || len(list) != 1 || !list[0].Active || !list[0].Password || list[0].ID != l.ID {
		t.Fatalf("Liste %+v %v", list, err)
	}
	for pw, want := range map[string]string{"": "link_password_required", "falsch": "link_password_wrong"} {
		if _, err := e.s.OpenLink(ctx, token, pw); code(err) != want {
			t.Errorf("Passwort %q: %v", pw, err)
		}
	}
	for _, bad := range []string{"", "x", l.ID, base64.RawURLEncoding.EncodeToString(make([]byte, 32)), token + "="} {
		if _, err := e.s.OpenLink(ctx, bad, linkPassword); code(err) != "link_not_found" {
			t.Errorf("Geheimnis %q: %v", bad, err)
		}
	}
	f, err := e.s.OpenLink(ctx, token, linkPassword)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if b, _ := io.ReadAll(f); string(b) != "Inhalt" || f.LinkID != l.ID || !e.s.LinkActive(ctx, l.ID) {
		t.Fatalf("Datei %q %+v", b, f)
	}

	now = now.Add(time.Hour)
	if _, err := e.s.OpenLink(ctx, token, linkPassword); code(err) != "link_not_found" || e.s.LinkActive(ctx, l.ID) {
		t.Errorf("abgelaufener Link: %v", err)
	}
	l, token, err = e.s.CreateLink(ctx, a, "/tank/bild.png", "", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := e.s.Links(ctx); len(list) != 1 {
		t.Errorf("abgelaufener Link noch da: %+v", list)
	}
	if err := e.s.RevokeLink(ctx, a, l.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.OpenLink(ctx, token, ""); code(err) != "link_not_found" || e.s.LinkActive(ctx, l.ID) {
		t.Errorf("zurückgezogener Link: %v", err)
	}
	if err := e.s.RevokeLink(ctx, a, l.ID); code(err) != "link_not_found" {
		t.Errorf("zweimal zurückgezogen: %v", err)
	}
}

func TestCreateLinkRejects(t *testing.T) {
	e, a := newLinkEnv(t)
	now := time.Now()
	soon := now.Add(time.Hour)
	if err := os.Symlink(filepath.Join(e.outside, "secret.txt"), filepath.Join(e.tank, "raus.txt")); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		a        plans.Actor
		path, pw string
		expires  time.Time
		code     string
	}{
		"kein Admin":        {plans.Actor{UserID: a.UserID, UserName: a.UserName}, "/tank/bild.png", "", soon, "forbidden"},
		"ohne Ablauf":       {a, "/tank/bild.png", "", time.Time{}, "link_expiry"},
		"abgelaufen":        {a, "/tank/bild.png", "", now, "link_expiry"},
		"zu lange":          {a, "/tank/bild.png", "", now.Add(MaxLinkAge + time.Hour), "link_expiry"},
		"kurzes Passwort":   {a, "/tank/bild.png", "kurz", soon, "weak_password"},
		"Ordner":            {a, "/tank/media", "", soon, "not_a_file"},
		"fehlt":             {a, "/tank/fehlt", "", soon, "path_not_found"},
		"nicht freigegeben": {a, "/etc/passwd", "", soon, "path_not_found"},
		"Papierkorb":        {a, "/tank/" + TrashDir + "/x", "", soon, "path_not_found"},
		"Link nach außen":   {a, "/tank/raus.txt", "", soon, "outside_root"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, token, err := e.s.CreateLink(t.Context(), tc.a, tc.path, tc.pw, tc.expires); code(err) != tc.code || token != "" {
				t.Errorf("Fehler %v, erwartet %q", err, tc.code)
			}
		})
	}
	if list, err := e.s.Links(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("trotzdem angelegt: %+v %v", list, err)
	}
}

// Ein Link darf nie mehr liefern als die Datei, die freigegeben wurde.
func TestLinkNoEscalation(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(t *testing.T, e *env, a plans.Actor)
		code   string
	}{
		"anderer Inhalt am selben Ort": {func(t *testing.T, e *env, _ plans.Actor) {
			write(t, filepath.Join(e.tank, "neu"), "neu")
			rename(t, filepath.Join(e.tank, "neu"), filepath.Join(e.tank, "bild.png"))
		}, ""},
		"gegen Link getauscht": {func(t *testing.T, e *env, _ plans.Actor) {
			write(t, filepath.Join(e.tank, "media", "geheim"), "geheim")
			swap(t, "media/geheim", filepath.Join(e.tank, "bild.png"))
		}, "link_file"},
		"gegen Link nach außen getauscht": {func(t *testing.T, e *env, _ plans.Actor) {
			swap(t, filepath.Join(e.outside, "secret.txt"), filepath.Join(e.tank, "bild.png"))
		}, "link_file"},
		"gelöscht": {func(t *testing.T, e *env, _ plans.Actor) {
			if err := os.Remove(filepath.Join(e.tank, "bild.png")); err != nil {
				t.Fatal(err)
			}
		}, "link_file"},
		"Ersteller gesperrt": {func(t *testing.T, e *env, a plans.Actor) {
			if err := e.s.Store.SetUserDisabled(t.Context(), a.UserID, true); err != nil {
				t.Fatal(err)
			}
		}, "link_not_found"},
		"Ersteller kein Admin mehr": {func(t *testing.T, e *env, a plans.Actor) {
			role := store.RoleUser
			if _, err := e.s.Store.UpdateUser(t.Context(), a.UserID, &role, nil); err != nil {
				t.Fatal(err)
			}
		}, "link_not_found"},
		"Ersteller gelöscht": {func(t *testing.T, e *env, a plans.Actor) {
			if err := e.s.Store.DeleteUser(t.Context(), a.UserID); err != nil {
				t.Fatal(err)
			}
		}, "link_not_found"},
	} {
		t.Run(name, func(t *testing.T) {
			e, a := newLinkEnv(t)
			l, token, err := e.s.CreateLink(t.Context(), a, "/tank/bild.png", "", time.Now().Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			tc.change(t, e, a)
			f, err := e.s.OpenLink(t.Context(), token, "")
			if code(err) != tc.code {
				t.Errorf("Fehler %v, erwartet %q", err, tc.code)
			}
			if err == nil {
				f.Close()
			}
			list, err := e.s.Links(t.Context())
			if err != nil || len(list) != 1 || list[0].Active != (tc.code == "") {
				t.Errorf("Liste %+v %v", list, err)
			}
			if active := e.s.LinkActive(t.Context(), l.ID); active != (tc.code != "link_not_found") {
				t.Errorf("LinkActive = %v", active)
			}
		})
	}
}

func TestLinkLimit(t *testing.T) {
	e, a := newLinkEnv(t)
	links := make([]storedLink, MaxLinks)
	for i := range links {
		links[i].Expires = time.Now().Add(time.Hour).Unix()
	}
	if err := e.s.saveLinks(t.Context(), links); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.CreateLink(t.Context(), a, "/tank/bild.png", "", time.Now().Add(time.Hour)); code(err) != "link_limit" {
		t.Errorf("Fehler %v", err)
	}
	// Eine unlesbare Liste darf nicht überschrieben werden.
	if err := e.s.Store.SetSetting(t.Context(), linksKey, "{"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.CreateLink(context.Background(), a, "/tank/bild.png", "", time.Now().Add(time.Hour)); err == nil {
		t.Error("unlesbare Liste überschrieben")
	}
}

func rename(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func swap(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}
