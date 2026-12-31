package files

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"oraos/internal/store"
)

func TestCopyMeasure(t *testing.T) {
	e := newEnv(t)
	source := "/DATA/Sammlung"
	const dest = "/tank/media"
	if err := os.Mkdir(filepath.Join(e.data, "Sammlung"), 0755); err != nil {
		t.Fatal(err)
	}
	payload := strings.Repeat("x", 450000)
	write(t, filepath.Join(e.data, "Sammlung", "a"), payload)
	write(t, filepath.Join(e.data, "Sammlung", "leer"), "")
	var m copyMeasure
	copyOnce := func(ctx context.Context) error {
		_, err := e.s.copyOne(ctx, actor, source, dest, CopyOptions{OnConflict: "ask"}, &m)
		return err
	}
	if err := copyOnce(t.Context()); err != nil || m.size != int64(len(payload)) {
		t.Fatalf("Größe %d, %v", m.size, err)
	}
	empty := func() {
		t.Helper()
		entries, err := os.ReadDir(filepath.Join(e.tank, "media"))
		if err != nil || len(entries) != 0 {
			t.Fatalf("Zwischenstände: %v, %v", entries, err)
		}
	}
	empty()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var written int
	m.written = func(n int) { written += n; cancel() }
	if copyOnce(ctx) == nil || written == 0 || written >= len(payload) {
		t.Fatalf("Abbruch bei %d", written)
	}
	empty()
	written = 0
	m.written = func(n int) { written += n }
	if err := copyOnce(t.Context()); err != nil || written != len(payload) {
		t.Fatalf("geschrieben: %d, %v", written, err)
	}
}

func TestCopyMeasureChanged(t *testing.T) {
	for _, change := range []string{"Quelle", "Ziel"} {
		t.Run(change, func(t *testing.T) {
			e := newEnv(t)
			p := filepath.Join(e.data, "Notiz")
			write(t, p, "alt")
			var m copyMeasure
			copyOnce := func() error {
				_, err := e.s.copyOne(t.Context(), actor, "/DATA/Notiz", "/tank/media", CopyOptions{}, &m)
				return err
			}
			if err := copyOnce(); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(e.tank, "media")
			if change == "Quelle" {
				write(t, p, "neuer Inhalt")
			} else {
				if err := os.Rename(dest, dest+"Alt"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(dest, 0755); err != nil {
					t.Fatal(err)
				}
			}
			m.written = func(int) { t.Fatal("geänderte Zuordnung beschrieben") }
			if copyOnce() == nil {
				t.Fatal("eine andere Quelle oder ein anderes Ziel akzeptiert")
			}
		})
	}
}

// Die Rückfrage bleibt beim Schließen des Browsers bestehen. Ein unbeantworteter
// Konflikt darf weder das Ziel verändern noch weitere Kopien dauerhaft sperren.
func TestCopyQuestionTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, a := newLinkEnv(t)
		write(t, filepath.Join(e.data, "bild.png"), "alt")
		paths := []string{"/tank/bild.png", "/tank/media"}
		j, err := e.s.StartCopy(t.Context(), a, paths, "/DATA", nil)
		if err != nil {
			t.Fatal(err)
		}
		state := func(want string) copyStatus {
			t.Helper()
			synctest.Wait()
			got, err := e.s.Store.JobByID(t.Context(), j.ID)
			var view copyResult
			if err != nil || got.State != want || json.Unmarshal(got.Result, &view) != nil {
				t.Fatalf("Auftrag %v, %v", got, err)
			}
			return view.Copy
		}
		time.Sleep(29 * time.Minute)
		q := state(store.JobRunning).Question
		if q == nil {
			t.Fatal("Frage fehlt")
		}
		time.Sleep(time.Minute)
		c := state(store.JobFailed)
		if c.Question != nil || c.Outcome == nil || len(c.Outcome.Left) != len(paths) || e.s.Uploading() {
			t.Fatal(c)
		}
		if err := e.s.AnswerCopy(a.UserID, j.ID, CopyAnswer{ID: q.ID, Choice: "replace"}); err == nil {
			t.Fatal("verspätete Antwort angenommen")
		}
		if b, err := os.ReadFile(filepath.Join(e.data, "bild.png")); err != nil || string(b) != "alt" {
			t.Fatal("Ziel geändert")
		}
	})
}
