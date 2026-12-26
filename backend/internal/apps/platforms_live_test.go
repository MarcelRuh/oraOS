package apps

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"
)

// TestRefreshPlatforms fragt die Registries nach den Architekturen aller
// Katalog-Images und schreibt platforms.json neu. Läuft nur auf Wunsch (vor
// einer Veröffentlichung), nie im Betrieb:
//
//	ORAOS_REFRESH_PLATFORMS=1 go test ./internal/apps -run TestRefreshPlatforms -v -timeout 60m
//
// Ein Abbruch schadet nicht: Heute schon geprüfte Images überspringt der
// nächste Lauf. Nicht erreichbare Images behalten ihren alten Stand.
func TestRefreshPlatforms(t *testing.T) {
	if os.Getenv("ORAOS_REFRESH_PLATFORMS") == "" {
		t.Skip("nur mit ORAOS_REFRESH_PLATFORMS=1 (fragt das Internet)")
	}
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	old, err := loadPlatforms()
	if err != nil {
		t.Fatal(err)
	}
	next := platformData{Images: map[string]imagePlatforms{}}
	want := map[string]bool{}
	for _, m := range cat.Apps() {
		imgs, err := serviceImages(m.Compose)
		if err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		for _, i := range imgs {
			img := i.Image
			want[img] = true
			if p, ok := old.Images[img]; ok {
				next.Images[img] = p
			}
		}
	}
	save := func() {
		b, err := json.MarshalIndent(next, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("platforms.json", append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reg := &Registry{Client: newRegistryClient()}
	today := time.Now().UTC().Format(time.DateOnly)
	failed, limited := 0, 0
	for i, img := range sortedKeys(want) {
		if next.Images[img].Checked == today {
			continue
		}
		ref, ok := parseImageRef(img)
		if !ok {
			t.Errorf("%s: kein prüfbares Image", img)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		// HEAD zählt nicht als Pull und nennt den Digest, zu dem die
		// Architekturen gehören müssen.
		d, err := reg.Digest(ctx, ref)
		var arch []string
		if err == nil {
			arch, err = reg.Platforms(ctx, ref, d)
		}
		cancel()
		if err != nil {
			failed++
			t.Logf("%s: %v", img, err)
			if limited++; limited > 15 {
				save()
				t.Fatal("zu viele Fehler hintereinander – später fortsetzen")
			}
			time.Sleep(2 * time.Second)
			continue
		}
		limited = 0
		if o := old.Images[img].Arch; o != nil && !slices.Equal(o, arch) {
			t.Logf("%s: geändert %v → %v", img, o, arch)
		}
		next.Images[img] = imagePlatforms{Digest: d, Arch: arch, Checked: today}
		if i%20 == 0 {
			save()
		}
		time.Sleep(250 * time.Millisecond)
	}
	save()
	t.Logf("%d Images, %d nicht prüfbar", len(want), failed)
	if failed > 0 {
		t.Errorf("%d Images konnten nicht geprüft werden", failed)
	}
}
