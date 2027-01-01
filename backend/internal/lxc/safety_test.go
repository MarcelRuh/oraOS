package lxc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDirectoryBudget(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "gross")
	if err := os.WriteFile(outside, make([]byte, 8192), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "innen"), make([]byte, 1024), 0600); err != nil {
		t.Fatal(err)
	}
	if err := fitsDirectory(t.Context(), dir, 4096); err != nil {
		t.Fatalf("Link gefolgt: %v", err)
	}
	if err := fitsDirectory(t.Context(), dir, 4095); err == nil {
		t.Fatal("zu wenig Platz nicht erkannt")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := fitsDirectory(ctx, dir, 4096); !errors.Is(err, context.Canceled) {
		t.Fatalf("Abbruch: %v", err)
	}
}

func TestRestoreArchiveChecksBeforeImport(t *testing.T) {
	s := New(nil, nil, nil, false)
	s.dir = t.TempDir()
	id := token()
	dir := filepath.Join(s.dir, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s.http = &http.Client{Transport: stageTransport(func(*http.Request) (*http.Response, error) {
		t.Error("Unerwartete Anfrage an Incus")
		return nil, errors.New("unerwartet")
	})}
	content := []byte("backup")
	meta, err := json.Marshal(manifest{Backup: Backup{ID: id, Name: "test", Size: int64(len(content))}, Pool: "oraos-local", SHA256: fmt.Sprintf("%x", sha256.Sum256(content))})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "info.json"), meta, 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "backup.tar.gz")
	q := Request{Action: "restore", Name: id, Target: "neu"}
	t.Run("cancel", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		_, run, err := s.prepareBackup(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		if err := run(); !errors.Is(err, context.Canceled) {
			t.Fatalf("abgebrochene Prüfsumme: %v", err)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		other := filepath.Join(t.TempDir(), "anderes-archiv")
		if err := os.WriteFile(other, content, 0600); err != nil {
			t.Fatal(err)
		}
		link := path + ".tmp"
		if err := os.Symlink(other, link); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(link, path); err != nil {
			t.Fatal(err)
		}
		_, run, err := s.prepareBackup(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		if run() == nil {
			t.Fatal("Link statt Archiv angenommen")
		}
	})
}

func TestDamagedEntryDoesNotHideBackups(t *testing.T) {
	s := New(nil, nil, nil, false)
	s.dir = t.TempDir()
	good, bad := token(), token()
	for _, id := range []string{good, bad, token()} {
		if err := os.Mkdir(filepath.Join(s.dir, id), 0700); err != nil {
			t.Fatal(err)
		}
	}
	meta, _ := json.Marshal(manifest{Backup: Backup{ID: good, Name: "test", Size: 3}, Pool: "oraos-local", SHA256: strings.Repeat("0", 64)})
	for id, data := range map[string][]byte{bad: []byte("{"), good: meta} {
		if err := os.WriteFile(filepath.Join(s.dir, id, "info.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if all, err := s.backups(); err != nil || len(all) != 1 || all[0].ID != good {
		t.Fatalf("Liste: %v %v", all, err)
	}
	if err := s.removeBackup(good); err != nil {
		t.Fatal(err)
	}
	if all, err := s.backups(); err != nil || len(all) != 0 {
		t.Fatalf("Löschen: %v %v", all, err)
	}
}

type stageTransport func(*http.Request) (*http.Response, error)

func (f stageTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCleanOnlyMarkedImports(t *testing.T) {
	s := New(nil, nil, nil, false)
	s.dir = t.TempDir()
	own, other := token(), token()
	for _, id := range []string{own, other} {
		if nameRE.MatchString(stagePrefix + id) {
			t.Fatal("Zwischenstand im Namensraum der Gäste")
		}
		if err := os.Mkdir(filepath.Join(s.dir, markerPrefix+id), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var deletes int
	s.http = &http.Client{Transport: stageTransport(func(r *http.Request) (*http.Response, error) {
		var meta any
		if r.Method == "GET" && r.URL.Path == "/1.0/projects/oraos" {
			meta = object{"name": project, "description": owner, "config": fields{"features.images": "true", "features.profiles": "true", "features.storage.volumes": "true", "features.networks": "false"}}
		} else {
			name := strings.TrimPrefix(r.URL.Path, "/1.0/instances/")
			if r.URL.Query().Get("project") != project || (name != stagePrefix+own && name != stagePrefix+other) {
				t.Fatalf("unerwartetes Ziel: %s", r.URL)
			}
			switch r.Method {
			case "GET":
				cfg := fields{"security.privileged": "false"}
				if name == stagePrefix+own {
					cfg[managed] = "true"
				}
				meta = object{"type": "container", "name": name, "status": "Stopped", "config": cfg}
			case "DELETE":
				if name != stagePrefix+own {
					t.Fatal("fremder Container gelöscht")
				}
				deletes++
			default:
				t.Fatal(r.Method)
			}
		}
		b, _ := json.Marshal(object{"type": "sync", "metadata": meta})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
	})}
	s.cleanImports()
	if deletes != 1 {
		t.Fatalf("%d Löschungen", deletes)
	}
	if _, err := os.Stat(filepath.Join(s.dir, markerPrefix+own)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("erledigter Eintrag noch vorhanden")
	}
	if _, err := os.Stat(filepath.Join(s.dir, markerPrefix+other)); err != nil {
		t.Fatal("unbekannter Eintrag entfernt")
	}
}

func TestScheduledRequiresArchive(t *testing.T) {
	s := New(nil, nil, nil, false)
	s.dir = t.TempDir()
	now := time.Now()
	x := instance{Name: "web", Config: fields{"volatile.uuid": "orig"}}
	id := token()
	dir := filepath.Join(s.dir, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	m := manifest{Backup: Backup{ID: id, Name: x.Name, Size: 4, Created: now}, Pool: "oraos-local", Instance: "orig", Auto: true, SHA256: strings.Repeat("0", 64)}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "info.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"", "ab", "abcd"} {
		if data != "" {
			if err = os.WriteFile(filepath.Join(dir, "backup.tar.gz"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		h, err := s.scheduledHistory()
		if err != nil {
			t.Fatal(err)
		}
		if old, due := retention(h, x, now); len(old) != 0 || due != (len(data) != 4) {
			t.Fatalf("Archivgröße %d, fällig %v, Löschliste %v", len(data), due, old)
		}
		if listed, err := s.backups(); err != nil || len(listed) != 1 {
			t.Fatal("Eintrag nicht mehr löschbar", listed, err)
		}
	}
}
