package apps

// Teure Vorbereitungen der Testumgebung laufen nur einmal je Testlauf: Katalog
// einlesen und Datenbank migrieren. Die Vorlagen verlassen diese Datei nie,
// jeder Test bekommt eine eigene, vollständige Kopie.

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"

	"oraos/internal/store"
)

var catalogTemplate = sync.OnceValues(LoadCatalog)

// testCatalog liefert eine eigene Kopie des eingebauten Katalogs.
func testCatalog(t *testing.T) *Catalog {
	t.Helper()
	tpl, err := catalogTemplate()
	if err != nil {
		t.Fatal(err)
	}
	c := &Catalog{apps: make([]*Manifest, 0, len(tpl.apps)), byID: make(map[string]*Manifest, len(tpl.byID))}
	for _, m := range tpl.apps {
		m = cloneManifest(m)
		c.apps = append(c.apps, m)
		c.byID[m.ID] = m
	}
	return c
}

// cloneManifest kopiert ein Manifest samt allem, worauf es zeigt. Fehlt hier
// ein neues Feld, meldet es TestCatalogCopyIsIndependent.
func cloneManifest(m *Manifest) *Manifest {
	c := *m
	c.Category = slices.Clone(m.Category)
	c.Web = clonePtr(m.Web)
	c.Ports = slices.Clone(m.Ports)
	for i := range c.Ports {
		c.Ports[i].Description = clonePtr(c.Ports[i].Description)
	}
	c.Volumes = slices.Clone(m.Volumes)
	for i := range c.Volumes {
		c.Volumes[i].Description = clonePtr(c.Volumes[i].Description)
	}
	c.Env = slices.Clone(m.Env)
	c.Requirements.Arch = slices.Clone(m.Requirements.Arch)
	c.Requirements.Devices = slices.Clone(m.Requirements.Devices)
	c.Notes = clonePtr(m.Notes)
	c.Settings = slices.Clone(m.Settings)
	c.Compose = slices.Clone(m.Compose)
	c.IconData = slices.Clone(m.IconData)
	c.compat.arch = slices.Clone(m.compat.arch)
	c.compat.reason = maps.Clone(m.compat.reason)
	return &c
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// dbTemplate ist eine frisch migrierte, leere Datenbank.
var dbTemplate = sync.OnceValues(func() (raw []byte, err error) {
	dir, err := os.MkdirTemp("", "oraos-apps-db-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	st, err := store.Open(context.Background(), dir, nil)
	if err != nil {
		return nil, err
	}
	if err := st.Close(); err != nil {
		return nil, err
	}
	// Nach dem Schließen muss alles in der Hauptdatei stehen.
	file := filepath.Join(dir, store.FileName)
	if _, err := os.Stat(file + "-wal"); !errors.Is(err, fs.ErrNotExist) {
		return nil, errors.Join(errors.New("WAL der Vorlage nicht übernommen"), err)
	}
	return os.ReadFile(file)
})

// openTestStore öffnet in dir eine eigene Datenbank. store.Open prüft dabei
// wie immer den Stand der Migrationen.
func openTestStore(t *testing.T, dir string) *store.Store {
	t.Helper()
	raw, err := dbTemplate()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, store.FileName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// Die Kopie entspricht dem echten Katalog und teilt keinen Speicher mit der
// Vorlage: Kein Test kann den Katalog eines anderen verändern.
func TestCatalogCopyIsIndependent(t *testing.T) {
	want, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := catalogTemplate()
	if err != nil {
		t.Fatal(err)
	}
	got := testCatalog(t)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("Kopie weicht vom eingebauten Katalog ab")
	}
	for i, m := range got.apps {
		if got.byID[m.ID] != m {
			t.Errorf("%s: Liste und Verzeichnis zeigen auf verschiedene Einträge", m.ID)
		}
		checkNotShared(t, m.ID, reflect.ValueOf(m), reflect.ValueOf(tpl.apps[i]))
	}
}

// checkNotShared vergleicht zwei gleich aufgebaute Werte und meldet jeden
// Zeiger, jede Liste und jede Map, die beide gemeinsam nutzen.
func checkNotShared(t *testing.T, at string, a, b reflect.Value) {
	t.Helper()
	switch a.Kind() {
	case reflect.Pointer:
		if a.IsNil() {
			return
		}
		if a.Pointer() == b.Pointer() {
			t.Errorf("%s: gemeinsam genutzt", at)
			return
		}
		checkNotShared(t, at, a.Elem(), b.Elem())
	case reflect.Struct:
		for i := range a.NumField() {
			checkNotShared(t, at+"."+a.Type().Field(i).Name, a.Field(i), b.Field(i))
		}
	case reflect.Slice:
		if a.Len() == 0 {
			return
		}
		if a.Pointer() == b.Pointer() {
			t.Errorf("%s: gemeinsam genutzt", at)
			return
		}
		if a.Type().Elem().Kind() == reflect.Uint8 {
			return
		}
		for i := range a.Len() {
			checkNotShared(t, at, a.Index(i), b.Index(i))
		}
	case reflect.Map:
		if !a.IsNil() && a.Pointer() == b.Pointer() {
			t.Errorf("%s: gemeinsam genutzt", at)
		}
		for _, k := range a.MapKeys() {
			checkNotShared(t, at, a.MapIndex(k), b.MapIndex(k))
		}
	case reflect.Bool, reflect.String, reflect.Int:
	default:
		t.Fatalf("%s: Art %s wird nicht geprüft", at, a.Kind())
	}
}
