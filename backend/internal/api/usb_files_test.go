package api

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"oraos/internal/external"
	"oraos/internal/files"
	"oraos/internal/safeopen"
	"oraos/internal/storage"
)

func TestUSBFiles(t *testing.T) {
	e, _ := toolsEnv(t)
	const root = "/mnt/oraos/temp-backup-21a3501d38c7"
	const api = "/api/v1/files"
	const name = root + "/Fotos/test.txt"
	dir := t.TempDir()
	put(t, dir, map[string]string{"Fotos/test.txt": "USB"})
	if err := os.Symlink("../../outside", filepath.Join(dir, "raus")); err != nil {
		t.Fatal(err)
	}
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := safeopen.MountID(int(d.Fd()))
	d.Close()
	if err != nil {
		t.Fatal(err)
	}
	s := e.srv.Files
	var datasetCalls atomic.Int32
	s.Datasets = func(context.Context) ([]storage.Dataset, error) {
		datasetCalls.Add(1)
		return nil, nil
	}
	s.HostPath = func(p string) string {
		if p == root {
			return dir
		}
		return p
	}
	var current atomic.Uint64
	current.Store(id)
	s.USBMounts = func() []external.USBMount {
		if n := current.Load(); n != 0 {
			return []external.USBMount{{Name: "temp-backup", Path: root, MountID: n}}
		}
		return nil
	}
	e.call("GET", api+"/roots?usb=1", nil, 401, nil)
	e.call("GET", api+"?path="+root, nil, 401, nil)
	fromUSB := map[string]string{"path": root + "/Fotos", "destination": "/DATA"}
	toUSB := map[string]string{"path": "/DATA/Fotos", "destination": root}
	e.call("POST", api+"/copy", fromUSB, 401, nil)
	e.setup()
	checkRoots := func(query string, n int) {
		t.Helper()
		var res struct{ Roots []files.Root }
		e.call("GET", api+"/roots"+query, nil, 200, &res)
		if len(res.Roots) != n || res.Roots[0].Kind != "system" {
			t.Fatalf("roots%s: %+v", query, res.Roots)
		}
		if n > 1 {
			r := res.Roots[1]
			if r.Path != root || r.Kind != "usb" || r.Name != "temp-backup" || r.TotalBytes == 0 {
				t.Fatalf("USB: %+v", r)
			}
		}
	}
	checkRoots("", 1)
	checkRoots("?usb=1", 2)
	before := datasetCalls.Load()
	var poll struct {
		Roots     []files.Root
		Favorites []files.Favorite
	}
	e.call("GET", api+"/roots?usb=only", nil, 200, &poll)
	if len(poll.Roots) != 1 || poll.Roots[0].Path != root || poll.Favorites == nil || len(poll.Favorites) != 0 {
		t.Fatalf("USB-Abfrage: %+v", poll)
	}
	if before == 0 || datasetCalls.Load() != before {
		t.Fatal("Die USB-Aktualisierung darf keine ZFS-Abfragen auslösen")
	}
	var l files.Listing
	e.call("GET", api+"?path="+root+"/Fotos", nil, 200, &l)
	if l.Root.Kind != "usb" || len(l.Entries) != 1 || l.Entries[0].Name != "test.txt" {
		t.Fatalf("Inhalt: %+v", l)
	}
	e.call("GET", api+"/download?path="+name, nil, 200, nil)
	var result struct{ Path string }
	e.call("POST", api+"/copy", fromUSB, 201, &result)
	if result.Path != "/DATA/Fotos" {
		t.Fatalf("USB-Import: %q", result.Path)
	}
	e.call("POST", api+"/copy", toUSB, 201, &result)
	if result.Path != root+"/Fotos (2)" {
		t.Fatalf("USB-Export: %q", result.Path)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "Fotos (2)", "test.txt")); err != nil || string(b) != "USB" {
		t.Fatalf("USB-Kopie: %q, %v", b, err)
	}
	// Auch nach Ende der Anfrage bleibt die USB-Freigabe an den
	// Datei-Auftrag gebunden. Andere Module bekommen sie dadurch nicht.
	e.call("POST", api+"/folder", map[string]string{"path": "/DATA", "name": "Import"}, 201, nil)
	var job executeResponse
	e.call("POST", copyJobsURL, map[string]any{"paths": []string{name}, "destination": "/DATA/Import"}, 202, &job)
	if j := waitCopy(t, e, job.JobID, "finished", ""); j.State != "done" || j.Result.Copy.Bytes != 3 {
		t.Fatalf("USB-Auftrag: %+v", j)
	}
	// Der Dialog selbst legt nichts an. Auch Änderungen im bereits vorhandenen
	// Ordner erfordern eine neue Bestätigung, bevor dessen Inhalt ersetzt wird.
	put(t, dir, map[string]string{"Fotos/test.txt": "alt", "Fotos/nur-hier": "eins"})
	req := map[string]string{"path": "/DATA/Fotos", "destination": root, "onConflict": "ask"}
	var reply struct {
		Conflict struct{ Kind, ReplaceToken string }
	}
	e.call("POST", api+"/copy", req, 200, &reply)
	token := reply.Conflict.ReplaceToken
	if reply.Conflict.Kind != "dir" || token == "" {
		t.Fatalf("fehlende Ordnerauswahl: %+v", reply)
	}
	req["onConflict"] = "replace"
	e.fail("POST", api+"/copy", req, 400, "bad_copy_options")
	req["replaceToken"] = token
	put(t, dir, map[string]string{"Fotos/nur-hier": "später geändert"})
	e.call("POST", api+"/copy", req, 200, &reply)
	if reply.Conflict.ReplaceToken == token || reply.Conflict.ReplaceToken == "" {
		t.Fatal("veraltete Bestätigung")
	}
	if b, err := os.ReadFile(filepath.Join(dir, "Fotos/test.txt")); err != nil || string(b) != "alt" {
		t.Fatalf("ohne Bestätigung verändert: %q, %v", b, err)
	}
	req["replaceToken"] = reply.Conflict.ReplaceToken
	e.call("POST", api+"/copy", req, 201, &result)
	if b, err := os.ReadFile(filepath.Join(dir, "Fotos/test.txt")); err != nil || string(b) != "USB" || result.Path != root+"/Fotos" {
		t.Fatalf("Ersetzen: %q, %v, %q", b, err, result.Path)
	}
	if _, err := os.Stat(filepath.Join(dir, "Fotos/nur-hier")); !os.IsNotExist(err) {
		t.Fatal("unerwartet zusammengeführt")
	}
	var trash files.TrashListing
	e.call("GET", api+"/trash", nil, 200, &trash)
	if len(trash.Items) != 1 || trash.Items[0].Path != root+"/Fotos" {
		t.Fatalf("alte Version fehlt: %+v", trash)
	}
	item := trash.Items[0]
	e.call("POST", api+"/trash/restore", map[string]string{"base": item.Base, "id": item.ID}, 200, &result)
	if b, err := os.ReadFile(filepath.Join(dir, "Fotos (3)/nur-hier")); err != nil || string(b) != "später geändert" {
		t.Fatalf("alte Version: %q, %v", b, err)
	}
	e.call("POST", api+"/folder", map[string]string{"path": root, "name": "Neu"}, 201, nil)
	if _, err := os.Stat(filepath.Join(dir, "Neu")); err != nil {
		t.Fatal(err)
	}
	// Keine App-/VM-Pfade oder öffentlichen Links von austauschbaren Medien.
	if _, err := s.HostDir(t.Context(), root); err == nil {
		t.Fatal("HostDir akzeptiert USB")
	}
	e.fail("POST", api+"/links", map[string]any{"path": name, "expiresAt": time.Now().UTC().Add(time.Hour)}, 404, "path_not_found")
	for _, p := range []string{"/mnt/oraos", root + "2", root + "/../andere", root + "/.oraos-trash"} {
		e.fail("GET", api+"?path="+p, nil, 404, "path_not_found")
	}
	e.fail("GET", api+"?path="+root+"/raus", nil, 403, "outside_root")
	e.fail("GET", api+"?path="+root+"/../../../DATA", nil, 404, "path_not_found")
	// Entzug während des Kopierens, nachdem die Datei bereits geöffnet wurde.
	// Eine nicht mehr verfügbare Quelle darf kein fertiges Ergebnis erzeugen.
	original := s.Protected
	s.Protected = func(context.Context) map[string]string {
		current.Add(1)
		return nil
	}
	e.call("POST", api+"/copy", map[string]string{"path": name, "destination": "/DATA"}, 409, nil)
	s.Protected = original
	e.call("GET", api+"/download?path=/DATA/test.txt", nil, 404, nil)
	e.call("POST", api+"/copy", fromUSB, 404, nil)
	e.call("POST", api+"/copy", toUSB, 404, nil)
	checkRoots("?usb=1", 1)
	e.call("GET", api+"/download?path="+name, nil, 404, nil)
	current.Store(0)
	checkRoots("?usb=1", 1)
	e.call("GET", api+"/roots?usb=only", nil, 200, &poll)
	if poll.Roots == nil || len(poll.Roots) != 0 {
		t.Fatalf("USB nach Trennung: %+v", poll)
	}
	e.call("GET", api+"?path="+root, nil, 404, nil)
	e.call("POST", api+"/folder", map[string]string{"path": root, "name": "Falsch"}, 404, nil)
	if _, err := os.Stat(filepath.Join(dir, "Falsch")); !os.IsNotExist(err) {
		t.Fatal("In den verlassenen Einhängepunkt geschrieben")
	}
}
