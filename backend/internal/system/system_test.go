package system

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"oraos/internal/apps"
	"oraos/internal/auth"
	"oraos/internal/fakesys"
	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

type pub struct {
	mu    sync.Mutex
	kinds []string
}

func (p *pub) Publish(kind string, _ any) {
	p.mu.Lock()
	p.kinds = append(p.kinds, kind)
	p.mu.Unlock()
}

func status(err error) int {
	var se *svc.Error
	if errors.As(err, &se) {
		return se.Status
	}
	return 0
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newService(t *testing.T) (*Service, *fakesys.System, plans.Actor, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("geheim-geheim-1")
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, "anna", hash, store.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	write(t, root, "proc/sys/kernel/osrelease", "6.12.0-test\n")
	write(t, root, "proc/cpuinfo", "processor\t: 0\nmodel name\t: Test   CPU 3000\n")
	write(t, root, "proc/meminfo", "MemTotal:  4000000 kB\nMemAvailable: 1000000 kB\nSwapTotal: 1000 kB\nSwapFree: 250 kB\n")
	write(t, root, "proc/uptime", "1234.56 99.0\n")
	write(t, root, "proc/loadavg", "0.50 0.25 0.10 1/100 42\n")
	write(t, root, "proc/stat", "cpu  100 0 100 800 0 0 0 0 0 0\n")
	write(t, root, "proc/net/dev", "Inter-|\n face |\n    lo: 1 1 0 0 0 0 0 0 1 1\n  eth0: 1000 10 0 0 0 0 0 0 2000 20\ndocker0: 5 5 0 0 0 0 0 0 5 5\n")
	write(t, root, "sys/module/zfs/version", "2.3.1-1\n")
	write(t, root, "sys/class/hwmon/hwmon0/name", "coretemp\n")
	write(t, root, "sys/class/hwmon/hwmon0/temp1_input", "45500\n")
	write(t, root, "sys/class/hwmon/hwmon0/temp1_label", "Package id 0\n")
	write(t, root, "etc/os-release", "NAME=Debian\nPRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\n")
	fs := fakesys.New()
	s := &Service{Store: st, Run: fs, Version: "0.1.0", ProcRoot: filepath.Join(root, "proc"),
		SysRoot: filepath.Join(root, "sys"), EtcRoot: filepath.Join(root, "etc"), HTTPS: true,
		PowerDelay: time.Millisecond, Events: &pub{}}
	t.Cleanup(func() {
		if _, err := s.Store.VerifyAudit(context.Background()); err != nil {
			t.Errorf("Audit-Kette: %v", err)
		}
		_ = s.Store.Close()
	})
	return s, fs, plans.Actor{UserID: u.ID, UserName: u.Name, IP: "127.0.0.1", Admin: true}, dir
}

func TestInfo(t *testing.T) {
	s, _, _, _ := newService(t)
	info := s.Info(context.Background())
	if info.Hostname != "oraos" || info.Timezone != "Europe/Berlin" || info.Kernel != "6.12.0-test" {
		t.Fatalf("Info = %+v", info)
	}
	if info.Architecture != runtime.GOARCH || info.CPUModel != "Test CPU 3000" || info.MemTotalBytes != 4000000*1024 || info.UptimeSeconds != 1234 {
		t.Fatalf("Info = %+v", info)
	}
	if info.OS != "Debian GNU/Linux 13 (trixie)" || info.ZFSVersion != "2.3.1-1" || info.WizardDone {
		t.Fatalf("Info = %+v", info)
	}
	if len(info.URLs) == 0 || info.URLs[0] != "https://oraos.local" {
		t.Fatalf("URLs = %v", info.URLs)
	}
	if len(info.Services) != 4 || !info.Services[0].Active {
		t.Fatalf("Services = %+v", info.Services)
	}
}

func TestSettings(t *testing.T) {
	s, fs, admin, _ := newService(t)
	ctx := context.Background()
	h, tz, done := "keller-nas", "Europe/Vienna", true
	info, err := s.Update(ctx, admin, SettingsInput{Hostname: &h, Timezone: &tz, WizardDone: &done})
	if err != nil {
		t.Fatal(err)
	}
	if info.Hostname != "keller-nas" || info.Timezone != "Europe/Vienna" || !info.WizardDone {
		t.Fatalf("Info = %+v", info)
	}
	calls := strings.Join(fs.Calls(), "\n")
	if !strings.Contains(calls, "systemctl try-restart avahi-daemon") {
		t.Fatalf("Avahi nicht neu gestartet:\n%s", calls)
	}
	bad := "Keller NAS"
	if _, err := s.Update(ctx, admin, SettingsInput{Hostname: &bad}); status(err) != 400 {
		t.Fatalf("ungültiger Name: %v", err)
	}
	badTZ := "Mars/Olympus"
	if _, err := s.Update(ctx, admin, SettingsInput{Timezone: &badTZ}); status(err) != 400 {
		t.Fatalf("ungültige Zone: %v", err)
	}
	user := admin
	user.Admin = false
	if _, err := s.Update(ctx, user, SettingsInput{Hostname: &h}); status(err) != 403 {
		t.Fatalf("Nicht-Admin: %v", err)
	}
	zones, err := s.Timezones(ctx)
	if err != nil || len(zones) != 8 {
		t.Fatalf("Zonen = %v, %v", zones, err)
	}
}

func TestPower(t *testing.T) {
	s, fs, admin, _ := newService(t)
	ctx := context.Background()
	if err := s.Power(ctx, admin, "halt"); status(err) != 400 {
		t.Fatalf("halt: %v", err)
	}
	blocked := errors.New("VM läuft")
	s.BeforePower = func(context.Context) error { return blocked }
	for _, action := range []string{"poweroff", "reboot"} {
		if err := s.Power(ctx, admin, action); !errors.Is(err, blocked) {
			t.Fatalf("%s trotz laufender VM: %v", action, err)
		}
	}
	s.BeforePower = nil
	if err := s.Power(ctx, admin, "reboot"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for fs.Power() != "reboot" {
		if time.Now().After(deadline) {
			t.Fatal("kein Neustart")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStats(t *testing.T) {
	s, _, _, _ := newService(t)
	m := NewSampler(s)
	write(t, filepath.Dir(s.ProcRoot), "proc/stat", "cpu  150 0 150 900 0 0 0 0 0 0\n")
	write(t, filepath.Dir(s.ProcRoot), "proc/net/dev", "  eth0: 3000 10 0 0 0 0 0 0 6000 20\n")
	m.mu.Lock()
	m.at = m.at.Add(-time.Second)
	m.mu.Unlock()
	st := m.Sample()
	// 200 Ticks, davon 100 idle → 50 %.
	if st.CPUPercent != 50 {
		t.Fatalf("CPU = %v", st.CPUPercent)
	}
	if st.MemUsedBytes != 3000000*1024 || st.SwapUsedBytes != 750*1024 {
		t.Fatalf("Speicher = %+v", st)
	}
	if len(st.Net) != 1 || st.Net[0].Name != "eth0" || st.Net[0].RxBytesPerSec < 1500 || st.Net[0].RxBytesPerSec > 2100 {
		t.Fatalf("Netz = %+v", st.Net)
	}
	if len(st.Temps) != 1 || st.Temps[0].Celsius != 45.5 || st.Temps[0].Label != "Prozessor – Package id 0" {
		t.Fatalf("Temps = %+v", st.Temps)
	}
	if len(st.Load) != 3 || st.Load[0] != 0.5 {
		t.Fatalf("Load = %v", st.Load)
	}
}

func TestVersionCompare(t *testing.T) {
	cases := []struct {
		l, c string
		want bool
	}{
		{"0.2.0", "0.1.0", true}, {"0.1.0", "0.1.0", false}, {"0.1.10", "0.1.9", true},
		{"1.0.0", "v0.9.9", true}, {"0.1.0", "dev", false}, {"0.1", "0.0.1", false},
	}
	for _, c := range cases {
		if got := newerVersion(c.l, c.c); got != c.want {
			t.Errorf("newerVersion(%q,%q) = %v", c.l, c.c, got)
		}
	}
}

func TestUpdater(t *testing.T) {
	s, fs, admin, dir := newService(t)
	deb := []byte("!<arch>\nfake deb")
	sum := sha256.Sum256(deb)
	sums := []byte(hex.EncodeToString(sum[:]) + "  oraos_0.2.0_" + runtime.GOARCH + ".deb\nabc  install.sh\n")
	sig := ed25519.Sign(testSigningKey, sums)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.2.0", "body": "Neu: alles besser",
				"assets": []map[string]any{
					{"name": "oraos_0.2.0_" + runtime.GOARCH + ".deb", "browser_download_url": srv.URL + "/dl/oraos_0.2.0_" + runtime.GOARCH + ".deb"},
					{"name": "SHA256SUMS", "browser_download_url": srv.URL + "/dl/SHA256SUMS"},
					{"name": "SHA256SUMS.sig", "browser_download_url": srv.URL + "/dl/SHA256SUMS.sig"},
				}})
		case "/dl/oraos_0.2.0_" + runtime.GOARCH + ".deb":
			_, _ = w.Write(deb)
		case "/dl/SHA256SUMS":
			_, _ = w.Write(sums)
		case "/dl/SHA256SUMS.sig":
			_, _ = w.Write(sig)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u := NewUpdater(s, filepath.Join(dir, "updates"))
	u.verificationKey = testSigningKey.Public().(ed25519.PublicKey)
	u.API, u.DownloadPrefix, u.Client = srv.URL+"/latest", srv.URL+"/dl/", srv.Client()
	ctx := context.Background()

	if _, err := u.StartInstall(ctx, admin); status(err) != 409 {
		t.Fatalf("Installation ohne Suche: %v", err)
	}
	if err := u.Check(ctx); err != nil {
		t.Fatal(err)
	}
	st := u.Status()
	if !st.Available || st.Latest != "0.2.0" || st.Notes == "" || st.CheckedAt == nil {
		t.Fatalf("Status = %+v", st)
	}
	// Ein laufender Auftrag muss schon vor dem Download auffallen.
	u.Busy = func(context.Context) string { return "Eine Sicherung läuft." }
	if _, err := u.StartInstall(ctx, admin); status(err) != 409 || !strings.Contains(err.Error(), "Sicherung") {
		t.Fatalf("Sicherung ignoriert: %v", err)
	}
	// Beginnt er erst während des Downloads, darf der Dienst auch nach
	// erfolgreicher Signatur- und Prüfsummenkontrolle nicht neu starten.
	u.Busy = func(context.Context) string {
		if u.Status().State == UpdateDownloading {
			return "Eine Sicherung läuft."
		}
		return ""
	}
	if _, err := u.StartInstall(ctx, admin); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for u.Status().State != UpdateFailed {
		if time.Now().After(deadline) {
			t.Fatalf("Status = %+v", u.Status())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(u.Status().Message, "Sicherung") || strings.Contains(strings.Join(fs.Calls(), " "), "oraos-update.service") {
		t.Fatalf("Auftrag während Download übersehen: %+v", u.Status())
	}
	for _, name := range []string{PendingDeb, "oraos_0.2.0_" + runtime.GOARCH + ".deb.part"} {
		if _, err := os.Stat(filepath.Join(u.Dir, name)); !os.IsNotExist(err) {
			t.Fatalf("Datei übrig: %s (%v)", name, err)
		}
	}
	u.Busy = nil
	if _, err := u.StartInstall(ctx, admin); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for u.Status().State != UpdateInstalling {
		if time.Now().After(deadline) {
			t.Fatalf("Status = %+v", u.Status())
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, err := os.ReadFile(filepath.Join(dir, "updates", PendingDeb))
	if err != nil || string(got) != string(deb) {
		t.Fatalf("pending.deb: %v", err)
	}
	if !strings.Contains(strings.Join(fs.Calls(), "\n"), "systemctl start --no-block oraos-update.service") {
		t.Fatalf("Update-Unit nicht gestartet: %v", fs.Calls())
	}
	for _, proof := range []string{"pending.sums", "pending.sig"} {
		info, err := os.Stat(filepath.Join(dir, "updates", proof))
		if err != nil || info.Size() == 0 || info.Mode().Perm() != 0600 {
			t.Fatalf("%s: %v %v", proof, info, err)
		}
	}
	if NewUpdater(s, filepath.Join(dir, "updates")).Status().State != UpdateFailed {
		t.Fatal("abgebrochene Installation nicht erkannt")
	}
	// Das Skript meldet einen Fehler → Status "failed".
	write(t, filepath.Join(dir, "updates"), ResultFile, `{"state":"failed","version":"0.2.0","message":"apt kaputt"}`)
	deadline = time.Now().Add(5 * time.Second)
	for u.Status().State != UpdateFailed {
		if time.Now().After(deadline) {
			t.Fatalf("Status = %+v", u.Status())
		}
		time.Sleep(20 * time.Millisecond)
	}

	if st := u.Status(); st.FailurePhase != "install" || !st.RepairAvailable || st.CheckError != "" {
		t.Fatalf("fehlgeschlagene Installation: %+v", st)
	}

	// Nach dem Neustart: Ergebnis "done" wird einmalig übernommen.
	write(t, filepath.Join(dir, "updates"), ResultFile, `{"state":"done","version":"0.2.0"}`)
	u2 := NewUpdater(s, filepath.Join(dir, "updates"))
	if st := u2.Status(); st.State != UpdateDone || !strings.Contains(st.Message, "0.2.0") {
		t.Fatalf("Status = %+v", st)
	}

	// Falsche Prüfsumme → nichts installieren.
	deb = []byte("manipuliert")
	u.mu.Lock()
	u.st.State = UpdateIdle
	u.mu.Unlock()
	_ = os.Remove(filepath.Join(dir, "updates", PendingDeb))
	if _, err := u.StartInstall(ctx, admin); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for u.Status().State != UpdateFailed {
		if time.Now().After(deadline) {
			t.Fatalf("Status = %+v", u.Status())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st := u.Status(); st.FailurePhase != "download" || st.RepairAvailable || !strings.Contains(st.Message, "Prüfsumme") {
		t.Fatalf("Meldung = %q", u.Status().Message)
	}
	if _, err := os.Stat(filepath.Join(dir, "updates", PendingDeb)); err == nil {
		t.Fatal("beschädigtes Paket liegt bereit")
	}

	// Fremde Download-Adressen werden abgelehnt.
	if _, err := u.download(ctx, "https://example.org/x.deb", 10, nil); err == nil {
		t.Fatal("fremde Adresse erlaubt")
	}
	s.Dev = true
	if _, err := u.StartInstall(ctx, admin); status(err) != 403 {
		t.Fatalf("Dev-Modus: %v", err)
	}
}

func TestBackupRestore(t *testing.T) {
	s, fs, admin, dir := newService(t)
	ctx := context.Background()
	write(t, dir, "secret.key", strings.Repeat("k", 32))
	write(t, dir, "apps/jellyfin/compose.yaml", "services: {}\n")
	write(t, dir, "apps/jellyfin/.env", "A=1\n")
	write(t, dir, "apps/jellyfin/.oraos-original.yaml", "services: {original: true}\n")
	write(t, dir, "apps/jellyfin/.oraos-changes.json", `{"ports":[]}`)
	write(t, dir, "apps/jellyfin/run.sh", "geheim")
	write(t, dir, "apps/Bad Name/compose.yaml", "x")
	for _, key := range []string{energyKey, "power.lastDate"} {
		if err := s.Store.SetSetting(ctx, key, "vorher"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Store.SetSetting(ctx, "marker", "vorher"); err != nil {
		t.Fatal(err)
	}
	b := &Backups{S: s, DataDir: dir}
	if _, _, err := b.Create(ctx, admin, "kurz"); status(err) != 400 {
		t.Fatalf("kurzes Passwort: %v", err)
	}
	token := make([]byte, 32)
	account, err := s.Store.UserByID(ctx, admin.UserID)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := s.Store.CreateSession(ctx, token, account, "csrf", "127.0.0.1", "Test", 60, 120)
	if err != nil {
		t.Fatal(err)
	}
	key := store.Passkey{ID: "test", Name: "Handy", RPID: "nas.local", UserID: admin.UserID, Data: []byte("test"), Handle: []byte("test")}
	if err = s.Store.AddPasskey(ctx, key, sess.ID, sess.User.PasswordHash); err != nil {
		t.Fatal(err)
	}
	data, name, err := b.Create(ctx, admin, "sicherung-123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), backupMagic) || !strings.HasSuffix(name, ".oraosbak") {
		t.Fatalf("Datei %q", name)
	}
	if strings.Contains(string(data), "services: {}") {
		t.Fatal("Sicherung nicht verschlüsselt")
	}
	plain, err := open("sicherung-123", data)
	if err != nil {
		t.Fatal(err)
	}
	_, files, err := unpack(plain)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"apps/jellyfin/compose.yaml", "apps/jellyfin/.env", "apps/jellyfin/.oraos-original.yaml", "apps/jellyfin/.oraos-changes.json"} {
		if _, ok := files[n]; !ok {
			t.Errorf("%s fehlt in der Sicherung", n)
		}
	}
	if _, ok := files["apps/jellyfin/run.sh"]; ok {
		t.Error("fremde Datei in der Sicherung")
	}

	if _, err := b.Restore(ctx, admin, data, "falsch-falsch"); status(err) != 400 {
		t.Fatalf("falsches Passwort: %v", err)
	}
	broken := append([]byte{}, data...)
	broken[len(broken)-1] ^= 1
	if _, err := b.Restore(ctx, admin, broken, "sicherung-123"); status(err) != 400 {
		t.Fatalf("beschädigt: %v", err)
	}
	user := admin
	user.Admin = false
	if _, err := b.Restore(ctx, user, data, "sicherung-123"); status(err) != 403 {
		t.Fatalf("Nicht-Admin: %v", err)
	}

	// Nach der Sicherung ändert sich etwas – die Wiederherstellung holt den alten Stand.
	if err := s.Store.SetSetting(ctx, "marker", "nachher"); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "apps/jellyfin/compose.yaml", "services: {geändert: true}\n")
	write(t, dir, "apps/jellyfin/.oraos-original.yaml", "services: {neu: true}\n")
	write(t, dir, "apps/jellyfin/.oraos-original.env", "NEU=1\n")
	man, err := b.Restore(ctx, admin, data, "sicherung-123")
	if err != nil {
		t.Fatal(err)
	}
	if len(man.Apps) != 1 || man.Apps[0] != "jellyfin" || man.Version != "0.1.0" {
		t.Fatalf("Manifest = %+v", man)
	}
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	applied, err := ApplyPendingRestore(dir)
	if err != nil || !applied {
		t.Fatalf("übernommen = %v, %v", applied, err)
	}
	if again, _ := ApplyPendingRestore(dir); again {
		t.Fatal("zweimal übernommen")
	}
	st, err := store.Open(ctx, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Store = st
	if _, err = st.SessionByToken(ctx, token); err != store.ErrNotFound {
		t.Fatalf("Sitzung wiederhergestellt: %v", err)
	}
	if keys, err := st.Passkeys(ctx, admin.UserID); err != nil || len(keys) != 0 {
		t.Fatalf("Passkeys wiederhergestellt: %v", err)
	}
	for _, key := range []string{energyKey, "power.lastDate"} {
		if _, ok, err := st.Setting(ctx, key); err != nil || ok {
			t.Fatalf("Geräteeinstellung %s übernommen: %v", key, err)
		}
	}
	if v, _, _ := st.Setting(ctx, "marker"); v != "vorher" {
		t.Fatalf("marker = %q", v)
	}
	for fn, want := range map[string]string{
		"compose.yaml":         "services: {}\n",
		".env":                 "A=1\n",
		".oraos-original.yaml": "services: {original: true}\n",
		".oraos-changes.json":  `{"ports":[]}`,
	} {
		if c, _ := os.ReadFile(filepath.Join(dir, "apps/jellyfin", fn)); string(c) != want {
			t.Fatalf("%s = %q", fn, c)
		}
	}
	// Nach der Sicherung angelegte Projektdateien werden beiseitegelegt.
	if _, err := os.Stat(filepath.Join(dir, "apps/jellyfin/.oraos-original.env")); err == nil {
		t.Fatal("neues .oraos-original.env nicht beiseitegelegt")
	}
	if moved, _ := filepath.Glob(filepath.Join(dir, "before-restore-*", "apps/jellyfin/.oraos-original.env")); len(moved) != 1 {
		t.Fatalf("beiseitegelegt: %v", moved)
	}
	olds, _ := filepath.Glob(filepath.Join(dir, "before-restore-*", store.FileName))
	if len(olds) != 1 {
		t.Fatalf("alte Datenbank nicht aufgehoben: %v", olds)
	}
	if err := AfterRestore(ctx, st, fs, s.log()); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := st.Setting(ctx, SettingResync); v != `["anna"]` {
		t.Fatalf("resync = %q", v)
	}
}

// Die Sicherung der Einstellungen nimmt dieselben Projektdateien mit wie
// die Sicherung einer einzelnen App.
func TestAppFilesMatchAppBackup(t *testing.T) {
	got, want := slices.Clone(appFiles), apps.ProjectFiles()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("appFiles = %v, apps.ProjectFiles = %v", got, want)
	}
}

func TestUnpackRejectsBadNames(t *testing.T) {
	for _, n := range []string{"../etc/passwd", "apps/x/compose.yaml", "apps/jellyfin/../../x", "apps/jellyfin/run.sh", "/abs"} {
		if allowedEntry(n) {
			t.Errorf("%q erlaubt", n)
		}
	}
	for _, n := range []string{"manifest.json", "oraos.db", "secret.key", "apps/jellyfin/compose.yaml", "apps/my-app/.env", "apps/my-app/.oraos-original.yaml", "apps/my-app/.oraos-original.env", "apps/my-app/.oraos-changes.json"} {
		if !allowedEntry(n) {
			t.Errorf("%q abgelehnt", n)
		}
	}
	if _, err := open("x", []byte("ORAOSBK1 zu kurz")); err == nil {
		t.Fatal("kurze Datei akzeptiert")
	}
}

type fakeNotifier struct {
	mu   sync.Mutex
	msgs []string
}

func (f *fakeNotifier) Notify(_ context.Context, level, title, msg, source string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, level+"|"+title+"|"+msg+"|"+source)
}

func (f *fakeNotifier) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.msgs)
}

func TestAutoInstallOnlyCheckedVersion(t *testing.T) {
	s, _, _, dir := newService(t)
	for _, tc := range []struct{ state, latest string }{
		{UpdateChecking, "0.2.0"},
		{UpdateDownloading, "0.2.0"},
		{UpdateIdle, "0.3.0"},
	} {
		u := NewUpdater(s, dir)
		u.st.State, u.st.Latest, u.st.Available = tc.state, tc.latest, true
		if _, err := u.startInstall(context.Background(), SystemActor, "0.2.0"); !errors.Is(err, errUpdaterBusy) {
			t.Errorf("Automatischer Start bei %+v: %v", tc, err)
		}
	}
}

func TestUpdateResult(t *testing.T) {
	s, _, _, dir := newService(t)
	for _, tc := range []struct{ name, data, want string }{
		{"unvollständig", "{", UpdateFailed},
		{"unbekannt", `{"state":"unknown"}`, UpdateFailed},
		{"fertig", `{"state":"done","version":"0.2.0"}`, UpdateDone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := NewUpdater(s, dir)
			u.st.State, u.st.Available, u.st.Notes = UpdateInstalling, true, "Neu"
			write(t, dir, ResultFile, tc.data)
			u.loadResult()
			if st := u.Status(); st.State != tc.want || st.Message == "" || st.State == UpdateDone && (st.Available || st.Notes != "") {
				t.Fatalf("Ergebnis: %+v", st)
			}
		})
	}
}

func TestStatsZFSArc(t *testing.T) {
	s, _, _, _ := newService(t)
	m := NewSampler(s)
	for _, tt := range []struct {
		input string
		want  uint64
	}{
		{"", 0},
		{"c_min 4 536870912\nsize 4 1610612736\n", 1610612736},
		{"size 4 -1\nsize_max 4 153\n", 0},
		{"size 4 92233720368547758080\n", 0},
	} {
		if tt.input != "" {
			write(t, filepath.Dir(s.ProcRoot), "proc/spl/kstat/zfs/arcstats", tt.input)
		}
		st := m.Sample()
		raw, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		var dto struct {
			Arc uint64 `json:"zfsArcBytes"`
		}
		if err := json.Unmarshal(raw, &dto); err != nil {
			t.Fatal(err)
		}
		if dto.Arc != tt.want || (tt.want == 0 && strings.Contains(string(raw), "zfsArcBytes")) || st.MemUsedBytes != 3000000*1024 {
			t.Errorf("arcstats %q: %s", tt.input, raw)
		}
	}
}
