package files

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanListLimit(t *testing.T) {
	e := newEnv(t)
	base := filepath.Join(e.data, "scan")
	mkdirs(t, filepath.Join(base, "nested", "sub"))
	const count = 3 * toolListMax
	for i := count - 1; i >= 0; i-- {
		write(t, filepath.Join(base, fmt.Sprintf("file%04d", i)), "ab")
	}
	write(t, filepath.Join(base, "nested", "sub", "large"), "abcd")
	write(t, filepath.Join(base, "nested", "small"), "x")
	sizes, err := e.s.FolderSizes(t.Context(), "/DATA/scan")
	if err != nil || len(sizes.Items) != toolListMax || sizes.Limited || sizes.Files != count+2 || sizes.Bytes != 2*count+5 ||
		sizes.RestCount != count+1-toolListMax || sizes.RestBytes != int64(2*sizes.RestCount) {
		t.Fatalf("Ordnergrößen: %d Einträge, %d Dateien, %d Bytes, Rest %d/%d, %v", len(sizes.Items), sizes.Files, sizes.Bytes, sizes.RestCount, sizes.RestBytes, err)
	}
	if top := sizes.Items[0]; top.Path != "/DATA/scan/nested" || !top.Folder || top.Bytes != 5 || top.Files != 2 {
		t.Fatal(top)
	}
	large, err := e.s.LargeFiles(t.Context(), "/DATA/scan", 2, 0)
	if err != nil || len(large.Items) != toolListMax || large.Count != count+1 || large.Bytes != 2*count+4 || large.Limited || large.Items[0].Path != "/DATA/scan/nested/sub/large" {
		t.Fatalf("Große Dateien: %d Einträge, %d Treffer, %d Bytes, %v", len(large.Items), large.Count, large.Bytes, err)
	}
	for i := 1; i < toolListMax; i++ {
		want := fmt.Sprintf("/DATA/scan/file%04d", i-1)
		if sizes.Items[i].Path != want || large.Items[i].Path != want {
			t.Fatalf("Platz %d: %s, %s statt %s", i, sizes.Items[i].Path, large.Items[i].Path, want)
		}
	}
}

func TestSameSizeDuplicateLimit(t *testing.T) {
	e := newEnv(t)
	const pairs = toolListMax + 5
	for i := range pairs {
		content := fmt.Sprintf("%04d", i)
		write(t, filepath.Join(e.data, content+"a"), content)
		write(t, filepath.Join(e.data, content+"b"), content)
	}
	// Die Gruppe mit der größten Ersparnis steht trotz ihres Namens zuerst.
	for _, suffix := range []string{"a", "b", "c"} {
		write(t, filepath.Join(e.data, "last"+suffix), "last")
	}
	got, err := e.s.FindDuplicates(t.Context(), "/DATA", 1)
	if err != nil || !got.Limited || len(got.Groups) != toolListMax || got.Files != 2*pairs+3 || got.Wasted != 4*(toolListMax+1) {
		t.Fatalf("Gruppen %d, Dateien %d, Ersparnis %d, begrenzt %v, Fehler %v", len(got.Groups), got.Files, got.Wasted, got.Limited, err)
	}
	if got.Groups[0].Count != 3 || !strings.HasPrefix(got.Groups[toolListMax-1].Files[0].Path, fmt.Sprintf("/DATA/%04d", toolListMax-2)) {
		t.Fatal("falsche Gruppen ausgewählt")
	}
}

func BenchmarkFolderSizesWide(b *testing.B) {
	s := &Service{SystemRoot: b.TempDir()}
	for i := range 10000 {
		if err := os.WriteFile(filepath.Join(s.SystemRoot, fmt.Sprintf("entry-%05d", i)), nil, 0600); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		got, err := s.FolderSizes(b.Context(), "/DATA")
		if err != nil || len(got.Items) != toolListMax || got.RestCount != 10000-toolListMax {
			b.Fatal(err, got.RestCount)
		}
	}
}

func BenchmarkDuplicatePairs(b *testing.B) {
	s := &Service{SystemRoot: b.TempDir()}
	for i := range 256 {
		if err := os.WriteFile(filepath.Join(s.SystemRoot, fmt.Sprintf("entry-%04d", i)), []byte(fmt.Sprintf("%032768d", i/2)), 0600); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		got, err := s.FindDuplicates(b.Context(), "/DATA", 1)
		if err != nil || len(got.Groups) != 128 {
			b.Fatal(err, len(got.Groups))
		}
	}
}
