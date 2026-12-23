package apps

import (
	"bytes"
	"encoding/xml"
	"image"
	"image/png"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// coreCatalogApps sind die handgepflegten Kern-Apps; sie müssen immer im Katalog sein.
var coreCatalogApps = []string{"adguardhome", "aliasvault", "audiobookshelf", "bazarr", "freshrss", "frpc", "frps", "gitea", "homeassistant", "immich", "jellyfin", "kavita", "lidarr", "mealie", "memos", "navidrome", "nextcloud", "nginx-proxy-manager", "ora-music", "paperless-ngx", "plex", "profilarr", "prowlarr", "qbittorrent", "radarr", "sabnzbd", "seerr", "sonarr", "stirling-pdf", "syncthing", "uptime-kuma", "vaultwarden"}

// minCatalogApps schützt davor, dass beim Einbetten versehentlich Apps verloren gehen.
const minCatalogApps = 335

// maxCatalogPNG begrenzt die Größe der PNG-Symbole im Katalog.
const maxCatalogPNG = 48 << 10

// noWebApps sind Dienste ohne Browser-Oberfläche (Spielserver, Tunnel, Sprach-Dienste).
var noWebApps = []string{"faster-whisper", "luanti", "playitgg", "wireguard"}

func TestBuiltinCatalog(t *testing.T) {
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	want := coreCatalogApps
	var got []string
	for _, m := range cat.Apps() {
		got = append(got, m.ID)
		checkCatalogIcon(t, m.ID, m.IconData)
		if m.Web == nil && !slices.Contains(noWebApps, m.ID) {
			t.Errorf("%s: keine Weboberfläche", m.ID)
		}
		if m.Requirements.MemoryMB <= 0 {
			t.Errorf("%s: memoryMB fehlt", m.ID)
		}
		if _, ok := cat.Get(m.ID); !ok {
			t.Errorf("%s: Get findet die App nicht", m.ID)
		}
	}
	slices.Sort(got)
	// Die Kern-Apps müssen immer dabei sein; der Katalog darf darüber hinaus wachsen.
	for _, id := range want {
		if _, found := slices.BinarySearch(got, id); !found {
			t.Errorf("Kern-App %s fehlt im Katalog", id)
		}
	}
	if len(got) < minCatalogApps {
		t.Fatalf("Katalog hat nur %d Apps, erwartet mindestens %d", len(got), minCatalogApps)
	}
	if dup := slices.Compact(slices.Clone(got)); len(dup) != len(got) {
		t.Fatalf("doppelte App-IDs im Katalog")
	}
	// Sortierung nach Name.
	apps := cat.Apps()
	for i := 1; i < len(apps); i++ {
		if strings.ToLower(apps[i-1].Name) > strings.ToLower(apps[i].Name) {
			t.Errorf("nicht nach Namen sortiert: %s vor %s", apps[i-1].Name, apps[i].Name)
		}
	}
}

var forbiddenIconContent = regexp.MustCompile(`(?i)<(script|text|foreignobject|image|style)|(\s|:)(style|href|on[a-z]+)\s*=|https?://`)

func checkCatalogIcon(t *testing.T, id string, data []byte) {
	t.Helper()
	// Original-Logos, die es nur als Pixelbild gibt, liegen als fertige
	// quadratische PNG-Kachel im Katalog.
	if iconExt(data) == "png" {
		if len(data) >= maxCatalogPNG {
			t.Errorf("%s: PNG-Symbol ist %d Bytes groß, erlaubt sind weniger als %d", id, len(data), maxCatalogPNG)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Errorf("%s: ungültiges PNG: %v", id, err)
		} else if cfg.Width != cfg.Height || cfg.Width < 128 || cfg.Width > 256 {
			t.Errorf("%s: PNG-Symbol ist %dx%d, erwartet quadratisch 128–256 px", id, cfg.Width, cfg.Height)
		}
		return
	}
	// Original-Logos (z. B. Vaultwarden) sind etwas größer als einfache Symbole.
	if len(data) >= 8192 {
		t.Errorf("%s: Symbol ist %d Bytes groß, erlaubt sind weniger als 8192", id, len(data))
	}
	var svg struct {
		XMLName xml.Name `xml:"http://www.w3.org/2000/svg svg"`
		ViewBox string   `xml:"viewBox,attr"`
	}
	if err := xml.Unmarshal(data, &svg); err != nil {
		t.Errorf("%s: ungültiges SVG: %v", id, err)
		return
	}
	if svg.ViewBox != "0 0 64 64" {
		t.Errorf("%s: viewBox ist %q, erwartet 0 0 64 64", id, svg.ViewBox)
	}
	// Nur die SVG-Namensraumangabe darf eine Webadresse enthalten.
	body := strings.Replace(string(data), `xmlns="http://www.w3.org/2000/svg"`, "", 1)
	if match := forbiddenIconContent.FindString(body); match != "" {
		t.Errorf("%s: unzulässiger Inhalt im Symbol: %q", id, match)
	}
}

func TestCatalogSecrets(t *testing.T) {
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	nc, _ := cat.Get("nextcloud")
	if s := nc.Secrets(); !slices.Contains(s, "db") {
		t.Errorf("nextcloud Secrets = %v, erwartet db", s)
	}
	vw, _ := cat.Get("vaultwarden")
	if s := vw.Secrets(); len(s) != 0 {
		t.Errorf("vaultwarden Secrets = %v, erwartet keine", s)
	}
}

const goodApp = `id: demo
name: Demo
version: 1.0.0-1
category: [other]
description: {de: Test, en: Test}
web: {port: web}
ports:
  - {name: web, container: 80, default: 8080}
volumes:
  - {name: data}
`

const goodCompose = `services:
  app:
    image: nginx:1.27
    ports: ["${ORAOS_PORT_WEB}:80"]
    volumes: ["${ORAOS_VOL_DATA}:/data"]
`

func demoFS(app, compose string) fstest.MapFS {
	return fstest.MapFS{
		"demo/app.yaml":     {Data: []byte(app)},
		"demo/compose.yaml": {Data: []byte(compose)},
		"demo/icon.svg":     {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
	}
}

func TestReadCatalogValidation(t *testing.T) {
	if _, err := ReadCatalog(demoFS(goodApp, goodCompose)); err != nil {
		t.Fatalf("gültige App abgelehnt: %v", err)
	}
	if _, err := ReadCatalog(demoFS(goodApp, strings.Replace(goodCompose, "nginx:1.27", "nginx:latest", 1))); err != nil {
		t.Fatalf("latest abgelehnt: %v", err)
	}
	cases := map[string][2]string{
		"variable im tag":  {goodApp, strings.Replace(goodCompose, "nginx:1.27", "nginx:${TZ}", 1)},
		"digest":           {goodApp, strings.Replace(goodCompose, "nginx:1.27", "nginx@sha256:"+strings.Repeat("a", 64), 1)},
		"ohne tag":         {goodApp, strings.Replace(goodCompose, "nginx:1.27", "nginx", 1)},
		"unbekannte var":   {goodApp, goodCompose + "    environment: {X: \"${HOME}\"}\n"},
		"build":            {goodApp, goodCompose + "    build: .\n"},
		"host netz":        {goodApp, goodCompose + "    network_mode: host\n"},
		"falsche id":       {strings.Replace(goodApp, "id: demo", "id: other", 1), goodCompose},
		"version":          {strings.Replace(goodApp, "1.0.0-1", "1.0.0", 1), goodCompose},
		"kategorie":        {strings.Replace(goodApp, "[other]", "[games]", 1), goodCompose},
		"unbekanntes feld": {goodApp + "foo: bar\n", goodCompose},
		"web port":         {strings.Replace(goodApp, "{port: web}", "{port: admin}", 1), goodCompose},
		"gerät":            {goodApp + "requirements: {devices: [/dev/sda]}\n", goodCompose},
		"hostNetwork":      {goodApp + "requirements: {hostNetwork: true}\n", goodCompose},
		"netAdmin":         {goodApp + "requirements: {netAdmin: true}\n", goodCompose},
		"env ORAOS":        {goodApp + "env: [{name: ORAOS_X, value: a}]\n", goodCompose},
		"platzhalter":      {goodApp + "env: [{name: X, value: \"{{setting:nope}}\"}]\n", goodCompose},
		"generate text":    {goodApp + "settings: [{key: a, title: {de: A, en: A}, type: text, generate: true}]\n", goodCompose},
		"setting typ":      {goodApp + "settings: [{key: a, title: {de: A, en: A}, type: list}]\n", goodCompose},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadCatalog(demoFS(c[0], c[1])); err == nil {
				t.Fatal("Fehler erwartet")
			}
		})
	}
}

