package apps

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPrecheck(t *testing.T) {
	big := "services:\n  app:\n    image: x\n    command: \"" + strings.Repeat("a", MaxComposeSize) + "\"\n"
	many := "services:\n"
	for i := range 21 {
		many += "  s" + string(rune('a'+i)) + ":\n    image: x\n"
	}
	cases := []struct {
		name, yaml string
		ok         bool
	}{
		{"ok", "services:\n  app:\n    image: nginx:1.27\n", true},
		{"x-extension", "x-common: {a: 1}\nname: test\nservices:\n  app:\n    image: nginx\n", true},
		{"too big", big, false},
		{"no yaml", "services: [\n", false},
		{"empty", "", false},
		{"include", "include: [other.yaml]\nservices:\n  app:\n    image: x\n", false},
		{"no services", "volumes: {}\n", false},
		{"build", "services:\n  app:\n    build: .\n    image: x\n", false},
		{"env_file", "services:\n  app:\n    image: x\n    env_file: /etc/shadow\n", false},
		{"extends", "services:\n  app:\n    image: x\n    extends: {service: y}\n", false},
		{"no image", "services:\n  app:\n    command: sleep 1\n", false},
		{"too many", many, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := Precheck([]byte(c.yaml))
			if c.ok && err != nil {
				t.Fatalf("unerwarteter Fehler: %v", err)
			}
			if !c.ok {
				var ce *ComposeError
				if !errors.As(err, &ce) {
					t.Fatalf("ComposeError erwartet, bekommen: %v", err)
				}
			}
		})
	}
}

