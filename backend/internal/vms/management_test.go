package vms

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"oraos/internal/plans"
)

func change(c Config) Edit {
	return Edit{Name: c.Name, CPUs: c.CPUs, Memory: c.Memory, Disk: c.Disk, Autostart: &c.Autostart, StartOrder: &c.StartOrder, StartDelay: &c.StartDelay, LAN: &c.LAN}
}

func TestEdit(t *testing.T) {
	s, runner, c := setup(t)
	dir, want := guest(t, s, c)
	ctx := t.Context()
	runner.On(stopped(t), status("active", "eins")).On(stopped(t), status("inactive", ""))
	_, err := s.Edit(ctx, boss, testID, change(c))
	wantCode(t, err, "vm_running")
	c.Name, c.CPUs, c.Memory, c.Autostart, c.StartOrder, c.StartDelay = "Gast neu", 3, 1024, true, 2, 30
	v, err := s.Edit(ctx, boss, testID, change(c))
	if err != nil || v.Config != c || v.MAC != "52:54:00:01:23:45" {
		t.Fatalf("VM %+v, %v", v, err)
	}
	checkGuest(t, dir, c, want)
	for _, tc := range []struct {
		adjust func(*Edit)
		code   string
	}{
		{func(e *Edit) { *e.StartDelay = 601 }, "vm_autostart"},
		{func(e *Edit) { *e.StartOrder = -1 }, "vm_autostart"},
		{func(e *Edit) { e.LAN = nil }, "vm_edit"},
		{func(e *Edit) { *e.LAN = "../bad" }, "vm_lan"},
		{func(e *Edit) { *e.LAN = "lo" }, "vm_lan"},
		{func(e *Edit) { e.Disk = 3 }, "vm_space"},
	} {
		in := change(c)
		tc.adjust(&in)
		_, err = s.Edit(ctx, boss, testID, in)
		wantCode(t, err, tc.code)
	}
	if s.Busy() || s.Saving() {
		t.Fatal("Bearbeitung hat Sperre nicht freigegeben")
	}
	v, err = s.load(testID)
	if err != nil || v.Config != c {
		t.Fatalf("Änderung trotz Abweisung: %+v, %v", v, err)
	}
	if strings.Contains((VM{ID: testID, Config: Config{LAN: "eth0\nPROFILE=fehler"}}).hardware(false, ""), "fehler") {
		t.Fatal("ungeprüfte Schnittstelle")
	}
	if !strings.Contains((VM{ID: testID, Config: Config{LAN: "enp1s0"}}).hardware(false, ""), "\nLAN=enp1s0\n") {
		t.Fatal("Netzwerk fehlt")
	}
}

func TestGrowAndRecover(t *testing.T) {
	s, runner, c := setup(t)
	dir, _ := guest(t, s, c)
	runner.On(stopped(t), status("inactive", ""))
	c.Disk = 2
	v, err := s.Edit(t.Context(), boss, testID, change(c))
	if err != nil || v.Config != c {
		t.Fatalf("Vergrößerung: %+v, %v", v, err)
	}
	disk := filepath.Join(dir, "disk.raw")
	f, err := os.Open(disk)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() != 2*gib {
		t.Fatalf("Größe: %v, %v", fi, err)
	}
	b := make([]byte, 4)
	if _, err := f.ReadAt(b, gib-4); err != nil || string(b) != "Ende" {
		t.Fatal("Bisherige Daten fehlen")
	}
	in := change(c)
	in.Disk = 1
	_, err = s.Edit(t.Context(), boss, testID, in)
	wantCode(t, err, "vm_shrink")
	// Abbruch vor bzw. nach dem Reservieren der zusätzlichen Blöcke.
	next := c
	next.Disk = 3
	buf, _ := json.Marshal(next)
	for _, size := range []int64{2 * gib, 2*gib + 4096, 3 * gib} {
		if err := save(dir, "grow.json", buf); err != nil {
			t.Fatal(err)
		}
		expected := c
		if err := os.Truncate(disk, size); err != nil {
			t.Fatal(err)
		}
		if size == 3*gib {
			expected = next
		}
		cleanupInterrupted(s.dir)
		got, err := s.load(testID)
		if err != nil || got.Config != expected {
			t.Fatalf("Abbruch bei %d: %+v, %v", size, got, err)
		}
		if fi, err := f.Stat(); err != nil || fi.Size() != int64(expected.Disk)*gib {
			t.Fatalf("Platte nach Abbruch bei %d: %v, %v", size, fi, err)
		}
		if _, err := f.ReadAt(b, gib-4); err != nil || string(b) != "Ende" {
			t.Fatal("Daten nach abgebrochener Vergrößerung fehlen")
		}
		if _, err := os.Stat(filepath.Join(dir, "grow.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Rest: %v", err)
		}
	}
}