func TestReadCatalogPNGIcon(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 128, 128))); err != nil {
		t.Fatal(err)
	}
	fsys := demoFS(goodApp+"icon: icon.png\n", goodCompose)
	fsys["demo/icon.png"] = &fstest.MapFile{Data: buf.Bytes()}
	cat, err := ReadCatalog(fsys)
	if err != nil {
		t.Fatalf("PNG-Symbol abgelehnt: %v", err)
	}
	if m, _ := cat.Get("demo"); iconTypes[iconExt(m.IconData)] != "image/png" {
		t.Fatal("PNG-Symbol nicht erkannt")
	}
	// Ein SVG unter .png-Namen bekäme den falschen Content-Type.
	fsys["demo/icon.png"] = &fstest.MapFile{Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)}
	if _, err := ReadCatalog(fsys); err == nil {
		t.Fatal("SVG als icon.png angenommen")
	}
	if _, err := ReadCatalog(demoFS(goodApp+"icon: icon.jpg\n", goodCompose)); err == nil {
		t.Fatal("icon.jpg angenommen")
	}
}

func TestCheckSettingValue(t *testing.T) {
	pw := SettingSpec{Type: "password"}
	num := SettingSpec{Type: "number"}
	txt := SettingSpec{Type: "text"}
	for _, c := range []struct {
		s  SettingSpec
		v  string
		ok bool
	}{
		{pw, "geheim123", true},
		{pw, "kurz", false},
		{pw, "mit'hoch", false},
		{pw, "zeile\nneu", false},
		{num, "42", true},
		{num, "4x", false},
		{num, "", false},
		{txt, "Hallo Welt", true},
		{txt, strings.Repeat("a", 201), false},
	} {
		if err := checkSettingValue(c.s, c.v); (err == nil) != c.ok {
			t.Errorf("checkSettingValue(%s, %q) = %v", c.s.Type, c.v, err)
		}
	}
}
