package shares

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"oraos/internal/store"
	"oraos/internal/sysexec"
)

// failing lässt ausgewählte Befehle scheitern und merkt sich die von Samba.
type failing struct {
	sysexec.Runner
	fail func(cmd string) error
	smb  []string
	// unmounted: Dataset, das zfs list als nicht eingehängt meldet.
	unmounted string
}

func (f *failing) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	line := c.String()
	if strings.Contains(line, "smbcontrol") {
		f.smb = append(f.smb, line[strings.Index(line, "smbd ")+5:])
	}
	if f.fail != nil {
		if err := f.fail(line); err != nil {
			return sysexec.Result{}, err
		}
	}
	res, err := f.Runner.Run(ctx, c)
	if err == nil && f.unmounted != "" && strings.Contains(line, "zfs list") {
		var out map[string]any
		if json.Unmarshal(res.Stdout, &out) == nil {
			if ds, ok := out["datasets"].(map[string]any)[f.unmounted].(map[string]any); ok {
				ds["properties"].(map[string]any)["mounted"].(map[string]any)["value"] = "no"
				res.Stdout, _ = json.Marshal(out)
			}
		}
	}
	return res, err
}

func (f *failing) take() []string {
	out := f.smb
	f.smb = nil
	return out
}

// applyEnv: „Fotos“ (Familie schreibt, Carl liest) und „Musik“ (Carl liest).
func applyEnv(t *testing.T) (env, *failing, int64) {
	t.Helper()
	e := setup(t)
	r := &failing{Runner: e.fs}
	e.s.Run, e.s.Storage.Run = r, r
	sh, err := e.s.Save(context.Background(), e.admin, 0, fotos(e, "write", "read"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Save(context.Background(), e.admin, 0, Input{Name: "Musik", Dataset: "tank/musik",
		Access: []store.ShareAccess{{Kind: "user", ID: e.carl.UserID, Level: "read"}}}); err != nil {
		t.Fatal(err)
	}
	if got := r.take(); !slices.Equal(got, []string{"reload-config", "reload-config"}) {
		t.Fatalf("Anlegen trennt Verbindungen: %q", got)
	}
	return e, r, sh.ID
}

// fotos baut die Eingabe; leere Stufe heißt: kein Zugriff.
func fotos(e env, family, carl string) Input {
	in := Input{Name: "Fotos", Dataset: "tank/fotos"}
	if family != "" {
		in.Access = append(in.Access, store.ShareAccess{Kind: "group", ID: e.family.ID, Level: family})
	}
	if carl != "" {
		in.Access = append(in.Access, store.ShareAccess{Kind: "user", ID: e.carl.UserID, Level: carl})
	}
	return in
}

func TestApplyClosesOnlyWhatShrank(t *testing.T) {
	reload, closed := "reload-config", "close-share Fotos"
	with := func(in Input, f func(*Input)) Input { f(&in); return in }
	for _, tc := range []struct {
		name          string
		before, after func(e env) Input
		want          []string
	}{
		{"entzogen", nil, func(e env) Input { return fotos(e, "write", "") }, []string{reload, closed}},
		{"nur noch lesen", nil, func(e env) Input { return fotos(e, "read", "read") }, []string{reload, closed}},
		{"anderer Ordner", nil, func(e env) Input {
			return with(fotos(e, "write", "read"), func(i *Input) { i.Dataset = "tank/neu" })
		}, []string{reload, closed}},
		{"umbenannt", nil, func(e env) Input {
			return with(fotos(e, "write", "read"), func(i *Input) { i.Name = "Bilder" })
		}, []string{reload, closed}},
		{"Gast weg", func(e env) Input {
			return with(fotos(e, "write", "read"), func(i *Input) { i.Guest = true })
		}, func(e env) Input { return fotos(e, "write", "read") }, []string{reload, closed}},
		{"mehr Rechte", nil, func(e env) Input { return fotos(e, "write", "write") }, []string{reload}},
		{"Gast dazu", nil, func(e env) Input {
			return with(fotos(e, "write", ""), func(i *Input) { i.Guest = true })
		}, []string{reload}},
		{"Kommentar", nil, func(e env) Input {
			return with(fotos(e, "write", "read"), func(i *Input) { i.Comment = "Urlaub" })
		}, []string{reload}},
		{"Schreibweise", nil, func(e env) Input {
			return with(fotos(e, "write", "read"), func(i *Input) { i.Name = "FOTOS" })
		}, []string{reload}},
		{"unverändert", nil, func(e env) Input { return fotos(e, "write", "read") }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r, id := applyEnv(t)
			if tc.before != nil {
				if _, err := e.s.Save(context.Background(), e.admin, id, tc.before(e)); err != nil {
					t.Fatal(err)
				}
				r.take()
			}
			if _, err := e.s.Save(context.Background(), e.admin, id, tc.after(e)); err != nil {
				t.Fatal(err)
			}
			if got := r.take(); !slices.Equal(got, tc.want) {
				t.Fatalf("Befehle %q, erwartet %q", got, tc.want)
			}
		})
	}
	t.Run("gelöscht", func(t *testing.T) {
		e, r, id := applyEnv(t)
		if err := e.s.Delete(context.Background(), e.admin, id); err != nil {
			t.Fatal(err)
		}
		if got := r.take(); !slices.Equal(got, []string{reload, closed}) {
			t.Fatalf("Befehle %q", got)
		}
	})
	t.Run("Konto gesperrt", func(t *testing.T) {
		e, r, _ := applyEnv(t)
		lock(t, e, e.carl.UserID)
		if err := e.s.Apply(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := r.take(); !slices.Equal(got, []string{reload, closed, "close-share Musik"}) {
			t.Fatalf("Befehle %q", got)
		}
	})
}

func lock(t *testing.T, e env, id int64) {
	t.Helper()
	ctx := context.Background()
	if err := e.s.Store.SetUserDisabled(ctx, id, true); err != nil {
		t.Fatal(err)
	}
}

func TestApplyRetriesFailedReload(t *testing.T) {
	e, r, id := applyEnv(t)
	ctx := context.Background()
	r.fail = func(cmd string) error {
		if strings.Contains(cmd, "reload-config") {
			return &sysexec.ExitError{Cmd: "smbcontrol", Code: 1, Stderr: "timeout"}
		}
		return nil
	}
	if _, err := e.s.Save(ctx, e.admin, id, fotos(e, "write", "")); err != nil {
		t.Fatal(err)
	}
	// Ohne geladene Datei gälten beim Trennen noch die alten Rechte.
	if got := r.take(); !slices.Equal(got, []string{"reload-config"}) {
		t.Fatalf("nach Fehlschlag: %q", got)
	}
	r.fail = func(cmd string) error {
		if strings.Contains(cmd, "close-share") {
			return errors.New("kaputt")
		}
		return nil
	}
	want := []string{"reload-config", "close-share Fotos"}
	if err := e.s.retry(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.take(); !slices.Equal(got, want) {
		t.Fatalf("Wiederholung: %q", got)
	}
	r.fail = nil
	for i, want := range [][]string{want[1:], nil} {
		if err := e.s.retry(ctx); err != nil {
			t.Fatal(err)
		}
		if got := r.take(); !slices.Equal(got, want) {
			t.Fatalf("Wiederholung %d: %q, erwartet %q", i+2, got, want)
		}
	}
}

func TestApplySambaNotRunning(t *testing.T) {
	reload, closed := "reload-config", "close-share Fotos"
	for _, tc := range []struct {
		name  string
		fail  error
		again []string
	}{
		{"gestoppt", &sysexec.ExitError{Cmd: "smbcontrol", Code: 1, Stderr: "Can't find pid for destination 'smbd'"}, nil},
		// smbd kann trotzdem laufen: Rückstand behalten.
		{"smbcontrol fehlt", sysexec.ErrProgramMissing, []string{reload, closed}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r, id := applyEnv(t)
			r.fail = func(cmd string) error {
				if strings.Contains(cmd, "smbcontrol") {
					return tc.fail
				}
				return nil
			}
			if err := e.s.Delete(context.Background(), e.admin, id); err != nil {
				t.Fatal(err)
			}
			if got := r.take(); !slices.Equal(got, []string{reload}) {
				t.Fatalf("Befehle %q", got)
			}
			r.fail = nil
			if err := e.s.retry(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := r.take(); !slices.Equal(got, tc.again) {
				t.Fatalf("Wiederholung: %q, erwartet %q", got, tc.again)
			}
		})
	}
}

func TestApplyKeepsSharesWhenFoldersUnreadable(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		e, r, _ := applyEnv(t)
		ctx := context.Background()
		if restarted {
			e.s = restart(e)
		}
		before := readConf(t, e.conf)
		r.fail = func(cmd string) error {
			if strings.Contains(cmd, "zfs") {
				return errors.New("kaputt")
			}
			return nil
		}
		if err := e.s.Apply(ctx); err != nil {
			t.Fatal(err)
		}
		if got := readConf(t, e.conf); got != before {
			t.Fatalf("Neustart %v: Datei geändert:\n%s", restarted, got)
		}
		// Eine Sperre wirkt trotz des Lesefehlers.
		lock(t, e, e.carl.UserID)
		if err := e.s.Apply(ctx); err != nil {
			t.Fatal(err)
		}
		if got := readConf(t, e.conf); strings.Contains(got, "carl") || !strings.Contains(got, "[Fotos]") {
			t.Fatalf("Neustart %v: Sperre fehlt:\n%s", restarted, got)
		}
		r.fail = nil
		r.take()
		if e.s.synced {
			t.Fatal("Rückstand nicht vorgemerkt")
		}
		if err := e.s.retry(ctx); err != nil || !e.s.synced {
			t.Fatalf("Rückstand bleibt: %v", err)
		}
	}
}

func TestApplyIgnoresCancelledRequest(t *testing.T) {
	e, r, _ := applyEnv(t)
	lock(t, e, e.carl.UserID)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := e.s.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if got := readConf(t, e.conf); strings.Contains(got, "carl") || len(r.take()) != 3 {
		t.Fatalf("nicht angewendet:\n%s", got)
	}
}

// restart liefert den Dienst wie nach einem Neustart von orad.
func restart(e env) *Service {
	return &Service{Store: e.s.Store, Run: e.s.Run, Storage: e.s.Storage, ConfPath: e.conf, Hostname: e.s.Hostname, Prepare: e.s.Prepare}
}

func TestApplyRemembersClosingAcrossRestart(t *testing.T) {
	e, r, id := applyEnv(t)
	ctx := context.Background()
	r.fail = func(cmd string) error {
		if strings.Contains(cmd, "close-share") {
			return errors.New("kaputt")
		}
		return nil
	}
	if _, err := e.s.Save(ctx, e.admin, id, fotos(e, "write", "")); err != nil {
		t.Fatal(err)
	}
	r.take()
	r.fail = nil
	for i, want := range [][]string{{"reload-config", "close-share Fotos"}, {"reload-config"}} {
		e.s = restart(e)
		if err := e.s.retry(ctx); err != nil {
			t.Fatal(err)
		}
		if got := r.take(); !slices.Equal(got, want) {
			t.Fatalf("Neustart %d: %q, erwartet %q", i+1, got, want)
		}
	}
}

func TestApplyRetriesFailedWrite(t *testing.T) {
	e, r, _ := applyEnv(t)
	ctx := context.Background()
	lock(t, e, e.carl.UserID)
	good := e.s.ConfPath
	e.s.ConfPath = filepath.Join(good, "geht-nicht") // Elternteil ist eine Datei
	if err := e.s.Apply(ctx); err == nil {
		t.Fatal("Schreibfehler nicht gemeldet")
	}
	e.s.ConfPath = good
	if err := e.s.retry(ctx); err != nil {
		t.Fatal(err)
	}
	if got := readConf(t, e.conf); strings.Contains(got, "carl") {
		t.Fatalf("Sperre fehlt:\n%s", got)
	}
	if got := r.take(); !slices.Equal(got, []string{"reload-config", "close-share Fotos", "close-share Musik"}) {
		t.Fatalf("Befehle %q", got)
	}
}

func TestApplyUnreadableConf(t *testing.T) {
	e, r, _ := applyEnv(t)
	ctx := context.Background()
	lock(t, e, e.carl.UserID)
	// Ein Verzeichnis an der Stelle der Datei: lesen scheitert.
	if err := os.Remove(e.conf); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(e.conf, 0o700); err != nil {
		t.Fatal(err)
	}
	fresh := restart(e)
	if err := fresh.Apply(ctx); err == nil || len(r.take()) != 0 {
		t.Fatalf("ohne alten Stand angewendet: %v", err)
	}
	_ = e.s.Apply(ctx) // merkt aus dem Gedächtnis vor, Schreiben scheitert
	if err := os.Remove(e.conf); err != nil {
		t.Fatal(err)
	}
	if err := e.s.retry(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.take(); !slices.Equal(got, []string{"reload-config", "close-share Fotos", "close-share Musik"}) {
		t.Fatalf("Befehle %q", got)
	}
}

func TestApplyWithoutZFS(t *testing.T) {
	for _, missing := range []error{sysexec.ErrProgramMissing, sysexec.ErrZFSUnavailable} {
		e, r, _ := applyEnv(t)
		ctx := context.Background()
		r.fail = func(cmd string) error {
			if strings.Contains(cmd, "zfs") {
				return missing
			}
			return nil
		}
		if err := e.s.Apply(ctx); err != nil {
			t.Fatal(err)
		}
		// Der Pfad läge jetzt auf der Systemplatte.
		if got := readConf(t, e.conf); strings.Contains(got, "[Fotos]") {
			t.Fatalf("%v: noch freigegeben:\n%s", missing, got)
		}
		// Ein gewöhnlicher Lesefehler danach holt die alten Pfade nicht zurück.
		missing = errors.New("kaputt")
		if err := e.s.retry(ctx); err != nil {
			t.Fatal(err)
		}
		if got := readConf(t, e.conf); strings.Contains(got, "[Fotos]") {
			t.Fatalf("alter Pfad wieder freigegeben:\n%s", got)
		}
		r.fail = nil
		if err := e.s.retry(ctx); err != nil {
			t.Fatal(err)
		}
		if got := readConf(t, e.conf); !strings.Contains(got, "[Fotos]") {
			t.Fatalf("%v: nicht wieder freigegeben:\n%s", missing, got)
		}
	}
}

func TestShrunkOldEveryone(t *testing.T) {
	open := "[Fotos]\n   path = /tank/fotos\n   write list = anna\n"
	listed := "[Fotos]\n   path = /tank/fotos\n   valid users = anna ben\n   write list = anna\n"
	if got := shrunk([]byte(open), []byte(listed)); !slices.Equal(got, []string{"Fotos"}) {
		t.Fatalf("offen → Liste: %q", got)
	}
	if got := shrunk([]byte(listed), []byte(open)); got != nil {
		t.Fatalf("Liste → offen: %q", got)
	}
}

// Nicht eingehängt: Unter dem Pfad läge die Systemplatte.
func TestApplySkipsUnmounted(t *testing.T) {
	e, r, id := applyEnv(t)
	ctx := context.Background()
	r.unmounted = "tank/fotos"
	if err := e.s.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if got := readConf(t, e.conf); strings.Contains(got, "[Fotos]") || !strings.Contains(got, "[Musik]") {
		t.Fatalf("falsch freigegeben:\n%s", got)
	}
	if got := r.take(); !slices.Equal(got, []string{"reload-config", "close-share Fotos"}) {
		t.Fatalf("Samba: %q", got)
	}
	if _, err := e.s.Save(ctx, e.admin, id, fotos(e, "write", "write")); err == nil {
		t.Fatal("Ordner ohne Einhängepunkt angenommen")
	}
	// Ohne Änderung bleibt Samba in Ruhe.
	if err := e.s.retry(ctx); err != nil || len(r.take()) != 0 {
		t.Fatalf("unnötig neu geladen: %v", err)
	}
	r.unmounted = ""
	if err := e.s.retry(ctx); err != nil || !e.s.synced {
		t.Fatalf("Rückstand bleibt: %v", err)
	}
	if got := readConf(t, e.conf); !strings.Contains(got, "[Fotos]") {
		t.Fatalf("nicht wieder freigegeben:\n%s", got)
	}
}

// Ohne gespeicherte Vormerkung bleibt die alte Datei: Sonst ginge nach einem
// Neustart verloren, wer noch zu trennen ist.
func TestApplyKeepsConfWhenClosingUnsaved(t *testing.T) {
	e, r, _ := applyEnv(t)
	ctx := context.Background()
	lock(t, e, e.carl.UserID)
	before := readConf(t, e.conf)
	trigger(t, e, "settings")
	if err := e.s.Apply(ctx); err == nil {
		t.Fatal("Fehler verschluckt")
	}
	if got := readConf(t, e.conf); got != before {
		t.Fatalf("trotzdem geschrieben:\n%s", got)
	}
	if got := r.take(); len(got) != 0 {
		t.Fatalf("Samba: %q", got)
	}
	untrigger(t, e)
	e.s = restart(e)
	if err := e.s.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.take(); !slices.Contains(got, "close-share Fotos") {
		t.Fatalf("nicht getrennt: %q", got)
	}
	if got := readConf(t, e.conf); strings.Contains(got, "carl") {
		t.Fatalf("Sperre fehlt:\n%s", got)
	}
}

// Nach einem Datenbankfehler ist offen, ob die Änderung gespeichert ist.
func TestSaveErrorTriggersRetry(t *testing.T) {
	e, _, id := applyEnv(t)
	ctx := context.Background()
	trigger(t, e, "shares")
	if _, err := e.s.Save(ctx, e.admin, id, fotos(e, "write", "")); err == nil {
		t.Fatal("Fehler verschluckt")
	}
	if e.s.synced {
		t.Fatal("Abgleich nicht vorgemerkt")
	}
	untrigger(t, e)
	if err := e.s.retry(ctx); err != nil || !e.s.synced {
		t.Fatalf("Rückstand bleibt: %v", err)
	}
	in := fotos(e, "write", "")
	in.Name = "Musik"
	if _, err := e.s.Save(ctx, e.admin, id, in); err == nil || !e.s.synced {
		t.Fatalf("doppelter Name: %v, synced %v", err, e.s.synced)
	}
}

// trigger lässt jedes Schreiben in table scheitern.
func trigger(t *testing.T, e env, table string) {
	t.Helper()
	for _, op := range []string{"INSERT", "UPDATE"} {
		if _, err := e.s.Store.DB().Exec("CREATE TRIGGER kaputt_" + op + " BEFORE " + op + " ON " + table +
			" BEGIN SELECT RAISE(ABORT, 'kaputt'); END"); err != nil {
			t.Fatal(err)
		}
	}
}

func untrigger(t *testing.T, e env) {
	t.Helper()
	if _, err := e.s.Store.DB().Exec("DROP TRIGGER kaputt_INSERT; DROP TRIGGER kaputt_UPDATE"); err != nil {
		t.Fatal(err)
	}
}

// Bleibt die alte Datei bestehen, ist auch niemand zu trennen.
func TestApplyForgetsClosingWhenUnsaved(t *testing.T) {
	e, r, _ := applyEnv(t)
	ctx := context.Background()
	lock(t, e, e.carl.UserID)
	trigger(t, e, "settings")
	if err := e.s.Apply(ctx); err == nil || len(e.s.closing) != 0 {
		t.Fatalf("Fehler %v, vorgemerkt %v", err, e.s.closing)
	}
	untrigger(t, e)
	if err := e.s.retry(ctx); err != nil || !e.s.synced {
		t.Fatal(err)
	}
	if got := r.take(); !slices.Contains(got, "close-share Fotos") {
		t.Fatalf("nicht getrennt: %q", got)
	}
}

// Erledigte Trennungen, die gespeichert noch als offen gelten, holte ein
// Neustart sonst nach.
func TestApplyRetriesUnsavedClosing(t *testing.T) {
	e, r, _ := applyEnv(t)
	ctx := context.Background()
	lock(t, e, e.carl.UserID)
	broken := false
	r.fail = func(cmd string) error {
		if !broken && strings.Contains(cmd, "close-share") {
			broken = true
			trigger(t, e, "settings")
		}
		return nil
	}
	if err := e.s.Apply(ctx); err != nil || e.s.synced {
		t.Fatalf("Fehler %v, synced %v", err, e.s.synced)
	}
	r.fail = nil
	untrigger(t, e)
	r.take()
	if err := e.s.retry(ctx); err != nil || !e.s.synced {
		t.Fatalf("Rückstand bleibt: %v", err)
	}
	e.s = restart(e)
	if err := e.s.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.take() {
		if strings.HasPrefix(c, "close-share") {
			t.Fatalf("noch einmal getrennt: %s", c)
		}
	}
}
