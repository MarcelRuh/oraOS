package apps

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrecheckEnvFile(t *testing.T) {
	for name, c := range map[string]struct {
		yaml string
		ok   bool
		want []string
	}{
		"string":   {"services:\n  a:\n    image: x\n    env_file: .env\n", true, []string{".env"}},
		"dot":      {"services:\n  a:\n    image: x\n    env_file: ./stack.env\n", true, []string{"stack.env"}},
		"list":     {"services:\n  a:\n    image: x\n    env_file: [.env, db.env]\n  b:\n    image: y\n    env_file:\n      - path: db.env\n        required: false\n", true, []string{".env", "db.env"}},
		"absolut":  {"services:\n  a:\n    image: x\n    env_file: /etc/shadow\n", false, nil},
		"ordner":   {"services:\n  a:\n    image: x\n    env_file: conf/app.env\n", false, nil},
		"hoch":     {"services:\n  a:\n    image: x\n    env_file: ../x.env\n", false, nil},
		"home":     {"services:\n  a:\n    image: x\n    env_file: ~/.env\n", false, nil},
		"compose":  {"services:\n  a:\n    image: x\n    env_file: compose.yaml\n", false, nil},
		"variable": {"services:\n  a:\n    image: x\n    env_file: ${X}.env\n", false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			err := Precheck([]byte(c.yaml))
			if (err == nil) != c.ok {
				t.Fatalf("Precheck = %v, ok erwartet: %v", err, c.ok)
			}
			if !c.ok {
				var ce *ComposeError
				if !errors.As(err, &ce) {
					t.Fatalf("ComposeError erwartet: %v", err)
				}
				return
			}
			got, _ := EnvFiles([]byte(c.yaml))
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Errorf("EnvFiles = %v, erwartet %v", got, c.want)
			}
		})
	}
}

func TestParseEnv(t *testing.T) {
	got, err := ParseEnv("# Kommentar\n\nexport PUID=1000\nDB_PASS=\"geh eim\"\nAppID='x'\nURL=http://a#b\nNOTE=wert # Kommentar\nLEER=\r\n")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"PUID": "1000", "DB_PASS": "geh eim", "AppID": "x", "URL": "http://a#b", "NOTE": "wert", "LEER": ""}
	if len(got) != len(want) {
		t.Fatalf("ParseEnv = %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, erwartet %q", k, got[k], v)
		}
	}
	for _, bad := range []string{"OHNE_GLEICH", "1A=x", "A-B=x", "A=it's", "A=\"x\x01\"", strings.Repeat("A=1\n", MaxEnvSize)} {
		if _, err := ParseEnv(bad); err == nil {
			t.Errorf("ParseEnv(%.20q) sollte scheitern", bad)
		}
	}
	// Was envFile schreibt, liest ParseEnv wieder ein.
	b, err := envFile(map[string]string{"AppID": "x", "TZ": "Europe/Berlin", "PW": "a$b c"})
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseEnv(string(b))
	if err != nil || back["PW"] != "a$b c" || back["AppID"] != "x" || len(back) != 3 {
		t.Fatalf("Rundreise = %v, %v", back, err)
	}
}

func bindVol(src, target string, ro bool) map[string]any {
	m := map[string]any{"type": "bind", "source": src, "target": target, "bind": map[string]any{"create_host_path": true}}
	if ro {
		m["read_only"] = true
	}
	return m
}

