package vms

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDistros(t *testing.T) {
	t.Parallel()
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, tc := range []struct{ template, list, file, sum string }{
		{"ubuntu2604", a + " *ubuntu-26.04-live-server-amd64.iso\n" + b + " *ubuntu-26.04.1-live-server-amd64.iso\n" + a + " *ubuntu-26.04.1-desktop-amd64.iso\n", "ubuntu-26.04.1-live-server-amd64.iso", b},
		{"ubuntu2604", b + " *ubuntu-26.04.10-live-server-amd64.iso\n" + a + " *ubuntu-26.04.2-live-server-amd64.iso\n", "ubuntu-26.04.10-live-server-amd64.iso", b},
		{"ubuntu2604", a + " *ubuntu-28.04-live-server-amd64.iso\n", "", ""},
		{"almalinux10", "# AlmaLinux-10-latest-x86_64-minimal.iso: 1 bytes\nSHA256 (AlmaLinux-10-latest-x86_64-boot.iso) = " + a + "\nSHA256 (AlmaLinux-10-latest-x86_64-minimal.iso) = " + b + "\n", "AlmaLinux-10-latest-x86_64-minimal.iso", b},
		{"almalinux10", "SHA256 (AlmaLinux-10-latest-x86_64-minimal.iso) = kurz\n", "", ""},
		{"debian13", a + "  debian-13.2.0-amd64-netinst.iso\n", "debian-13.2.0-amd64-netinst.iso", a},
	} {
		d := distros[tc.template]
		client := mediaClient()
		client.Transport = mediaTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != d.base+d.sums {
				t.Errorf("Adresse %s", r.URL)
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.list)), Request: r}, nil
		})
		m, err := d.resolve(context.Background(), client)
		if (err == nil) != (tc.file != "") || m.name != tc.file {
			t.Errorf("%s: %+v %v", tc.template, m, err)
			continue
		}
		if tc.file != "" && (m.link != d.base+tc.file || !m.sums[tc.sum] || len(m.sums) != 1) {
			t.Errorf("%s: %+v", tc.template, m)
		}
	}
}

func TestDistroLimits(t *testing.T) {
	t.Parallel()
	h := Overview{Available: true, MaxCPUs: 4, MaxMemory: 8192}
	for id, d := range distros {
		c := Config{Template: id, Name: "Linux", CPUs: 1, Memory: d.memory, Disk: d.disk, ISO: "auto"}
		if err := c.validate(h); err != nil || !remoteISO(c) {
			t.Errorf("%s: %v", id, err)
		}
		c.ISO = "auto:en"
		if remoteISO(c) {
			t.Errorf("%s: fremde Quelle angenommen", id)
		}
		c.Memory--
		wantCode(t, c.validate(h), "vm_size")
		env := []byte(VM{ID: testID, Config: c}.hardware(true, ""))
		if !bytes.Contains(env, []byte("PROFILE=bios\n")) {
			t.Errorf("%s: %s", id, env)
		}
	}
}
