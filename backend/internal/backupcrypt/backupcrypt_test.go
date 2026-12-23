package backupcrypt

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"

	"oraos/internal/store"
	"oraos/internal/svc"
)

func newService(t *testing.T) *Service {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(t.Context(), filepath.Join(dir, "db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &Service{Store: st, Path: filepath.Join(dir, FileName)}
}

func enable(t *testing.T, s *Service) string {
	t.Helper()
	key, err := s.Create()
	if err != nil {
		t.Fatal(err)
	}
	in := Defaults()
	in.Encrypt, in.Key = true, key
	if err := s.Save(t.Context(), in, true); err != nil {
		t.Fatal(err)
	}
	return key
}

func seal(t *testing.T, s *Service, plain []byte) []byte {
	t.Helper()
	plan, err := s.Plan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w, err := plan.Writer(&out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if w.Encrypted != plan.Encrypted() {
		t.Fatal("Writer und Plan widersprechen sich")
	}
	return out.Bytes()
}

func open(s *Service, data []byte) ([]byte, error) {
	r, err := s.Open(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func code(err error) string {
	var se *svc.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}

func TestRoundTrip(t *testing.T) {
	s := newService(t)
	enable(t, s)
	plain := bytes.Repeat([]byte("sehr geheim "), 30_000)
	data := seal(t, s, plain)
	if bytes.Contains(data, []byte("geheim")) {
		t.Fatal("Klartext in der verschlüsselten Datei")
	}
	got, err := open(s, data)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("Inhalt weicht ab: %v", err)
	}

	// Das Format bleibt das von age: auch ohne oraOS zu öffnen.
	text, err := s.Export()
	if err != nil {
		t.Fatal(err)
	}
	ids, err := age.ParseIdentities(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	r, err := age.Decrypt(bytes.NewReader(data), ids...)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("mit age gelesen: %v", err)
	}
}

func TestPlaintextStaysReadable(t *testing.T) {
	enabled := newService(t)
	enable(t, enabled)
	for name, s := range map[string]*Service{"nil": nil, "ohne Schlüssel": newService(t), "mit Schlüssel": enabled} {
		t.Run(name, func(t *testing.T) {
			for _, plain := range []string{"", "x", "\x1f\x8b\x08 altes Archiv", header[:10]} {
				r, err := s.Open(strings.NewReader(plain))
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(r)
				if err != nil || string(got) != plain || r.Encrypted {
					t.Fatalf("%q: %q, %v", plain, got, err)
				}
			}
		})
	}
}

func TestDefaultWritesPlaintext(t *testing.T) {
	for name, s := range map[string]*Service{"nil": nil, "nicht eingerichtet": newService(t)} {
		plan, err := s.Plan(t.Context())
		if err != nil || plan.Encrypted() || plan.Ext() != "" {
			t.Fatalf("%s: %v, %v", name, plan, err)
		}
		if got := seal(t, s, []byte("abc")); string(got) != "abc" {
			t.Fatalf("%s: %q", name, got)
		}
	}
}

func TestManipulated(t *testing.T) {
	s := newService(t)
	enable(t, s)
	plain := bytes.Repeat([]byte{7}, 200<<10) // mehrere Blöcke zu 64 KiB
	data := seal(t, s, plain)
	head := len(data) - len(plain) - 4*16

	cases := map[string][]byte{}
	for name, at := range map[string]int{"Kopf": len(header) + 60, "Prüfsumme des Kopfs": head - 20, "Anfang": head + 5, "Mitte": len(data) / 2, "letztes Byte": len(data) - 1} {
		c := bytes.Clone(data)
		c[at] ^= 1
		cases[name] = c
	}
	const block = 64<<10 + 16
	cases["letzter Block fehlt"] = data[:head+3*block]
	cases["mitten im Block abgeschnitten"] = data[:head+block+100]
	cases["ein Byte fehlt"] = data[:len(data)-1]
	cases["nur der Kopf"] = data[:head]
	cases["angehängt"] = append(bytes.Clone(data), 'x')
	swapped := append(bytes.Clone(data[:head]), data[head+block:head+2*block]...)
	swapped = append(swapped, data[head:head+block]...)
	cases["Blöcke vertauscht"] = append(swapped, data[head+2*block:]...)

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := open(s, c)
			if err == nil {
				t.Fatal("Änderung nicht bemerkt")
			}
			if !errors.Is(err, ErrDamaged) && !errors.Is(err, ErrKeyMissing) {
				t.Fatalf("unerwarteter Fehler: %v", err)
			}
		})
	}
}

// Wer nur den Anfang liest, bemerkt eine Änderung am Ende erst mit Finish.
func TestFinish(t *testing.T) {
	s := newService(t)
	enable(t, s)
	data := seal(t, s, bytes.Repeat([]byte{1}, 200<<10))
	for name, c := range map[string]struct {
		data []byte
		ok   bool
	}{"ganz": {data, true}, "abgeschnitten": {data[:len(data)-30], false}} {
		r, err := s.Open(bytes.NewReader(c.data))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(r, make([]byte, 100)); err != nil {
			t.Fatal(err)
		}
		if err := r.Finish(); (err == nil) != c.ok {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestWrongOrMissingKey(t *testing.T) {
	a, b := newService(t), newService(t)
	enable(t, a)
	enable(t, b)
	data := seal(t, a, []byte("Inhalt"))
	for name, s := range map[string]*Service{"anderer Schlüssel": b, "kein Schlüssel": newService(t), "nil": nil} {
		_, err := open(s, data)
		if !errors.Is(err, ErrKeyMissing) || code(err) != "backup_key_missing" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Neue Maschine: nur die aufbewahrte Schlüsseldatei ist noch da.
func TestImportOnFreshMachine(t *testing.T) {
	old := newService(t)
	enable(t, old)
	data := seal(t, old, []byte("Inhalt"))
	saved, err := old.Export()
	if err != nil {
		t.Fatal(err)
	}

	fresh := newService(t)
	added, err := fresh.Import("\xef\xbb\xbf" + strings.ReplaceAll(saved, "\n", "\r\n"))
	if err != nil || len(added) != 1 {
		t.Fatalf("Einlesen: %v, %v", added, err)
	}
	if got, err := open(fresh, data); err != nil || string(got) != "Inhalt" {
		t.Fatalf("%q, %v", got, err)
	}
	if added, err := fresh.Import(saved); err != nil || len(added) != 0 {
		t.Fatalf("zweites Einlesen: %v, %v", added, err)
	}
	for _, bad := range []string{"", "# nur Kommentar", "AGE-SECRET-KEY-1ABC", "hallo", strings.Repeat("#", MaxKeyFile+1)} {
		if _, err := fresh.Import(bad); code(err) != "invalid_backup_key" {
			t.Errorf("%.20q angenommen: %v", bad, err)
		} else if len(bad) > 5 && strings.Contains(err.Error(), bad) {
			t.Errorf("Eingabe steht im Fehler: %v", err)
		}
	}
}

func TestReplaceKeyKeepsOldBackups(t *testing.T) {
	s := newService(t)
	first := enable(t, s)
	old := seal(t, s, []byte("alt"))

	second, err := s.Create()
	if err != nil {
		t.Fatal(err)
	}
	// Solange der neue Schlüssel nicht bestätigt ist, gilt der alte weiter.
	st, _ := s.Settings(t.Context())
	if st.Key != first {
		t.Fatal("unbestätigter Schlüssel wird verwendet")
	}
	st.Key = second
	if err := s.Save(t.Context(), st, false); code(err) != "backup_key_not_saved" {
		t.Fatalf("Wechsel ohne Bestätigung: %v", err)
	}
	if err := s.Save(t.Context(), st, true); err != nil {
		t.Fatal(err)
	}
	fresh := seal(t, s, []byte("neu"))
	for want, data := range map[string][]byte{"alt": old, "neu": fresh} {
		if got, err := open(s, data); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", want, got, err)
		}
	}
	keys, err := s.Keys(t.Context())
	if err != nil || len(keys) != 2 || keys[0].Active || !keys[1].Active {
		t.Fatalf("%+v, %v", keys, err)
	}
}

func TestSaveRules(t *testing.T) {
	s := newService(t)
	in := Defaults()
	in.Encrypt = true
	if err := s.Save(t.Context(), in, true); code(err) != "backup_key_missing" {
		t.Fatalf("ohne Schlüssel eingeschaltet: %v", err)
	}
	key, err := s.Create()
	if err != nil {
		t.Fatal(err)
	}
	in.Key = key
	if err := s.Save(t.Context(), in, false); code(err) != "backup_key_not_saved" {
		t.Fatalf("ohne Bestätigung eingeschaltet: %v", err)
	}
	if err := s.Save(t.Context(), in, true); err != nil {
		t.Fatal(err)
	}
	// Andere Vorgaben brauchen keine neue Bestätigung.
	in.CheckDays = 0
	if err := s.Save(t.Context(), in, false); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Settings{{CheckDays: -1, CheckTime: "03:00"}, {CheckDays: 91, CheckTime: "03:00"}, {CheckTime: "25:00"}, {CheckTime: ""}} {
		if err := s.Save(t.Context(), bad, true); err == nil {
			t.Errorf("%+v angenommen", bad)
		}
	}
}

// Fehlt der Schlüssel oder sind die Vorgaben kaputt, wird nie im Klartext gesichert.
func TestFailClosed(t *testing.T) {
	s := newService(t)
	enable(t, s)
	if err := os.WriteFile(s.Path, []byte("kaputt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Plan(t.Context()); code(err) != "backup_key_unavailable" {
		t.Errorf("kaputte Schlüsseldatei: %v", err)
	}
	if err := os.Remove(s.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Plan(t.Context()); code(err) != "backup_key_missing" {
		t.Errorf("fehlende Schlüsseldatei: %v", err)
	}
	if err := s.Store.SetSetting(t.Context(), keySettings, "{"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Plan(t.Context()); code(err) != "backup_key_unavailable" {
		t.Errorf("kaputte Vorgaben: %v", err)
	}
}

func TestSecretStaysInKeyFile(t *testing.T) {
	s := newService(t)
	enable(t, s)
	fi, err := os.Stat(s.Path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("Rechte der Schlüsseldatei: %v, %v", fi, err)
	}
	raw, _, err := s.Store.Setting(t.Context(), keySettings)
	if err != nil || strings.Contains(raw, "SECRET") || !strings.Contains(raw, "age1") {
		t.Fatalf("Vorgaben: %q, %v", raw, err)
	}
	left, err := filepath.Glob(filepath.Join(filepath.Dir(s.Path), "."+FileName+"-*"))
	if err != nil || len(left) != 0 {
		t.Fatalf("Reste: %v, %v", left, err)
	}
}

func TestMerge(t *testing.T) {
	a, b := newService(t), newService(t)
	keyA, keyB := enable(t, a), enable(t, b)
	text, err := b.Export()
	if err != nil {
		t.Fatal(err)
	}
	if !Valid([]byte(text)) || Valid([]byte("x")) || Valid(nil) {
		t.Fatal("Valid falsch")
	}
	if err := Merge(a.Path, []byte(text)); err != nil {
		t.Fatal(err)
	}
	keys, err := a.Keys(context.Background())
	if err != nil || len(keys) != 2 || keys[0].Recipient != keyA || keys[1].Recipient != keyB {
		t.Fatalf("%+v, %v", keys, err)
	}
}

type brokenReader struct {
	r   io.Reader
	err error
}

func (b *brokenReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err == io.EOF {
		err = b.err
	}
	return n, err
}

// Ein getrenntes Laufwerk ist keine beschädigte Sicherung.
func TestReadErrorIsNotDamage(t *testing.T) {
	s := newService(t)
	enable(t, s)
	data := seal(t, s, bytes.Repeat([]byte{1}, 3<<20))
	gone := errors.New("Laufwerk weg")
	r, err := s.Open(&brokenReader{bytes.NewReader(data[:2<<20]), gone})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, r); !errors.Is(err, gone) || errors.Is(err, ErrDamaged) {
		t.Fatalf("Fehler: %v", err)
	}
}
