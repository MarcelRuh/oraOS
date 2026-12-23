package backupdest

import (
	"io"
	"os"
	"testing"
)

func TestReopenForVerification(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"archiv.part", "link", ".", "../archiv.part"} {
		t.Run(name, func(t *testing.T) {
			f, err := root.OpenFile("archiv.part", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteString("Sicherung"); err != nil {
				t.Fatal(err)
			}
			if name == "link" {
				if err := root.Symlink("archiv.part", name); err != nil {
					t.Fatal(err)
				}
			}
			r, err := reopen(root, name, f)
			if _, e := f.Stat(); e == nil {
				t.Fatal("Ausgabedatei noch offen")
			}
			if name != "archiv.part" {
				if err == nil {
					r.Close()
					t.Fatal("Link oder Verzeichnis zum Prüfen geöffnet")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			data, err := io.ReadAll(r)
			if err != nil || string(data) != "Sicherung" {
				t.Fatalf("Zurücklesen: %q, %v", data, err)
			}
		})
	}
}