func cfg(t *testing.T, svc map[string]any, top map[string]any) []byte {
	t.Helper()
	doc := map[string]any{"name": "oraos-test", "services": map[string]any{"app": svc}}
	for k, v := range top {
		doc[k] = v
	}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCheckConfigRules(t *testing.T) {
	root := t.TempDir()
	pol := Policy{Project: "oraos-test", Dir: filepath.Join(root, "proj"), Roots: []string{root}, Devices: []string{"/dev/dri"}}
	inside := filepath.Join(root, "data")
	img := func(extra map[string]any) map[string]any {
		m := map[string]any{"image": "nginx:1.27"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	cases := []struct {
		name string
		svc  map[string]any
		top  map[string]any
		ok   bool
	}{
		{"plain", img(nil), nil, true},
		{"privileged", img(map[string]any{"privileged": true}), nil, false},
		{"privileged false", img(map[string]any{"privileged": false}), nil, true},
		{"pid host", img(map[string]any{"pid": "host"}), nil, false},
		{"ipc container", img(map[string]any{"ipc": "container:x"}), nil, false},
		{"userns host", img(map[string]any{"userns_mode": "host"}), nil, false},
		{"network host", img(map[string]any{"network_mode": "host"}), nil, false},
		{"network bridge", img(map[string]any{"network_mode": "bridge"}), nil, true},
		{"cap sys_admin", img(map[string]any{"cap_add": []any{"SYS_ADMIN"}}), nil, false},
		{"cap net_admin", img(map[string]any{"cap_add": []any{"CAP_NET_ADMIN"}}), nil, false},
		{"cap chown", img(map[string]any{"cap_add": []any{"chown", "CAP_NET_RAW"}}), nil, true},
		{"seccomp", img(map[string]any{"security_opt": []any{"seccomp:unconfined"}}), nil, false},
		{"apparmor", img(map[string]any{"security_opt": []any{"apparmor=unconfined"}}), nil, false},
		{"no-new-privileges", img(map[string]any{"security_opt": []any{"no-new-privileges:true"}}), nil, true},
		{"sysctl kernel", img(map[string]any{"sysctls": map[string]any{"kernel.shmmax": "1"}}), nil, false},
		{"sysctl net", img(map[string]any{"sysctls": map[string]any{"net.ipv4.ip_forward": "1"}}), nil, true},
		{"runtime", img(map[string]any{"runtime": "nvidia"}), nil, false},
		{"logging syslog", img(map[string]any{"logging": map[string]any{"driver": "syslog"}}), nil, false},
		{"logging local", img(map[string]any{"logging": map[string]any{"driver": "local"}}), nil, true},
		{"container_name fremd", img(map[string]any{"container_name": "postgres"}), nil, false},
		{"container_name ok", img(map[string]any{"container_name": "oraos-test-db"}), nil, true},
		{"label docker", img(map[string]any{"labels": map[string]any{"com.docker.compose.project": "x"}}), nil, false},
		{"label ok", img(map[string]any{"labels": []any{"app=1"}}), nil, true},
		{"device fremd", img(map[string]any{"devices": []any{"/dev/sda:/dev/sda"}}), nil, false},
		{"device long", img(map[string]any{"devices": []any{map[string]any{"source": "/dev/mem", "target": "/dev/mem"}}}), nil, false},
		{"device erlaubt", img(map[string]any{"devices": []any{"/dev/dri:/dev/dri"}}), nil, true},
		{"gpus", img(map[string]any{"gpus": "all"}), nil, false},
		{"deploy devices", img(map[string]any{"deploy": map[string]any{"resources": map[string]any{"reservations": map[string]any{"devices": []any{map[string]any{"driver": "nvidia"}}}}}}), nil, false},
		{"deploy limits", img(map[string]any{"deploy": map[string]any{"resources": map[string]any{"limits": map[string]any{"memory": "1g"}}}}), nil, true},
		{"unknown key", img(map[string]any{"foo": 1}), nil, false},
		{"bind etc", img(map[string]any{"volumes": []any{"/etc:/host-etc"}}), nil, false},
		{"bind root", img(map[string]any{"volumes": []any{"/:/host"}}), nil, false},
		{"bind docker.sock", img(map[string]any{"volumes": []any{"/var/run/docker.sock:/var/run/docker.sock"}}), nil, false},
		{"bind home", img(map[string]any{"volumes": []any{"~/x:/x"}}), nil, false},
		{"bind relativ raus", img(map[string]any{"volumes": []any{"../../../etc:/x"}}), nil, false},
		{"bind inside", img(map[string]any{"volumes": []any{inside + ":/data:ro"}}), nil, true},
		{"bind long outside", img(map[string]any{"volumes": []any{map[string]any{"type": "bind", "source": "/var/lib", "target": "/x"}}}), nil, false},
		{"bind long inside", img(map[string]any{"volumes": []any{map[string]any{"type": "bind", "source": inside, "target": "/x", "read_only": true}}}), nil, true},
		{"bind propagation", img(map[string]any{"volumes": []any{map[string]any{"type": "bind", "source": inside, "target": "/x", "bind": map[string]any{"propagation": "rshared"}}}}), nil, false},
		{"named volume", img(map[string]any{"volumes": []any{"db:/var/lib/db"}}), nil, true},
		{"anonymous volume", img(map[string]any{"volumes": []any{"/cache"}}), nil, true},
		{"npipe", img(map[string]any{"volumes": []any{map[string]any{"type": "npipe", "source": "x", "target": "/x"}}}), nil, false},
		{"volumes_from container", img(map[string]any{"volumes_from": []any{"container:other"}}), nil, false},
		{"top include", img(nil), map[string]any{"include": []any{"x"}}, false},
		{"top volume external", img(nil), map[string]any{"volumes": map[string]any{"db": map[string]any{"external": true}}}, false},
		{"top volume driver", img(nil), map[string]any{"volumes": map[string]any{"db": map[string]any{"driver": "nfs"}}}, false},
		{"top volume driver_opts", img(nil), map[string]any{"volumes": map[string]any{"db": map[string]any{"driver_opts": map[string]any{"device": "/"}}}}, false},
		{"top volume name fremd", img(nil), map[string]any{"volumes": map[string]any{"db": map[string]any{"name": "other_db"}}}, false},
		{"top volume ok", img(nil), map[string]any{"volumes": map[string]any{"db": map[string]any{"name": "oraos-test_db"}}}, true},
		{"top network external", img(nil), map[string]any{"networks": map[string]any{"n": map[string]any{"external": true}}}, false},
		{"top network macvlan", img(nil), map[string]any{"networks": map[string]any{"n": map[string]any{"driver": "macvlan"}}}, false},
		{"secrets file", img(nil), map[string]any{"secrets": map[string]any{"s": map[string]any{"file": "/etc/shadow"}}}, false},
		{"secrets content", img(nil), map[string]any{"secrets": map[string]any{"s": map[string]any{"content": "x"}}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := CheckConfig(cfg(t, c.svc, c.top), pol)
			if c.ok && err != nil {
				t.Fatalf("unerwarteter Fehler: %v", err)
			}
			if !c.ok {
				var ce *ComposeError
				if !errors.As(err, &ce) {
					t.Fatalf("ComposeError erwartet, bekommen: %v", err)
				}
			}
		})
	}
}

func TestCheckConfigHostNetwork(t *testing.T) {
	pol := Policy{Project: "oraos-homeassistant", HostNetwork: true}
	svc := map[string]any{"image": "x", "network_mode": "host"}
	if _, err := CheckConfig(cfg(t, svc, nil), pol); err != nil {
		t.Fatalf("host-Netz sollte erlaubt sein: %v", err)
	}
	svc["ports"] = []any{"8123:8123"}
	if _, err := CheckConfig(cfg(t, svc, nil), pol); err == nil {
		t.Fatal("Ports mit host-Netz sollten abgelehnt werden")
	}
}

func TestCheckConfigNetAdmin(t *testing.T) {
	svc := map[string]any{"image": "x", "cap_add": []any{"NET_ADMIN"}}
	if _, err := CheckConfig(cfg(t, svc, nil), Policy{Project: "oraos-wireguard", NetAdmin: true}); err != nil {
		t.Fatalf("NET_ADMIN sollte mit Freigabe erlaubt sein: %v", err)
	}
	if _, err := CheckConfig(cfg(t, svc, nil), Policy{Project: "oraos-test"}); err == nil {
		t.Fatal("NET_ADMIN ohne Freigabe sollte abgelehnt werden")
	}
	svc["cap_add"] = []any{"SYS_ADMIN"}
	if _, err := CheckConfig(cfg(t, svc, nil), Policy{Project: "oraos-wireguard", NetAdmin: true}); err == nil {
		t.Fatal("SYS_ADMIN sollte auch mit NET_ADMIN-Freigabe abgelehnt werden")
	}
}

func TestCheckConfigSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(root, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("keine symbolischen Links:", err)
	}
	pol := Policy{Project: "oraos-test", Roots: []string{root}}
	svc := map[string]any{"image": "x", "volumes": []any{link + "/sub:/data"}}
	if _, err := CheckConfig(cfg(t, svc, nil), pol); err == nil {
		t.Fatal("Ausbruch über symbolischen Link wurde nicht erkannt")
	}
}

func TestCheckConfigPorts(t *testing.T) {
	pol := Policy{Project: "oraos-test"}
	svc := map[string]any{"image": "x", "ports": []any{
		"8080:80",
		"127.0.0.1:8443:443/tcp",
		"[::1]:9000:9000",
		"53:53/udp",
		"3000",
		"7000-7002:7000-7002",
		map[string]any{"target": 80, "published": "8081", "protocol": "tcp", "mode": "ingress"},
		map[string]any{"target": 81, "published": "", "protocol": "tcp"},
		map[string]any{"target": 82, "published": "5353", "protocol": "udp"},
		float64(9999),
	}}
	res, err := CheckConfig(cfg(t, svc, nil), pol)
	if err != nil {
		t.Fatal(err)
	}
	want := []PortUse{{8080, "tcp"}, {8443, "tcp"}, {9000, "tcp"}, {53, "udp"}, {7000, "tcp"}, {7001, "tcp"}, {7002, "tcp"}, {8081, "tcp"}, {5353, "udp"}}
	for _, w := range want {
		if !slices.Contains(res.Ports, w) {
			t.Errorf("Port %v fehlt in %v", w, res.Ports)
		}
	}
	if len(res.Ports) != len(want) {
		t.Errorf("Ports = %v, erwartet %v", res.Ports, want)
	}
	if !slices.Equal(res.Images, []string{"x"}) {
		t.Errorf("Images = %v", res.Images)
	}
	for _, bad := range []any{"x:80", "70000:80", "1-500:1-500", "80:80/icmp"} {
		svc := map[string]any{"image": "x", "ports": []any{bad}}
		if _, err := CheckConfig(cfg(t, svc, nil), pol); err == nil {
			t.Errorf("Port %v sollte abgelehnt werden", bad)
		}
	}
}

func TestComposeErrorHidesValues(t *testing.T) {
	pol := Policy{Project: "oraos-test"}
	svc := map[string]any{"image": "x", "security_opt": []any{"label=GEHEIM-123"}}
	_, err := CheckConfig(cfg(t, svc, nil), pol)
	if err == nil || strings.Contains(err.Error(), "GEHEIM") {
		t.Fatalf("Meldung darf keine Werte enthalten: %v", err)
	}
}
