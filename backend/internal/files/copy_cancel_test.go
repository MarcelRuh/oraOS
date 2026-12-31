package files

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"oraos/internal/store"
)

func TestCopyCancel(t *testing.T) {
	for _, phase := range []string{"scanning", "copying", "replace"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e, a := newLinkEnv(t)
				ctx := t.Context()
				src := filepath.Join(e.tank, "Filme", "film")
				if err := os.Mkdir(filepath.Dir(src), 0755); err != nil {
					t.Fatal(err)
				}
				write(t, src, strings.Repeat("x", 2*copyBlock))
				dest := filepath.Join(e.data, "Filme")
				if phase == "replace" {
					if err := os.Mkdir(dest, 0755); err != nil {
						t.Fatal(err)
					}
					write(t, filepath.Join(dest, "alt"), "Original")
				}

				// Den Auftrag bei der Vorbereitung oder nach dem ersten geschriebenen
				// Block anhalten. Die virtuelle Uhr überbrückt die Fortschrittsdrossel.
				resume := make(chan struct{})
				release := sync.OnceFunc(func() { close(resume) })
				defer release()
				notify := func(id string) {
					j, err := e.s.Store.JobByID(ctx, id)
					var r copyResult
					if err != nil || json.Unmarshal(j.Result, &r) != nil {
						t.Errorf("Fortschritt fehlt: %v", err)
						return
					}
					c := r.Copy
					switch {
					case phase == "scanning" && c.Phase == "scanning", c.Phase == "copying" && c.Bytes > 0:
						<-resume
					case c.Phase == "copying":
						time.Sleep(time.Second)
					}
				}
				paths := []string{"/tank/Filme", "/tank/bild.png"}
				j, err := e.s.StartCopy(ctx, a, paths, "/DATA", notify)
				if err != nil {
					t.Fatal(err)
				}
				state := func(want string) store.Job {
					t.Helper()
					synctest.Wait()
					got, err := e.s.Store.JobByID(ctx, j.ID)
					if err != nil || got.State != want {
						t.Fatalf("Auftrag %v, %v", got, err)
					}
					return got
				}
				// Die Rückfrage erst beantworten, dann mitten im Ersetzen abbrechen.
				if phase == "replace" {
					time.Sleep(2 * time.Second)
					var r copyResult
					if json.Unmarshal(state(store.JobRunning).Result, &r) != nil || r.Copy.Question == nil {
						t.Fatal("Rückfrage fehlt")
					}
					if err := e.s.AnswerCopy(a.UserID, j.ID, CopyAnswer{ID: r.Copy.Question.ID, Choice: "replace"}); err != nil {
						t.Fatal(err)
					}
				}
				time.Sleep(2 * time.Second)
				current := state(store.JobRunning)
				var r copyResult
				if json.Unmarshal(current.Result, &r) != nil || phase != "scanning" && r.Copy.Bytes != copyBlock {
					t.Fatalf("falscher Zeitpunkt: %+v", r.Copy)
				}
				if e.s.CancelCopy(a.UserID+1, j.ID) == nil || e.s.CancelCopy(a.UserID, "veraltet") == nil {
					t.Fatal("ungültiger Abbruch angenommen")
				}
				for range 2 {
					if err := e.s.CancelCopy(a.UserID, j.ID); err != nil {
						t.Fatal(err)
					}
				}
				if json.Unmarshal(e.s.CopyJobView(current, a.UserID, true), &r) != nil || r.Copy.Phase != "stopping" || r.Copy.Question != nil {
					t.Fatal("Abbruch nach Neuladen nicht sichtbar")
				}
				release()
				var done copyResult
				if json.Unmarshal(state(store.JobDone).Result, &done) != nil || !done.Cancelled || done.Copy.Bytes != 0 ||
					done.Copy.Outcome == nil || !slices.Equal(done.Copy.Outcome.Stopped, paths) || e.s.Uploading() {
					t.Fatalf("Abbruch nicht abgeschlossen: %+v", done)
				}
				entries, err := e.s.Store.AuditList(ctx, 0, 10)
				if err != nil || len(entries) != 1 || entries[0].Action != JobCopy || entries[0].Event != "cancelled" {
					t.Fatalf("Abbruch im Protokoll: %+v, %v", entries, err)
				}
				if fi, err := os.Stat(src); err != nil || fi.Size() != 2*copyBlock {
					t.Fatal("Quelle verändert")
				}
				if phase == "replace" {
					if b, err := os.ReadFile(filepath.Join(dest, "alt")); err != nil || string(b) != "Original" {
						t.Fatal("Original ersetzt")
					}
				} else if _, err := os.Stat(dest); !os.IsNotExist(err) {
					t.Fatal("unvollständiger Zielordner")
				}
				if tmp, err := filepath.Glob(filepath.Join(e.data, ".oraos-upload-*")); err != nil || len(tmp) > 0 {
					t.Fatal("Zwischenstände übrig", tmp, err)
				}
			})
		})
	}
}
