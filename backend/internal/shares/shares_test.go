package shares

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oraos/internal/fakesys"
	"oraos/internal/plans"
	"oraos/internal/storage"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

func status(err error) int {
	var se *svc.Error
	if errors.As(err, &se) {
		return se.Status
	}
	return 0
}

type env struct {
	s                *Service
	fs               *fakesys.System
	admin, ben, carl plans.Actor
	family           store.Group
	conf             string
}

func setup(t *testing.T) env {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	fs := fakesys.New()
	b, _ := sysexec.ParseByID(fs.Disk("/dev/sdb").ByID())
	c, _ := sysexec.ParseByID(fs.Disk("/dev/sdc").ByID())
	cmd, err := sysexec.ZpoolCreate("tank", []sysexec.Vdev{{Kind: sysexec.VdevMirror, Disks: []sysexec.ByID{b, c}}}, sysexec.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pctx := sysexec.WithPermit(ctx, sysexec.Permit{PlanID: "test", Op: "pool.create",
		Check: func(context.Context, sysexec.Cmd) error { return nil }})
	if _, err := fs.Run(pctx, cmd); err != nil {
		t.Fatal(err)
	}
	mk := func(name, role string) plans.Actor {
		u, err := st.CreateUser(ctx, name, "x", role)
		if err != nil {
			t.Fatal(err)
		}
		return plans.Actor{UserID: u.ID, UserName: u.Name, IP: "127.0.0.1", Admin: role == store.RoleAdmin}
	}
	e := env{fs: fs, admin: mk("anna", store.RoleAdmin), ben: mk("ben", store.RoleUser), carl: mk("carl", store.RoleUser)}
	e.family, err = st.CreateGroup(ctx, "familie", []int64{e.ben.UserID})
	if err != nil {
		t.Fatal(err)
	}
	e.conf = filepath.Join(t.TempDir(), "oraos-shares.conf")
	sto := &storage.Service{Store: st, Run: fs, Disks: fs.Scanner(false), Now: time.Now}
	e.s = &Service{Store: st, Run: fs, Storage: sto, ConfPath: e.conf,
		Hostname: func() string { return "nas" }, Prepare: func(string) error { return nil }}
	t.Cleanup(func() {
		if _, err := st.VerifyAudit(context.Background()); err != nil {
			t.Errorf("Audit-Kette: %v", err)
		}
	})
	return e
}

func readConf(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestShareLifecycle(t *testing.T) {
	e := setup(t)
	ctx := context.Background()

	bad := []Input{
		{Name: "global", Dataset: "tank/x"},
		{Name: "a/b", Dataset: "tank/x"},
		{Name: "ok", Dataset: "tank/x", Comment: "100%"},
		{Name: "ok", Dataset: "tank/x", Comment: "zeile\nzwei"},
		{Name: "ok", Dataset: "../etc"},
		{Name: "ok", Dataset: "tank"},
		{Name: "ok", Dataset: "tank/x", Access: []store.ShareAccess{{Kind: "user", ID: 999, Level: "read"}}},
		{Name: "ok", Dataset: "tank/x", Access: []store.ShareAccess{{Kind: "everyone", Level: "admin"}}},
	}
	for i, in := range bad {
		if _, err := e.s.Save(ctx, e.admin, 0, in); status(err) != http.StatusBadRequest {
			t.Errorf("Fall %d: erwartet 400, bekam %v", i, err)
		}
	}

	fotos, err := e.s.Save(ctx, e.admin, 0, Input{Name: "Fotos", Dataset: "tank/fotos", Comment: "Urlaub",
		Access: []store.ShareAccess{{Kind: "group", ID: e.family.ID, Level: "write"}, {Kind: "user", ID: e.carl.UserID, Level: "read"}}})
	if err != nil {
		t.Fatal(err)
	}
	if fotos.URL != "smb://nas.local/Fotos" || fotos.WindowsPath != `\\nas\Fotos` || fotos.Path == "" {
		t.Fatalf("Freigabe: %+v", fotos)
	}
	if _, err := e.s.Storage.Dataset(ctx, "tank/fotos"); err != nil {
		t.Fatalf("Ordner nicht angelegt: %v", err)
	}
	if _, err := e.s.Save(ctx, e.admin, 0, Input{Name: "fotos", Dataset: "tank/fotos"}); status(err) != http.StatusConflict {
		t.Fatalf("Name doppelt (Groß/klein): %v", err)
	}
	tm, err := e.s.Save(ctx, e.admin, 0, Input{Name: "Time Machine", Dataset: "tank/timemachine", TimeMachine: true,
		TimeMachineQuotaBytes: 500 << 30, Access: []store.ShareAccess{{Kind: "everyone", Level: "write"}}})
	if err != nil {
		t.Fatal(err)
	}
	if tm.URL != "smb://nas.local/Time%20Machine" {
		t.Fatalf("URL: %s", tm.URL)
	}
	if _, err := e.s.Save(ctx, e.admin, 0, Input{Name: "Gast", Dataset: "tank/gast", Guest: true}); err != nil {
		t.Fatal(err)
	}

	conf := readConf(t, e.conf)
	for _, want := range []string{
		"[Fotos]\n", "comment = Urlaub", "valid users = anna ben carl", "write list = anna ben\n",
		"force user = oraos-share", "directory mask = 2770",
		"[Time Machine]\n", "fruit:time machine = yes", "fruit:time machine max size = 512000M",
		"write list = anna ben carl\n",
		"[Gast]\n", "guest ok = yes",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("Konfiguration ohne %q:\n%s", want, conf)
		}
	}
	// „Alle“ bekommt eine feste Liste (nur aktive oraOS-Konten), Gast keine.
	if strings.Count(conf, "valid users") != 2 {
		t.Errorf("valid users falsch:\n%s", conf)
	}
	if tmSec := section(conf, "Time Machine"); !strings.Contains(tmSec, "valid users = anna ben carl\n") {
		t.Errorf("„Alle“ ohne feste Liste:\n%s", tmSec)
	}
	if gastSec := section(conf, "Gast"); gastSec == "" || strings.Contains(gastSec, "valid users") {
		t.Errorf("Gast-Freigabe mit valid users:\n%s", gastSec)
	}
	reloads := 0
	for _, c := range e.fs.Calls() {
		if strings.HasPrefix(c, "smbcontrol") {
			reloads++
		}
	}
	if reloads != 3 {
		t.Errorf("Samba %d-mal neu geladen, erwartet 3", reloads)
	}

	// Sichtbarkeit: ben (Gruppe) sieht Fotos, Time Machine, Gast; carl auch.
	for _, a := range []plans.Actor{e.ben, e.carl} {
		list, err := e.s.List(ctx, a)
		if err != nil || len(list) != 3 {
			t.Errorf("%s sieht %d Freigaben (%v)", a.UserName, len(list), err)
		}
	}
	// Ändern: carl fliegt raus – sieht dann nur noch zwei.
	if _, err := e.s.Save(ctx, e.admin, fotos.ID, Input{Name: "Fotos", Dataset: "tank/fotos",
		Access: []store.ShareAccess{{Kind: "group", ID: e.family.ID, Level: "read"}}}); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.s.List(ctx, e.carl); len(list) != 2 {
		t.Errorf("carl sieht %d Freigaben, erwartet 2", len(list))
	}
	conf = readConf(t, e.conf)
	if !strings.Contains(conf, "valid users = anna ben\n   write list = anna\n") {
		t.Errorf("Rechte nach Änderung falsch:\n%s", conf)
	}

	if err := e.s.Delete(ctx, e.admin, fotos.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Delete(ctx, e.admin, fotos.ID); status(err) != http.StatusNotFound {
		t.Fatalf("zweimal löschen: %v", err)
	}
	if _, err := e.s.Save(ctx, e.admin, 4242, Input{Name: "X", Dataset: "tank/x"}); status(err) != http.StatusNotFound {
		t.Fatalf("unbekannte Freigabe: %v", err)
	}
	if strings.Contains(readConf(t, e.conf), "[Fotos]") {
		t.Error("gelöschte Freigabe steht noch in der Konfiguration")
	}
	if _, err := e.s.Storage.Dataset(ctx, "tank/fotos"); err != nil {
		t.Error("Ordner beim Entfernen der Freigabe gelöscht")
	}
}

func TestRenderSkipsDisabled(t *testing.T) {
	users := []store.User{{ID: 1, Name: "anna", Role: store.RoleAdmin}, {ID: 2, Name: "ben", Role: store.RoleUser, Disabled: true}}
	out := string(render([]store.Share{{Name: "A", Dataset: "tank/a", Access: []store.ShareAccess{{Kind: "user", ID: 2, Level: "write"}}},
		{Name: "B", Dataset: "tank/b"},
		{Name: "C", Dataset: "tank/c", Access: []store.ShareAccess{{Kind: "everyone", Level: "read"}}}},
		users, nil, map[string]string{"tank/a": "/tank/a", "tank/c": "/tank/c"}))
	if strings.Contains(out, "ben") {
		t.Errorf("gesperrtes Konto in der Konfiguration:\n%s", out)
	}
	// „Alle“ darf ein gesperrtes Konto nicht über fehlendes valid users
	// hereinlassen (falls smbpasswd -d gescheitert ist).
	if c := section(out, "C"); !strings.Contains(c, "valid users = anna\n") {
		t.Errorf("„Alle“ ohne feste Liste:\n%s", c)
	}
	if !strings.Contains(out, "# B: Ordner tank/b ist nicht verfügbar") {
		t.Errorf("nicht eingehängter Ordner nicht übersprungen:\n%s", out)
	}
}

// section liefert den Abschnitt [name] einer Samba-Konfiguration (oder "").
func section(conf, name string) string {
	i := strings.Index(conf, "\n["+name+"]\n")
	if i < 0 {
		return ""
	}
	rest := conf[i+1:]
	if j := strings.Index(rest[1:], "\n["); j >= 0 {
		return rest[:j+1]
	}
	return rest
}
