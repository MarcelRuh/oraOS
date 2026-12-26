package files

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMoveAcrossPanes(t *testing.T) {
	e := newEnv(t)
	s := e.s
	ctx := t.Context()
	if _, err := s.Mkdir(ctx, actor, "/tank", "Ziel"); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.tank, "Test.txt"), "Test")
	write(t, filepath.Join(e.tank, "Ziel", "Test.txt"), "Alt")
	if err := os.Symlink("Ziel", filepath.Join(e.tank, "Link")); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"/tank", "/tank/Ziel"}, {"/tank/media", "/tank/Ziel"}, {"/tank/Ziel", "/tank/Ziel"}, {"", "/tank/Ziel"}, {"/tank/Test.txt", "/DATA"}, {"/tank/Test.txt", "/tank/Link"}, {"/tank/Test.txt", "/tank/fehlt"}, {"/tank/Test.txt", "/tank"}, {"/tank/Test.txt", "/tank/Ziel/.."}} {
		if _, err := s.Move(ctx, actor, pair[0], pair[1]); err == nil {
			t.Errorf("accepted %v", pair)
		}
	}
	if _, err := s.Move(ctx, actor, "/tank/Test.txt", "/tank/Ziel"); code(err) != "name_taken" {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(e.tank, "Ziel", "Test.txt")); string(b) != "Alt" {
		t.Fatal("overwritten")
	}
	if _, err := s.Rename(ctx, actor, "/tank/Test.txt", "Neu.txt"); err != nil {
		t.Fatal(err)
	}
	p, err := s.Move(ctx, actor, "/tank/Neu.txt", "/tank/Ziel")
	if err != nil || p != "/tank/Ziel/Neu.txt" {
		t.Fatal(p, err)
	}
	if b, _ := os.ReadFile(filepath.Join(e.tank, "Ziel", "Neu.txt")); string(b) != "Test" {
		t.Fatal("wrong content")
	}
	if _, err := os.Stat(filepath.Join(e.tank, "Neu.txt")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err = s.Mkdir(ctx, actor, "/tank", "Ordner"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Move(ctx, actor, "/tank/Ordner", "/tank/Ziel"); err != nil {
		t.Fatal(err)
	}
}
