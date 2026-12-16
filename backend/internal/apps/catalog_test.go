package apps

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestBuiltinCatalog(t *testing.T) {
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"adguardhome", "homeassistant", "immich", "jellyfin", "nextcloud", "paperless-ngx", "syncthing", "vaultwarden"}
	var got []string
	for _, m := range cat.Apps() {
		got = append(got, m.ID)
		if !bytes.Contains(m.IconData, []byte("<svg")) {
			t.Errorf("%s: Symbol ist kein SVG", m.ID)
		}
		if bytes.Contains(bytes.ToLower(m.IconData), []byte("<script")) {
			t.Errorf("%s: Symbol enthält Skript", m.ID)
		}
		if m.Web == nil {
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
	if !slices.Equal(got, want) {
		t.Fatalf("Katalog = %v, erwartet %v", got, want)
	}
	// Sortierung nach Name.
	apps := cat.Apps()
	for i := 1; i < len(apps); i++ {
		if strings.ToLower(apps[i-1].Name) > strings.ToLower(apps[i].Name) {
			t.Errorf("nicht nach Namen sortiert: %s vor %s", apps[i-1].Name, apps[i].Name)
		}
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
	cases := map[string][2]string{
		"latest":           {goodApp, strings.Replace(goodCompose, "nginx:1.27", "nginx:latest", 1)},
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