func TestGrowUnexpectedSize(t *testing.T) {
	s, runner, c := setup(t)
	dir, _ := guest(t, s, c)
	runner.On(stopped(t), status("inactive", ""))
	next := c
	next.Disk = 2
	buf, _ := json.Marshal(next)
	if err := save(dir, "grow.json", buf); err != nil {
		t.Fatal(err)
	}
	disk := filepath.Join(dir, "disk.raw")
	for _, size := range []int64{3 * gib, gib - 4096} {
		if err := os.Truncate(disk, size); err != nil {
			t.Fatal(err)
		}
		if err := finishGrowth(dir); err == nil {
			t.Fatalf("Unerwartete Größe %d akzeptiert", size)
		}
		if fi, err := os.Stat(disk); err != nil || fi.Size() != size {
			t.Fatal("Platte außerhalb des erlaubten Bereichs verändert")
		}
		edit := change(c)
		edit.Name = "Andere VM"
		_, err := s.Edit(t.Context(), boss, testID, edit)
		wantCode(t, err, "vm_disk")
		v, err := s.load(testID)
		if err != nil || v.Config != c {
			t.Fatal("Offene Vergrößerung überschrieben")
		}
	}
}

func TestAutostartOnce(t *testing.T) {
	s, runner, c := setup(t)
	c.Autostart = true
	c.StartOrder, c.StartDelay = 5, 10
	fixture(t, s, c)
	for id, name := range map[string]string{"aaaaaaaaaaaaaaaa": "Alice", "bbbbbbbbbbbbbbbb": "Bob", "cccccccccccccccc": "Clara"} {
		dir := filepath.Join(s.dir, id)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		other := c
		other.Name = name
		other.Autostart = name != "Clara"
		if name == "Bob" {
			other.StartOrder = 1
		}
		if err := config(dir, other); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(t.TempDir(), "boot")
	queue, err := s.bootQueue(marker)
	if err != nil || len(queue) != 3 || queue[0].Name != "Bob" || queue[1].Name != "Alice" || queue[2].StartDelay != 10 {
		t.Fatalf("Reihenfolge: %+v, %v", queue, err)
	}
	if again, err := s.bootQueue(marker); err != nil || len(again) > 0 {
		t.Fatal("Doppelter Autostart")
	}
	runner.On(stopped(t), status("inactive", ""))
	if err := s.Action(t.Context(), boss, testID, Request{Action: "eject"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.pending[testID]; ok {
		t.Fatal("Manuelle Aktion hat den geplanten Start nicht aufgehoben")
	}
	if err := s.action(t.Context(), boss, testID, Request{Action: "start"}, true); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotLifecycle(t *testing.T) {
	s, runner, c := setup(t)
	ctx := t.Context()
	a := plans.Actor{Admin: true, SessionID: 7}
	dir, want := guest(t, s, c)
	runner.On(stopped(t), status("active", "läuft")).On(stopped(t), status("inactive", ""))
	_, err := s.CreateSnapshot(ctx, a, testID, "Eins")
	wantCode(t, err, "vm_running")
	old, err := s.Preview(ctx, a, testID, "delete")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := s.CreateSnapshot(ctx, a, testID, "Eins")
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.Action(ctx, a, testID, Request{Action: "delete", Token: old.Token, Confirm: c.Name}), "vm_preview")
	items, err := s.Snapshots(testID)
	if err != nil || len(items) != 1 || items[0] != snap || snap.Size <= 0 || snap.Disk != 1 || snap.Name != "Eins" {
		t.Fatalf("Liste: %+v, %v", items, err)
	}
	_, err = s.CreateSnapshot(ctx, a, testID, "eins")
	wantCode(t, err, "vm_exists")
	changed := c
	changed.Name, changed.CPUs, changed.Memory, changed.Autostart = "Neu", 1, 1024, true
	if _, err = s.Edit(ctx, a, testID, change(changed)); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "boot.iso"), []byte("Neue ISO"), 0600); err != nil {
		t.Fatal(err)
	}
	want["boot.iso"] = []byte("Neue ISO")
	disk := filepath.Join(dir, "disk.raw")
	f, err := os.OpenFile(disk, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Write([]byte("Neue Daten"))
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Action: "snapshot-restore", SnapshotID: snap.ID, Confirm: changed.Name}
	preview, err := s.PreviewAction(ctx, a, testID, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Token = preview.Token
	wrong := req
	wrong.SnapshotID = "ffffffffffffffff"
	wantCode(t, s.Action(ctx, a, testID, wrong), "vm_preview")
	wantCode(t, s.Action(ctx, boss, testID, req), "vm_preview")
	wrong = req
	wrong.Action = "snapshot-delete"
	wantCode(t, s.Action(ctx, a, testID, wrong), "vm_preview")
	if err = s.Action(ctx, a, testID, req); err != nil {
		t.Fatal(err)
	}
	wantCode(t, s.Action(ctx, a, testID, req), "vm_preview")
	got, err := s.load(testID)
	c.Name, c.Autostart = changed.Name, true
	if err != nil || got.Config != c {
		t.Fatalf("Wiederherstellung: %+v, %v", got, err)
	}
	checkGuest(t, dir, c, want)

	// Ein beschädigter Snapshot darf die funktionierende VM nicht ersetzen.
	path := filepath.Join(dir, snapshotFile(snap.ID))
	if err = os.Truncate(path, snap.Size/2); err != nil {
		t.Fatal(err)
	}
	preview, err = s.PreviewAction(ctx, a, testID, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Token = preview.Token
	if err = s.Action(ctx, a, testID, req); err == nil {
		t.Fatal("Defektes Archiv akzeptiert")
	}
	checkGuest(t, dir, c, want)
	if s.Busy() || s.Saving() {
		t.Fatal("VM bleibt gesperrt")
	}
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	if list, err := s.Snapshots(testID); err != nil || len(list) != 1 || list[0].Disk != 0 {
		t.Fatalf("Defekter Snapshot nicht einzeln löschbar: %+v, %v", list, err)
	}
	_, err = s.PreviewAction(ctx, a, testID, req)
	wantCode(t, err, "vm_snapshot")
	req.Action = "snapshot-delete"
	preview, err = s.PreviewAction(ctx, a, testID, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Token = preview.Token
	if err = s.Action(ctx, a, testID, req); err != nil {
		t.Fatal(err)
	}
	if list, err := s.Snapshots(testID); err != nil || len(list) > 0 {
		t.Fatal("Snapshot noch vorhanden")
	}
	checkGuest(t, dir, c, want)
}

func TestSnapshotCancelled(t *testing.T) {
	s, runner, c := setup(t)
	runner.On(stopped(t), status("inactive", ""))
	dir, want := guest(t, s, c)
	before := names(t, s.dir)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.CreateSnapshot(ctx, boss, testID, "Abbruch"); err == nil {
		t.Fatal("abgebrochene Kopie wurde veröffentlicht")
	}
	if s.Busy() || s.Saving() || !slices.Equal(names(t, s.dir), before) {
		t.Fatal("Reste nach Abbruch")
	}
	checkGuest(t, dir, c, want)
}
