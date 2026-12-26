package system

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSlots(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("keine Zeitzonen-Daten")
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	cases := []struct {
		now        string
		day        int
		hhmm       string
		prev, next string
	}{
		// täglich
		{"2026-12-21 10:00", 0, "04:00", "2026-12-21 04:00", "2026-12-22 04:00"},
		{"2026-12-21 03:59", 0, "04:00", "2026-12-20 04:00", "2026-12-21 04:00"},
		{"2026-12-21 04:00", 0, "04:00", "2026-12-21 04:00", "2026-12-22 04:00"},
		// Montag 21.12.2026: wöchentlich mittwochs (3) bzw. montags (1)
		{"2026-12-21 10:00", 3, "02:30", "2026-12-16 02:30", "2026-12-23 02:30"},
		{"2026-12-21 10:00", 1, "11:00", "2026-12-14 11:00", "2026-12-21 11:00"},
		{"2026-12-21 10:00", 7, "23:00", "2026-12-20 23:00", "2026-12-27 23:00"},
		// Zeitumstellung (29.03.2026, 02:00 → 03:00)
		{"2026-03-29 12:00", 0, "04:00", "2026-03-29 04:00", "2026-03-30 04:00"},
	}
	for _, c := range cases {
		now := at(c.now)
		if got := PrevSlot(now, c.day, c.hhmm, loc); !got.Equal(at(c.prev)) {
			t.Errorf("PrevSlot(%s, %d, %s) = %s, will %s", c.now, c.day, c.hhmm, got, c.prev)
		}
		if got := NextSlot(now, c.day, c.hhmm, loc); !got.Equal(at(c.next)) {
			t.Errorf("NextSlot(%s, %d, %s) = %s, will %s", c.now, c.day, c.hhmm, got, c.next)
		}
	}
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

// releaseServer liefert v0.2.0 mit passendem Paket; fail lässt die Abfrage scheitern.
func releaseServer(t *testing.T, fail *atomic.Bool) *httptest.Server {
	deb := []byte("!<arch>\nfake deb")
	sum := sha256.Sum256(deb)
	sums := []byte(hex.EncodeToString(sum[:]) + "  oraos_0.2.0_" + runtime.GOARCH + ".deb\n")
	sig := ed25519.Sign(testSigningKey, sums)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail != nil && fail.Load() {
			http.Error(w, "kaputt", http.StatusBadGateway)
			return
		}
		switch r.URL.Path {
		case "/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.2.0", "body": "neu",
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
	t.Cleanup(srv.Close)
	return srv
}

func newAuto(t *testing.T, fail *atomic.Bool) (*AutoUpdater, *clock, *fakeNotifier, string) {
	s, _, _, dir := newService(t)
	srv := releaseServer(t, fail)
	u := NewUpdater(s, filepath.Join(dir, "updates"))
	u.verificationKey = testSigningKey.Public().(ed25519.PublicKey)
	u.API, u.DownloadPrefix, u.Client = srv.URL+"/latest", srv.URL+"/dl/", srv.Client()
	c := &clock{t: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)}
	n := &fakeNotifier{}
	a := &AutoUpdater{U: u, Notify: n, Now: c.now, Location: func(context.Context) *time.Location { return time.UTC }}
	return a, c, n, dir
}

func waitState(t *testing.T, u *Updater, state string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for u.Status().State != state {
		if time.Now().After(deadline) {
			t.Fatalf("Status = %+v, erwartet %s", u.Status(), state)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Nur melden: jeder Termin genau einmal, jede Version genau einmal,
// Fehler bleiben still (kein Fehlerzustand im Updater).
func TestAutoNotify(t *testing.T) {
	var fail atomic.Bool
	a, c, n, _ := newAuto(t, &fail)
	ctx := context.Background()

	// Standard: täglich 04:00, nur melden. Since=0 → der heutige Termin wird nachgeholt.
	v, err := a.Get(ctx)
	if err != nil || v.Mode != AutoNotify || v.Day != 0 || v.Time != "04:00" || v.NextRun != c.now().Unix() {
		t.Fatalf("Get = %+v, %v", v, err)
	}
	a.Tick(ctx)
	last := a.status(ctx)
	if last == nil || last.Result != AutoAvailable || last.Version != "0.2.0" || n.count() != 1 {
		t.Fatalf("Status = %+v, Meldungen %v", last, n.msgs)
	}
	if !strings.HasPrefix(n.msgs[0], "info|Neue oraOS-Version|") {
		t.Fatalf("Meldung = %q", n.msgs[0])
	}
	// Derselbe Termin läuft nicht noch einmal.
	c.set(c.now().Add(time.Hour))
	a.Tick(ctx)
	if got := a.status(ctx); got.LastRun != last.LastRun {
		t.Fatalf("zweiter Lauf im selben Termin: %+v", got)
	}
	// Nächster Tag: neuer Lauf, aber keine zweite Meldung derselben Version.
	c.set(time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC))
	a.Tick(ctx)
	if got := a.status(ctx); got.LastSlot != c.now().Unix() || n.count() != 1 {
		t.Fatalf("Status = %+v, Meldungen %v", got, n.msgs)
	}
	// Fehler: still, aber im Status vermerkt.
	fail.Store(true)
	before := a.U.Status()
	c.set(time.Date(2026, 12, 23, 4, 1, 0, 0, time.UTC))
	a.Tick(ctx)
	if got := a.status(ctx); got.Result != AutoError {
		t.Fatalf("Status = %+v", got)
	}
	if st := a.U.Status(); st.State != before.State || st.Message != before.Message {
		t.Fatalf("Updater nach Fehler = %+v", st)
	}
	// Aus: nichts passiert.
	if _, err := a.Save(ctx, SystemActor, AutoInput{Mode: AutoOff, Time: "04:00"}); err != nil {
		t.Fatal(err)
	}
	c.set(time.Date(2026, 12, 24, 5, 0, 0, 0, time.UTC))
	a.Tick(ctx)
	if got := a.status(ctx); got.LastSlot != time.Date(2026, 12, 23, 4, 0, 0, 0, time.UTC).Unix() {
		t.Fatalf("Lauf trotz „aus“: %+v", got)
	}
	if v, _ := a.Get(ctx); v.NextRun != 0 {
		t.Fatalf("NextRun bei „aus“ = %d", v.NextRun)
	}
}

func TestAutoSave(t *testing.T) {
	a, c, _, _ := newAuto(t, nil)
	ctx := context.Background()
	_, _, user, _ := newService(t)
	user.Admin = false
	if _, err := a.Save(ctx, user, AutoInput{Mode: AutoNotify, Time: "04:00"}); status(err) != 403 {
		t.Fatalf("Nicht-Admin: %v", err)
	}
	for _, in := range []AutoInput{
		{Mode: "immer", Time: "04:00"}, {Mode: AutoNotify, Day: 8, Time: "04:00"},
		{Mode: AutoNotify, Day: -1, Time: "04:00"}, {Mode: AutoNotify, Time: "24:00"}, {Mode: AutoNotify, Time: "4:00"},
	} {
		if _, err := a.Save(ctx, SystemActor, in); status(err) != 400 {
			t.Errorf("Save(%+v) = %v", in, err)
		}
	}
	// Geänderter Termin: der heute schon vergangene Termin wird nicht nachgeholt.
	v, err := a.Save(ctx, SystemActor, AutoInput{Mode: AutoInstall, Day: 1, Time: "03:00"})
	if err != nil {
		t.Fatal(err)
	}
	if v.Mode != AutoInstall || v.Day != 1 || v.Time != "03:00" || v.Timezone != "UTC" {
		t.Fatalf("View = %+v", v)
	}
	if want := time.Date(2026, 12, 28, 3, 0, 0, 0, time.UTC).Unix(); v.NextRun != want {
		t.Fatalf("NextRun = %s", time.Unix(v.NextRun, 0).UTC())
	}
	a.Tick(ctx)
	if last := a.status(ctx); last != nil {
		t.Fatalf("Lauf direkt nach dem Speichern: %+v", last)
	}
	_ = c
	// Abgeschaltet (Entwicklungsmodus): Einstellungen änderbar, kein nächster Lauf.
	a.Disabled = "dev"
	if v, _ := a.Get(ctx); v.Disabled != "dev" || v.NextRun != 0 {
		t.Fatalf("View = %+v", v)
	}
	done := make(chan struct{})
	go func() { a.Run(ctx, time.Hour); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run läuft trotz Abschaltung")
	}
}

// Installieren: wartet auf laufende Aufträge, installiert im Zeitfenster
// und übernimmt das Ergebnis.
func TestAutoInstall(t *testing.T) {
	a, c, n, dir := newAuto(t, nil)
	ctx := context.Background()
	if _, err := a.Save(ctx, SystemActor, AutoInput{Mode: AutoInstall, Time: "04:00"}); err != nil {
		t.Fatal(err)
	}
	var busy atomic.Value
	busy.Store("Es läuft gerade eine Sicherung.")
	a.Busy = func(context.Context) string { return busy.Load().(string) }

	// Termin morgen 04:00, ein Auftrag läuft → warten (kein Status).
	c.set(time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC))
	a.Tick(ctx)
	if last := a.status(ctx); last != nil {
		t.Fatalf("Lauf trotz laufender Aufträge: %+v", last)
	}
	// Frei: installieren (Auftraggeber „system“).
	busy.Store("")
	c.set(c.now().Add(30 * time.Minute))
	a.Tick(ctx)
	last := a.status(ctx)
	if last == nil || last.Result != AutoInstalling || last.Version != "0.2.0" {
		t.Fatalf("Status = %+v", last)
	}
	if n.count() != 1 || !strings.HasPrefix(n.msgs[0], "info|oraOS wird aktualisiert|") {
		t.Fatalf("Meldungen = %v", n.msgs)
	}
	waitState(t, a.U, UpdateInstalling)
	// Solange installiert wird, bleibt der Status.
	a.Tick(ctx)
	if got := a.status(ctx); got.Result != AutoInstalling {
		t.Fatalf("Status = %+v", got)
	}
	// Das Skript meldet einen Fehler → „failed“ mit Meldung.
	write(t, filepath.Join(dir, "updates"), ResultFile, `{"state":"failed","version":"0.2.0","message":"apt kaputt"}`)
	waitState(t, a.U, UpdateFailed)
	a.Tick(ctx)
	if got := a.status(ctx); got.Result != AutoFailed || n.count() != 2 || !strings.HasPrefix(n.msgs[1], "warning|") {
		t.Fatalf("Status = %+v, Meldungen %v", got, n.msgs)
	}

	// Nach dem Neustart mit erfolgreicher Installation: „installed“.
	a.saveStatus(ctx, AutoStatus{LastRun: c.now().Unix(), LastSlot: last.LastSlot, Result: AutoInstalling, Version: "0.2.0"})
	write(t, filepath.Join(dir, "updates"), ResultFile, `{"state":"done","version":"0.2.0"}`)
	a.U = NewUpdater(a.U.S, filepath.Join(dir, "updates"))
	a.Tick(ctx)
	if got := a.status(ctx); got.Result != AutoInstalled || !strings.HasPrefix(n.msgs[2], "info|oraOS aktualisiert|") {
		t.Fatalf("Status = %+v, Meldungen %v", got, n.msgs)
	}
}

// Verpasste Zeitfenster: nach mehr als AutoInstallWindow wird nur gemeldet.
func TestAutoInstallMissed(t *testing.T) {
	a, c, n, _ := newAuto(t, nil)
	ctx := context.Background()
	if _, err := a.Save(ctx, SystemActor, AutoInput{Mode: AutoInstall, Time: "04:00"}); err != nil {
		t.Fatal(err)
	}
	// orad war über den Termin aus und läuft erst um 11:00 wieder.
	c.set(time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC))
	a.Tick(ctx)
	last := a.status(ctx)
	if last == nil || last.Result != AutoSkipped || !strings.Contains(last.Message, "verpasst") {
		t.Fatalf("Status = %+v", last)
	}
	if a.U.Status().State != UpdateIdle || n.count() != 1 || !strings.Contains(n.msgs[0], "Neue oraOS-Version") {
		t.Fatalf("Updater = %+v, Meldungen %v", a.U.Status(), n.msgs)
	}

	// Belegt bis nach dem Fenster → überspringen mit Grund.
	a.Busy = func(context.Context) string { return "Es laufen noch Aufträge." }
	c.set(time.Date(2026, 12, 23, 4, 0, 0, 0, time.UTC))
	a.Tick(ctx)
	if got := a.status(ctx); got.LastSlot == c.now().Unix() {
		t.Fatalf("nicht gewartet: %+v", got)
	}
	c.set(c.now().Add(AutoInstallWindow + time.Minute))
	a.Tick(ctx)
	got := a.status(ctx)
	if got.Result != AutoSkipped || !strings.Contains(got.Message, "Es laufen noch Aufträge.") {
		t.Fatalf("Status = %+v", got)
	}
	if n.count() != 2 || !strings.HasPrefix(n.msgs[1], "warning|Automatisches Update verschoben|") {
		t.Fatalf("Meldungen = %v", n.msgs)
	}
}

// Der Server antwortet erst, nachdem sich die Voraussetzung für den Start
// geändert hat. Keine echten Pakete laden oder installieren.
func TestAutoRecheckAfterSearch(t *testing.T) {
	for _, name := range []string{"ausgeschaltet", "Sicherung gestartet", "Fenster abgelaufen"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			a, c, n, _ := newAuto(t, nil)
			if _, err := a.Save(ctx, SystemActor, AutoInput{Mode: AutoInstall, Time: "04:00"}); err != nil {
				t.Fatal(err)
			}
			c.set(c.now().Add(18 * time.Hour))
			var busy atomic.Bool
			a.Busy = func(context.Context) string {
				if busy.Load() {
					return "Sicherung läuft."
				}
				return ""
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				switch name {
				case "ausgeschaltet":
					if _, err := a.Save(ctx, SystemActor, AutoInput{Mode: AutoOff, Time: "04:00"}); err != nil {
						t.Error(err)
					}
				case "Sicherung gestartet":
					busy.Store(true)
				case "Fenster abgelaufen":
					c.set(c.now().Add(AutoInstallWindow + time.Second))
				}
				_ = json.NewEncoder(w).Encode(release{Tag: "v0.2.0", Assets: testAssets("v0.2.0")})
			}))
			defer srv.Close()
			a.U.API = srv.URL
			a.Tick(ctx)
			if st := a.U.Status(); st.State != UpdateIdle || !st.Available {
				t.Fatalf("Unerwarteter Update-Stand: %+v", st)
			}
			last := a.status(ctx)
			if name == "Fenster abgelaufen" {
				if last == nil || last.Result != AutoSkipped {
					t.Fatalf("Termin nicht übersprungen: %+v", last)
				}
			} else if last != nil || n.count() != 0 {
				t.Fatalf("Termin als erledigt gemeldet: %+v", last)
			}
		})
	}
}