func TestNormalizeCustom(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "AppData", "meine")
	share := filepath.Join(root, "tank", "medien")
	proj := filepath.Join(root, "apps", "meine")
	pol := Policy{Project: "oraos-meine", Dir: proj, Roots: []string{data, share}, Custom: true}
	doc := map[string]any{
		"name": "oraos-meine",
		"services": map[string]any{
			"app": map[string]any{
				"image": "linuxserver/jellyfin",
				"volumes": []any{
					bindVol(filepath.Join(proj, "config"), "/config", false),
					bindVol("/DATA/AppData/jellyfin/cache", "/cache", false),
					bindVol("/opt/medien", "/media", false),
					bindVol("/srv/medien", "/media2", false),
					bindVol(filepath.Join(share, "filme"), "/filme", false),
					bindVol("/etc/localtime", "/etc/localtime", false),
					"./extra:/extra:ro",
					map[string]any{"type": "volume", "source": "db", "target": "/db"},
				},
			},
			"vpn": map[string]any{
				"image":        "wireguard",
				"network_mode": "host",
				"ports":        []any{map[string]any{"target": 51820, "published": "51820", "protocol": "udp"}},
			},
		},
	}
	in, _ := json.Marshal(doc)
	out, moved, err := NormalizeCustom(in, pol, data)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	svcs := got["services"].(map[string]any)
	vols := svcs["app"].(map[string]any)["volumes"].([]any)
	want := []string{
		filepath.Join(data, "config"), filepath.Join(data, "cache"), filepath.Join(data, "medien"),
		filepath.Join(data, "medien-2"), filepath.Join(share, "filme"), "/etc/localtime", filepath.Join(data, "extra"), "db",
	}
	for i, w := range want {
		if s := vols[i].(map[string]any)["source"]; s != w {
			t.Errorf("Volume %d: %v, erwartet %s", i, s, w)
		}
	}
	if ro, _ := vols[5].(map[string]any)["read_only"].(bool); !ro {
		t.Error("/etc/localtime nicht schreibgeschützt")
	}
	if ro, _ := vols[6].(map[string]any)["read_only"].(bool); !ro {
		t.Error("Kurzform :ro verloren")
	}
	if _, ok := svcs["vpn"].(map[string]any)["ports"]; ok {
		t.Error("Ports bei network_mode host nicht entfernt")
	}
	if len(moved) != 5 {
		t.Errorf("moved = %v", moved)
	}
	// Ergebnis besteht die Prüfung; ein zweiter Lauf ändert nichts mehr.
	if _, err := CheckConfig(out, pol); err != nil {
		t.Fatalf("CheckConfig: %v", err)
	}
	again, moved2, err := NormalizeCustom(out, pol, data)
	if err != nil || string(again) != string(out) || len(moved2) != 0 {
		t.Errorf("zweiter Lauf: %v, %v", moved2, err)
	}

	for name, src := range map[string]string{
		"socket": "/var/run/docker.sock", "socket2": "/run/docker.sock", "etc": "/etc",
		"root": "/", "proc": "/proc", "dev": "/dev", "docker": "/var/lib/docker/volumes", "usr": "/usr/lib",
	} {
		d := map[string]any{"services": map[string]any{"a": map[string]any{"image": "x", "volumes": []any{bindVol(src, "/x", false)}}}}
		b, _ := json.Marshal(d)
		if _, _, err := NormalizeCustom(b, pol, data); err == nil {
			t.Errorf("%s: %s wurde nicht abgelehnt", name, src)
		}
	}
}

func TestCustomPolicy(t *testing.T) {
	root := t.TempDir()
	base := Policy{Project: "oraos-meine", Dir: filepath.Join(root, "p"), Roots: []string{root}}
	custom := base
	custom.Custom = true
	svc := func(extra map[string]any) map[string]any {
		m := map[string]any{"image": "x:1"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	cases := []struct {
		name    string
		svc     map[string]any
		top     map[string]any
		catalog bool // auch für Katalog-Apps erlaubt
		custom  bool // für eigene Apps erlaubt
	}{
		{"host", svc(map[string]any{"network_mode": "host"}), nil, false, true},
		{"net_admin", svc(map[string]any{"cap_add": []any{"NET_ADMIN"}}), nil, false, true},
		{"sys_admin", svc(map[string]any{"cap_add": []any{"SYS_ADMIN"}}), nil, false, false},
		{"container_name", svc(map[string]any{"container_name": "jellyfin"}), nil, false, true},
		{"fremde App", svc(map[string]any{"container_name": "oraos-nextcloud"}), nil, false, false},
		{"eigener Name", svc(map[string]any{"container_name": "oraos-meine-db"}), nil, true, true},
		{"dri", svc(map[string]any{"devices": []any{"/dev/dri:/dev/dri"}}), nil, false, true},
		{"usb", svc(map[string]any{"devices": []any{map[string]any{"source": "/dev/ttyUSB0", "target": "/dev/ttyUSB0"}}}), nil, false, true},
		{"sda", svc(map[string]any{"devices": []any{"/dev/sda:/dev/sda"}}), nil, false, false},
		{"mem", svc(map[string]any{"devices": []any{"/dev/mem:/dev/mem"}}), nil, false, false},
		{"privileged", svc(map[string]any{"privileged": true}), nil, false, false},
		{"pid host", svc(map[string]any{"pid": "host"}), nil, false, false},
		{"localtime", svc(map[string]any{"volumes": []any{"/etc/localtime:/etc/localtime:ro"}}), nil, true, true},
		{"localtime rw", svc(map[string]any{"volumes": []any{"/etc/localtime:/etc/localtime"}}), nil, false, false},
		{"extern", svc(nil), map[string]any{"networks": map[string]any{"proxy": map[string]any{"external": true, "name": "proxy"}}}, false, true},
		{"extern fremd", svc(nil), map[string]any{"networks": map[string]any{"x": map[string]any{"external": true, "name": "oraos-nextcloud_default"}}}, false, false},
		{"netzname", svc(nil), map[string]any{"networks": map[string]any{"web": map[string]any{"name": "web"}}}, false, true},
		{"driver_opts", svc(nil), map[string]any{"volumes": map[string]any{"v": map[string]any{"driver_opts": map[string]any{"type": "nfs"}}}}, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := cfg(t, c.svc, c.top)
			if _, err := CheckConfig(b, base); (err == nil) != c.catalog {
				t.Errorf("Katalog-Regeln: %v", err)
			}
			if _, err := CheckConfig(b, custom); (err == nil) != c.custom {
				t.Errorf("Regeln für eigene Apps: %v", err)
			}
		})
	}
}
