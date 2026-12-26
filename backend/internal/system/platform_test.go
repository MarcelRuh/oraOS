package system

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testAssets(tag string) []releaseAsset {
	return []releaseAsset{{Name: "SHA256SUMS"}, {Name: "SHA256SUMS.sig"}, {Name: "oraos_" + strings.TrimPrefix(tag, "v") + "_" + runtime.GOARCH + ".deb"}}
}

func TestUpdateOtherPlatform(t *testing.T) {
	s, _, _, dir := newService(t)
	assets := testAssets("v99.1.0")
	other := "arm64"
	if runtime.GOARCH == other {
		other = "amd64"
	}
	wrong := releaseAsset{Name: "oraos_99.1.0_" + other + ".deb"}
	for _, tc := range []struct {
		name   string
		assets []releaseAsset
		ok     bool
	}{
		{"nur fremd", []releaseAsset{assets[0], assets[1], wrong}, false},
		{"beide", append(assets, wrong), true},
		{"doppelt", append(assets, assets[2]), false},
		{"ohne Signatur", []releaseAsset{assets[0], assets[2]}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(release{Tag: "v99.1.0", Assets: tc.assets})
			}))
			defer srv.Close()
			u := NewUpdater(s, filepath.Join(dir, "updates"))
			u.API = srv.URL
			if err := u.Check(context.Background()); err != nil {
				t.Fatal(err)
			}
			if st := u.Status(); st.Available != tc.ok {
				t.Fatalf("falsche Architektur: %+v", st)
			}
		})
	}
}

func TestDuplicateDigest(t *testing.T) {
	hash := strings.Repeat("a", 64) + "  package.deb\n"
	if _, err := sumFor([]byte(hash+hash), "package.deb"); err == nil {
		t.Fatal("doppelte Prüfsumme angenommen")
	}
}

func TestPiModelAndTemperature(t *testing.T) {
	root := t.TempDir()
	write(t, root, "proc/cpuinfo", "processor : 0\nCPU implementer : 0x41\n")
	write(t, root, "sys/firmware/devicetree/base/model", "Raspberry Pi 4 Model B Rev 1.5\x00")
	s := Service{ProcRoot: filepath.Join(root, "proc"), SysRoot: filepath.Join(root, "sys")}
	if got := s.cpuModel(); got != "Raspberry Pi 4 Model B Rev 1.5" {
		t.Fatal(got)
	}
	if tempLabel("cpu_thermal", "") != "Prozessor" {
		t.Fatal("Temperatur")
	}
}

func TestStatsCounterResetAndCache(t *testing.T) {
	s, _, _, _ := newService(t)
	now := time.Unix(100, 0)
	s.nowFn = func() time.Time { return now }
	m := NewSampler(s)
	now = now.Add(time.Second)
	if got := m.Latest().At; !got.Equal(time.Unix(100, 0)) {
		t.Fatalf("unnötige Messung: %v", got)
	}
	write(t, filepath.Dir(s.ProcRoot), "proc/stat", "cpu  900 0 200 1 0 0 0 0 0 0\n")
	now = now.Add(time.Second)
	if got := m.Latest(); !got.At.Equal(now) || got.CPUPercent != 0 {
		t.Fatalf("Zähler zurückgesetzt: %+v", got)
	}
}

func TestPiThermalAlongsideSSD(t *testing.T) {
	root := t.TempDir()
	write(t, root, "class/hwmon/hwmon0/name", "nvme")
	write(t, root, "class/hwmon/hwmon0/temp1_input", "39000")
	write(t, root, "class/thermal/thermal_zone0/type", "cpu-thermal")
	write(t, root, "class/thermal/thermal_zone0/temp", "41500")
	s := Service{SysRoot: root}
	if got := s.temps(); len(got) != 2 || got[1].Label != "Prozessor" || got[1].Celsius != 41.5 {
		t.Fatal(got)
	}
}