func TestAutoCheckRestoresStatusEvent(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	a, _, _, _ := newAuto(t, &fail)
	if _, err := a.U.autoCheck(context.Background()); err == nil {
		t.Fatal("Fehler erwartet")
	}
	p := a.U.S.Events.(*pub)
	if a.U.Status().State != UpdateIdle || len(p.kinds) == 0 || p.kinds[len(p.kinds)-1] != "update" {
		t.Fatalf("Zurückgesetzter Status fehlt: %+v, %v", a.U.Status(), p.kinds)
	}
}

// Der manuelle Abruf kann bereits einen neuen Stand liefern, während das
// Ereignis der vorigen Suche an die Oberfläche geht.
type nextRelease struct{ u *Updater }

func (p nextRelease) Publish(kind string, _ any) {
	if kind == "update" {
		p.u.mu.Lock()
		p.u.st.Latest = "0.3.0"
		p.u.mu.Unlock()
	}
}

func TestAutoCheckUsesOwnResult(t *testing.T) {
	a, _, _, _ := newAuto(t, nil)
	a.U.S.Events = nextRelease{a.U}
	if v, err := a.U.autoCheck(context.Background()); err != nil || v != "0.2.0" {
		t.Fatalf("Version aus der automatischen Abfrage: %q, %v", v, err)
	}
}

