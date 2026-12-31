package zevent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type rec struct {
	mu     sync.Mutex
	notes  []string
	events []string
	done   chan struct{}
}

func (r *rec) Notify(_ context.Context, level, title, msg, source string) {
	r.mu.Lock()
	r.notes = append(r.notes, level+"|"+title+"|"+msg+"|"+source)
	r.mu.Unlock()
	r.done <- struct{}{}
}

func (r *rec) Publish(kind string, _ any) {
	r.mu.Lock()
	r.events = append(r.events, kind)
	r.mu.Unlock()
}

func TestFromEnvAndDescribe(t *testing.T) {
	env := map[string]string{
		"ZEVENT_CLASS": "resource.fs.zfs.statechange", "ZEVENT_POOL": "tank\n",
		"ZEVENT_VDEV_PATH": "/dev/disk/by-id/ata-WD-BBB222-part1", "ZEVENT_VDEV_STATE_STR": "faulted",
	}
	e := FromEnv(func(k string) string { return env[k] })
	if e.Subclass != "statechange" || e.Pool != "tank" || e.VdevState != "FAULTED" {
		t.Fatalf("%+v", e)
	}
	lvl, title, msg := Describe(e)
	if lvl != "critical" || title != "Eine Festplatte ist ausgefallen" || !strings.Contains(msg, "ata-WD-BBB222-part1") {
		t.Fatalf("%s %s %s", lvl, title, msg)
	}
	if _, title, _ := Describe(Event{Subclass: "statechange", VdevState: "ONLINE"}); title != "" {
		t.Fatal("ONLINE meldet etwas")
	}
	if lvl, _, _ := Describe(Event{Subclass: "checksum"}); lvl != "warning" {
		t.Fatal(lvl)
	}
	if lvl, _, _ := Describe(Event{Subclass: "scrub_finish", Pool: "tank"}); lvl != "info" {
		t.Fatal(lvl)
	}
}

func TestTopology(t *testing.T) {
	calls := 0
	l := &Listener{OnTopology: func() { calls++ }}
	for _, kind := range []string{"pool_import", "vdev_add", "resilver_finish", "pool_export", "config_sync"} {
		l.Handle(t.Context(), Event{Subclass: kind})
	}
	for _, kind := range []string{"scrub_start", "scrub_finish", "checksum", "history_event"} {
		l.Handle(t.Context(), Event{Subclass: kind})
	}
	if calls != 5 {
		t.Fatalf("Inventur %d statt 5 Mal angefordert", calls)
	}
}

func TestSocket(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "zev")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "events.sock")
	r := &rec{done: make(chan struct{}, 4)}
	l := &Listener{Path: path, Notify: r, Events: r}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- l.Serve(ctx) }()
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(path); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("Socket: %v %v", fi, err)
	}
	if err := Send(ctx, path, Event{Class: "sysevent.fs.zfs.scrub_finish", Pool: "tank"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.done:
	case <-time.After(3 * time.Second):
		t.Fatal("keine Meldung")
	}
	r.mu.Lock()
	if len(r.notes) != 1 || !strings.HasPrefix(r.notes[0], "info|Prüfung abgeschlossen|") || !strings.HasSuffix(r.notes[0], "|zfs") ||
		len(r.events) != 1 || r.events[0] != "pool.changed" {
		t.Fatalf("%v %v", r.notes, r.events)
	}
	r.mu.Unlock()
	cancel()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
