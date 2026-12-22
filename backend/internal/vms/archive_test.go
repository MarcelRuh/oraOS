package vms

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"
)

type entry struct {
	name string
	kind byte
	data string
}

func pack(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.kind, Mode: 0600, Size: int64(len(e.data))}
		if e.kind == tar.TypeSymlink {
			h.Linkname, h.Size = "/etc/passwd", 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := io.WriteString(tw, e.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func testManifest(change func(*manifest)) entry {
	m := manifest{
		Format: archiveFormat, Version: archiveVersion, ID: testID, Created: time.Unix(1, 0).UTC(),
		Config: Config{Name: "Gast", CPUs: 1, Memory: 512, Disk: 1, ISO: "a.iso"},
		Files:  []archiveFile{{"disk.raw", gib}, {"boot.iso", 4}},
	}
	if change != nil {
		change(&m)
	}
	b, _ := json.Marshal(m)
	return entry{manifestName, tar.TypeReg, string(b)}
}

func TestOpenArchiveRejects(t *testing.T) {
	for name, raw := range map[string][]byte{
		"leer":           {},
		"kein gzip":      []byte("PK\x03\x04 kein Archiv"),
		"ohne Manifest":  pack(t, entry{"disk.raw", tar.TypeReg, "x"}),
		"Manifest-Link":  pack(t, entry{name: manifestName, kind: tar.TypeSymlink}),
		"kein JSON":      pack(t, entry{manifestName, tar.TypeReg, "{"}),
		"zu groß":        pack(t, entry{manifestName, tar.TypeReg, string(make([]byte, maxMeta+1))}),
		"App-Sicherung":  pack(t, testManifest(func(m *manifest) { m.Format = "oraos-app-backup" })),
		"neue Version":   pack(t, testManifest(func(m *manifest) { m.Version++ })),
		"Kennung":        pack(t, testManifest(func(m *manifest) { m.ID = "../../etc" })),
		"Name":           pack(t, testManifest(func(m *manifest) { m.Config.Name = "a\nb" })),
		"Vorlage":        pack(t, testManifest(func(m *manifest) { m.Config.Template = "xp" })),
		"ohne Zeit":      pack(t, testManifest(func(m *manifest) { m.Created = time.Time{} })),
		"fremder Pfad":   pack(t, testManifest(func(m *manifest) { m.Files[1].Name = "../boot.iso" })),
		"Datei zu viel":  pack(t, testManifest(func(m *manifest) { m.Files = append(m.Files, archiveFile{"tpm.bin", 1}) })),
		"Datei fehlt":    pack(t, testManifest(func(m *manifest) { m.Files = m.Files[:1] })),
		"Windows o. TPM": pack(t, testManifest(func(m *manifest) { m.Config.Template = "windows11" })),
		"Plattengröße":   pack(t, testManifest(func(m *manifest) { m.Files[0].Size-- })),
		"ISO zu groß":    pack(t, testManifest(func(m *manifest) { m.Files[1].Size = 17 * gib })),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := openArchive(bytes.NewReader(raw))
			wantCode(t, err, "backup_invalid")
		})
	}
}

func TestExtractRejects(t *testing.T) {
	for name, next := range map[string][]entry{
		"Ende":         nil,
		"fremder Name": {{"../disk.raw", tar.TypeReg, "x"}},
		"Link":         {{name: "disk.raw", kind: tar.TypeSymlink}},
		"zu klein":     {{"disk.raw", tar.TypeReg, "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			a, err := openArchive(bytes.NewReader(pack(t, append([]entry{testManifest(nil)}, next...)...)))
			if err != nil {
				t.Fatal(err)
			}
			err = a.extract(t.Context(), func(archiveFile, io.Reader) error {
				t.Error("Ungeprüfter Eintrag wurde übergeben")
				return nil
			})
			wantCode(t, err, "backup_invalid")
		})
	}
}

// Ende unabhängig von der Größe einer virtuellen Platte prüfen.
func TestArchiveEnd(t *testing.T) {
	end := pack(t, entry{checksumsName, tar.TypeReg, "{}"})
	for _, tc := range []struct {
		name string
		data []byte
		ok   bool
	}{
		{"vollständig", end, true},
		{"abgeschnitten", end[:len(end)-1], false},
		{"zweites Archiv", bytes.Join([][]byte{end, pack(t)}, nil), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gz, err := gzip.NewReader(bytes.NewReader(tc.data))
			if err != nil {
				t.Fatal(err)
			}
			defer gz.Close()
			a := archive{gz: gz, tr: tar.NewReader(gz), sums: map[string]string{}}
			err = a.extract(t.Context(), nil)
			if !tc.ok {
				wantCode(t, err, "backup_invalid")
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