func TestAutoRetrySearch(t *testing.T) {
	var fail atomic.Bool
	a, c, n, _ := newAuto(t, &fail)
	ctx := context.Background()
	start := time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)
	c.set(start)
	fail.Store(true)
	a.Tick(ctx)
	fail.Store(false)
	c.set(start.Add(time.Minute))
	a.Tick(ctx)
	if got := a.status(ctx); got.Result != AutoError || got.LastRun != start.Unix() {
		t.Fatalf("zu früh wiederholt: %+v", got)
	}
	if v, err := a.Get(ctx); err != nil || v.NextRun != start.Add(15*time.Minute).Unix() {
		t.Errorf("nächste Prüfung %v, %v", time.Unix(v.NextRun, 0), err)
	}
	c.set(start.Add(15 * time.Minute))
	a.Tick(ctx)
	if got := a.status(ctx); got.Result != AutoAvailable || got.LastSlot != start.Unix() || n.count() != 1 {
		t.Fatalf("nicht nachgeholt: %+v", got)
	}
	c.set(start.Add(30 * time.Minute))
	a.Tick(ctx)
	if got := a.status(ctx); got.LastRun != start.Add(15*time.Minute).Unix() {
		t.Errorf("erfolgreichen Lauf wiederholt: %+v", got)
	}
	c.set(start.Add(24 * time.Hour))
	fail.Store(true)
	a.Tick(ctx)
	c.set(c.now().Add(AutoInstallWindow + time.Minute))
	a.Tick(ctx)
	if got := a.status(ctx); got.LastRun != start.Add(24*time.Hour).Unix() {
		t.Errorf("außerhalb des Zeitfensters wiederholt: %+v", got)
	}
}
