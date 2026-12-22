//go:build integration

package itest

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"oraos/internal/tlsutil"
)

const password = "Korrekt-Pferd-Batterie-9"

// Nur diese Seriennummern gibt es in der Test-VM. Jede andere Platte
// bricht den Test ab, bevor irgendetwas verändert wird.
var (
	systemSerial = "ORA-SYSTEM"
	dataSerial   = regexp.MustCompile(`^ORA-DATA-[1-9](-R[0-9]+)?$`)
	testPools    = []string{"tank", "einzeln", "daten", "wieder", "weg"}
)

// requireTestVM bricht ab, wenn der Test nicht in der Wegwerf-VM läuft.
func requireTestVM(t *testing.T) {
	t.Helper()
	if os.Getenv("ORAOS_INTEGRATION") != "1" {
		t.Skip("nur in der Test-VM (ORAOS_INTEGRATION=1, scripts/vm/oraos-itest.sh)")
	}
	if os.Geteuid() != 0 {
		t.Skip("braucht root (in der Test-VM)")
	}
	virt, _ := exec.Command("/usr/bin/systemd-detect-virt", "--vm").Output()
	if v := strings.TrimSpace(string(virt)); v != "qemu" && v != "kvm" {
		t.Fatalf("keine QEMU/KVM-VM erkannt (%q) – Abbruch, nichts verändert", v)
	}
	var out struct {
		Blockdevices []struct {
			Name   string  `json:"name"`
			Serial *string `json:"serial"`
			Type   string  `json:"type"`
		} `json:"blockdevices"`
	}
	raw, err := exec.Command("/usr/bin/lsblk", "-J", "-d", "-o", "NAME,SERIAL,TYPE").Output()
	if err != nil {
		t.Fatalf("lsblk: %v", err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("lsblk: %v", err)
	}
	data := 0
	for _, d := range out.Blockdevices {
		if d.Type != "disk" {
			continue
		}
		s := ""
		if d.Serial != nil {
			s = *d.Serial
		}
		switch {
		case s == systemSerial:
		case dataSerial.MatchString(s):
			data++
		default:
			t.Fatalf("fremde Platte %s (Seriennummer %q) – Abbruch, nichts verändert", d.Name, s)
		}
	}
	if data < 5 {
		t.Fatalf("nur %d Testplatten gefunden, erwartet 5", data)
	}
}

// kernelPath sucht eine Testplatte über ihre Seriennummer (nur Testhilfe).
func kernelPath(t *testing.T, serial string) string {
	t.Helper()
	raw, err := exec.Command("/usr/bin/lsblk", "-J", "-d", "-o", "PATH,SERIAL").Output()
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Blockdevices []struct {
			Path   string  `json:"path"`
			Serial *string `json:"serial"`
		} `json:"blockdevices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	for _, d := range out.Blockdevices {
		if d.Serial != nil && *d.Serial == serial {
			return d.Path
		}
	}
	t.Fatalf("Platte %s nicht gefunden", serial)
	return ""
}

// sh führt ein Hilfsprogramm des Tests aus (nicht über orad).
func sh(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return string(out)
}

func poolExists(name string) bool {
	return exec.Command("/usr/sbin/zpool", "list", "-H", "-o", "name", name).Run() == nil
}

// orad ist der echte Dienst als Kindprozess.
type orad struct {
	t       *testing.T
	bin     string
	dataDir string
	addr    string
	logPath string
	cmd     *exec.Cmd
}

func (o *orad) start() *client {
	o.t.Helper()
	logf, err := os.OpenFile(o.logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		o.t.Fatal(err)
	}
	o.cmd = exec.Command(o.bin, "--listen", o.addr, "--data-dir", o.dataDir, "--log-level", "debug")
	o.cmd.Stdout, o.cmd.Stderr = logf, logf
	if err := o.cmd.Start(); err != nil {
		o.t.Fatal(err)
	}
	logf.Close()
	deadline := time.Now().Add(60 * time.Second)
	// Nur dem Zertifikat dieser Testinstanz vertrauen. Beim ersten Start
	// legt orad es selbst an, bevor die API erreichbar ist.
	roots := x509.NewCertPool()
	var c *client
	for time.Now().Before(deadline) {
		if c == nil {
			pem, err := os.ReadFile(filepath.Join(o.dataDir, "tls", tlsutil.CertFile))
			if err != nil && !os.IsNotExist(err) {
				o.t.Fatal(err)
			}
			if !roots.AppendCertsFromPEM(pem) {
				time.Sleep(200 * time.Millisecond)
				continue
			}
			c = newClient(o.t, o.addr, roots)
		}
		probe := http.Client{Transport: c.c.Transport, Timeout: 3 * time.Second}
		res, err := probe.Get(c.base + "/api/v1/health")
		if err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return c
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	o.t.Fatalf("orad antwortet nicht\n%s", o.log())
	return nil
}

func (o *orad) stop() {
	if o.cmd == nil || o.cmd.Process == nil {
		return
	}
	_ = o.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- o.cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			o.t.Errorf("orad endete mit Fehler: %v", err)
		}
	case <-time.After(60 * time.Second):
		_ = o.cmd.Process.Kill()
		<-done
		o.t.Error("orad ließ sich nicht beenden")
	}
	o.cmd = nil
}

func (o *orad) log() string {
	b, _ := os.ReadFile(o.logPath)
	return string(b)
}

// client spricht die REST-API wie die Weboberfläche.
type client struct {
	t    *testing.T
	base string
	c    *http.Client
	csrf string
}

func newClient(t *testing.T, addr string, roots *x509.CertPool) *client {
	jar, _ := cookiejar.New(nil)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	t.Cleanup(tr.CloseIdleConnections)
	return &client{t: t, base: "https://" + addr, c: &http.Client{Jar: jar, Transport: tr, Timeout: 5 * time.Minute}}
}

func (c *client) do(method, path string, body any, csrf string) (int, []byte) {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		rd = bytes.NewReader(buf)
	}
	r, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	res, err := c.c.Do(r)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	return res.StatusCode, raw
}

func (c *client) call(method, path string, body any, want int, out any) {
	c.t.Helper()
	code, raw := c.do(method, path, body, c.csrf)
	if code != want {
		c.t.Fatalf("%s %s: Status %d, erwartet %d – %s", method, path, code, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			c.t.Fatalf("%s %s: %v – %s", method, path, err, raw)
		}
	}
}

func (c *client) fail(method, path string, body any, wantStatus int, wantCode string) {
	c.t.Helper()
	code, raw := c.do(method, path, body, c.csrf)
	var eb struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	_ = json.Unmarshal(raw, &eb)
	if code != wantStatus || eb.Error.Code != wantCode {
		c.t.Fatalf("%s %s: %d/%q, erwartet %d/%q – %s", method, path, code, eb.Error.Code, wantStatus, wantCode, raw)
	}
	c.t.Logf("abgelehnt wie erwartet (%s): %s", wantCode, eb.Error.Message)
}

func (c *client) preToken() string {
	c.t.Helper()
	var out struct {
		CSRFToken string `json:"csrfToken"`
	}
	c.call("GET", "/api/v1/auth/csrf", nil, http.StatusOK, &out)
	return out.CSRFToken
}

type session struct {
	CSRFToken string `json:"csrfToken"`
	User      struct{ Name, Role string }
}

func (c *client) setup(code string) {
	c.t.Helper()
	tok := c.preToken()
	var s session
	st, raw := c.do("POST", "/api/v1/setup", map[string]string{"code": code, "name": "admin", "password": password}, tok)
	if st != http.StatusCreated {
		c.t.Fatalf("Einrichtung: %d %s", st, raw)
	}
	if err := json.Unmarshal(raw, &s); err != nil || s.CSRFToken == "" {
		c.t.Fatalf("Einrichtung: %v %s", err, raw)
	}
	c.csrf = s.CSRFToken
}

func (c *client) login() {
	c.t.Helper()
	tok := c.preToken()
	var s session
	st, raw := c.do("POST", "/api/v1/auth/login", map[string]string{"name": "admin", "password": password}, tok)
	if st != http.StatusOK {
		c.t.Fatalf("Anmeldung: %d %s", st, raw)
	}
	if err := json.Unmarshal(raw, &s); err != nil || s.CSRFToken == "" {
		c.t.Fatalf("Anmeldung: %v %s", err, raw)
	}
	c.csrf = s.CSRFToken
}

type disk struct {
	ByID      string   `json:"byId"`
	DevPath   string   `json:"devPath"`
	Serial    string   `json:"serial"`
	Model     string   `json:"model"`
	SizeBytes uint64   `json:"sizeBytes"`
	Role      string   `json:"role"`
	Reasons   []string `json:"reasons"`
	HasData   bool     `json:"hasData"`
	DataHints []string `json:"dataHints"`
	Pool      string   `json:"pool"`
}

type inventory struct {
	Disks        []disk   `json:"disks"`
	FailClosed   bool     `json:"failClosed"`
	Warnings     []string `json:"warnings"`
	ZFSAvailable bool     `json:"zfsAvailable"`
}

func (c *client) disks() (inventory, map[string]disk) {
	c.t.Helper()
	var inv inventory
	c.call("GET", "/api/v1/disks", nil, http.StatusOK, &inv)
	by := map[string]disk{}
	for _, d := range inv.Disks {
		by[d.Serial] = d
	}
	return inv, by
}

type preview struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	ConfirmText string `json:"confirmText"`
	ConfirmKind string `json:"confirmKind"`
	Summary     struct {
		Text     string   `json:"text"`
		Warnings []string `json:"warnings"`
		Force    bool     `json:"force"`
		Wipe     []disk   `json:"wipe"`
		Layout   struct {
			Kind string `json:"kind"`
		} `json:"layout"`
	} `json:"summary"`
	Commands [][]string `json:"commands"`
}

func (c *client) plan(name, layout string, ids ...string) preview {
	c.t.Helper()
	pool := map[string]any{"name": name, "disks": ids}
	if layout != "" {
		pool["layout"] = layout
	}
	var pv preview
	c.call("POST", "/api/v1/plans", map[string]any{"action": "pool.create", "pool": pool}, http.StatusCreated, &pv)
	c.t.Logf("Vorschau %s: %s", name, pv.Summary.Text)
	for _, w := range pv.Summary.Warnings {
		c.t.Logf("  Warnung: %s", w)
	}
	for _, cmd := range pv.Commands {
		c.t.Logf("  $ %s", strings.Join(cmd, " "))
		// Regel 3: Platten nur über by-id.
		for _, a := range cmd {
			if strings.HasPrefix(a, "/dev/") && !strings.HasPrefix(a, "/dev/disk/by-id/") {
				c.t.Fatalf("Befehl nutzt Kernel-Pfad %q: %v", a, cmd)
			}
		}
	}
	if pv.State != "ready" || pv.ConfirmText != name {
		c.t.Fatalf("Vorschau: %+v", pv)
	}
	return pv
}

type job struct {
	ID       string  `json:"id"`
	State    string  `json:"state"`
	Progress float64 `json:"progress"`
	Message  string  `json:"message"`
	Error    string  `json:"error"`
}

func (c *client) execute(pv preview) job {
	c.t.Helper()
	var ex struct {
		JobID string `json:"jobId"`
	}
	c.call("POST", "/api/v1/plans/"+pv.ID+"/execute", map[string]string{"confirm": pv.ConfirmText}, http.StatusAccepted, &ex)
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		var j job
		c.call("GET", "/api/v1/jobs/"+ex.JobID, nil, http.StatusOK, &j)
		if j.State == "done" || j.State == "failed" {
			if j.State != "done" {
				c.t.Fatalf("Auftrag fehlgeschlagen: %+v", j)
			}
			return j
		}
		time.Sleep(250 * time.Millisecond)
	}
	c.t.Fatal("Auftrag wurde nicht fertig")
	return job{}
}

func hasCmd(cmds [][]string, prog, sub string) []string {
	for _, c := range cmds {
		if len(c) > 1 && filepath.Base(c[0]) == prog && (sub == "" || c[1] == sub) {
			return c
		}
	}
	return nil
}

// zfsProp liest eine Eigenschaft direkt mit zfs/zpool (Gegenprobe).
func zfsProp(t *testing.T, tool, prop, target string) string {
	t.Helper()
	return strings.TrimSpace(sh(t, "/usr/sbin/"+tool, "get", "-H", "-o", "value", prop, target))
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// TestVMPoolCreate ist das Phase-1-Ziel auf echter Hardware-Emulation:
// orad läuft als echter Dienst, legt über die API echte ZFS-Pools an und
// hält dabei die Sicherheitsregeln ein.
func TestVMPoolCreate(t *testing.T) {
	requireTestVM(t)
	bin := os.Getenv("ORAOS_ITEST_ORAD")
	if bin == "" {
		t.Fatal("ORAOS_ITEST_ORAD (Pfad zu orad) fehlt")
	}
	for _, p := range testPools {
		if poolExists(p) {
			t.Fatalf("Pool %s existiert schon – VM ist nicht frisch", p)
		}
	}
	t.Cleanup(func() {
		for _, p := range testPools {
			if poolExists(p) {
				if out, err := exec.Command("/usr/sbin/zpool", "destroy", "-f", p).CombinedOutput(); err != nil {
					t.Errorf("Aufräumen %s: %v %s", p, err, out)
				}
			}
		}
	})

	// Regel 5 vorbereiten: ORA-DATA-5 bekommt ein Dateisystem mit Inhalt.
	d5 := kernelPath(t, "ORA-DATA-5")
	sh(t, "/usr/sbin/mkfs.ext4", "-q", "-F", "-L", "fotos", d5)
	sh(t, "/usr/bin/udevadm", "settle")

	dir := t.TempDir()
	o := &orad{t: t, bin: bin, dataDir: filepath.Join(dir, "data"), addr: freePort(t), logPath: filepath.Join(dir, "orad.log")}
	c := o.start()
	t.Cleanup(func() {
		o.stop()
		if t.Failed() || testing.Verbose() {
			t.Logf("--- orad-Protokoll ---\n%s", o.log())
		}
	})

	// Einrichtungs-Code aus der Datei (wie Konsole/Bildschirm).
	raw, err := os.ReadFile(filepath.Join(o.dataDir, "setup-code"))
	if err != nil {
		t.Fatalf("Einrichtungs-Code-Datei: %v", err)
	}
	if fi, _ := os.Stat(filepath.Join(o.dataDir, "setup-code")); fi.Mode().Perm() != 0o600 {
		t.Errorf("setup-code hat Rechte %v", fi.Mode().Perm())
	}
	code := strings.SplitN(string(raw), "\n", 2)[0]
	c.setup(code)
	if _, err := os.Stat(filepath.Join(o.dataDir, "setup-code")); !os.IsNotExist(err) {
		t.Error("setup-code-Datei nach der Einrichtung nicht gelöscht")
	}

	// Inventur auf echten (virtuellen) Platten.
	inv, by := c.disks()
	for _, d := range inv.Disks {
		t.Logf("Platte %-9s %-12s %-10s %6d MiB  Daten=%v %v  %s", d.DevPath, d.Serial, d.Role, d.SizeBytes>>20, d.HasData, d.DataHints, d.ByID)
	}
	if inv.FailClosed || !inv.ZFSAvailable {
		t.Fatalf("Inventur: failClosed=%v zfs=%v %v", inv.FailClosed, inv.ZFSAvailable, inv.Warnings)
	}
	sys := by[systemSerial]
	if sys.Role != "system" {
		t.Fatalf("Systemplatte nicht gesperrt: %+v", sys)
	}
	for i := 1; i <= 5; i++ {
		d := by[fmt.Sprintf("ORA-DATA-%d", i)]
		if d.Role != "available" || !strings.HasPrefix(d.ByID, "/dev/disk/by-id/") {
			t.Fatalf("ORA-DATA-%d: %+v", i, d)
		}
		if want := i == 5; d.HasData != want {
			t.Fatalf("ORA-DATA-%d: hasData=%v, erwartet %v (%v)", i, d.HasData, want, d.DataHints)
		}
	}
	d1, d2, d3, d4 := by["ORA-DATA-1"].ByID, by["ORA-DATA-2"].ByID, by["ORA-DATA-3"].ByID, by["ORA-DATA-4"].ByID
	d5id := by["ORA-DATA-5"].ByID

	// SMART auf QEMU-Platten: Antwort ohne Fehler, auch wenn SMART fehlt.
	for _, id := range []string{d1, sys.ByID} {
		var sm map[string]any
		c.call("GET", "/api/v1/disks/"+filepath.Base(id)+"/smart", nil, http.StatusOK, &sm)
		t.Logf("SMART %s: health=%v", filepath.Base(id), sm["health"])
	}

	// Regel 1 + 3.
	c.fail("POST", "/api/v1/plans", map[string]any{"action": "pool.create",
		"pool": map[string]any{"name": "tank", "disks": []string{d1, sys.ByID}}},
		http.StatusConflict, "disk_not_available")
	c.fail("POST", "/api/v1/plans", map[string]any{"action": "pool.create",
		"pool": map[string]any{"name": "tank", "disks": []string{by["ORA-DATA-1"].DevPath}}},
		http.StatusBadRequest, "invalid_disk")

	// 1. Spiegel aus zwei leeren Platten.
	var lc struct {
		Recommended struct {
			Kind      string `json:"kind"`
			DiskCount int    `json:"diskCount"`
		} `json:"recommended"`
	}
	c.call("POST", "/api/v1/pools/layouts", map[string]any{"disks": []string{d1, d2}}, http.StatusOK, &lc)
	if lc.Recommended.Kind != "mirror" || lc.Recommended.DiskCount != 2 {
		t.Fatalf("Empfehlung: %+v", lc)
	}
	pv := c.plan("tank", "", d1, d2)
	if hasCmd(pv.Commands, "wipefs", "") != nil || pv.Summary.Force {
		t.Fatalf("leere Platten brauchen weder wipefs noch -f: %v", pv.Commands)
	}
	if poolExists("tank") {
		t.Fatal("Vorschau hat etwas verändert")
	}
	c.fail("POST", "/api/v1/plans/"+pv.ID+"/execute", map[string]string{"confirm": "TANK"},
		http.StatusBadRequest, "confirm_mismatch")
	c.execute(pv)
	if !poolExists("tank") {
		t.Fatal("Pool tank fehlt nach dem Auftrag")
	}
	t.Logf("zpool status -P tank:\n%s", sh(t, "/usr/sbin/zpool", "status", "-P", "tank"))
	status := sh(t, "/usr/sbin/zpool", "status", "-P", "tank")
	for _, id := range []string{d1, d2} {
		if !strings.Contains(status, id) {
			t.Errorf("zpool status nennt %s nicht (Regel 3)", id)
		}
	}
	if strings.Contains(status, " /dev/sd") {
		t.Error("Pool nutzt Kernel-Pfade statt by-id")
	}
	// OpenZFS ≥ 2.3 zeigt xattr=sa als "on" an (sa ist dort Standard und
	// gleichbedeutend mit on); ältere Versionen zeigen "posixacl" statt "posix".
	for prop, want := range map[string][]string{
		"compression": {"lz4"}, "org.oraos:managed": {"yes"}, "mountpoint": {"/mnt/tank"},
		"atime": {"off"}, "xattr": {"sa", "on"}, "acltype": {"posix", "posixacl"},
	} {
		if got := zfsProp(t, "zfs", prop, "tank"); !slices.Contains(want, got) {
			t.Errorf("tank %s=%q, erwartet eins von %q", prop, got, want)
		}
	}
	if got := zfsProp(t, "zpool", "ashift", "tank"); got != "12" {
		t.Errorf("ashift=%q", got)
	}
	if fi, err := os.Stat("/mnt/tank"); err != nil || !fi.IsDir() {
		t.Errorf("/mnt/tank nicht eingehängt: %v", err)
	}

	// Belegte Platten und vergebene Namen.
	_, by = c.disks()
	if d := by["ORA-DATA-1"]; d.Role != "in_use" || d.Pool != "tank" {
		t.Errorf("ORA-DATA-1 nach dem Anlegen: %+v", d)
	}
	c.fail("POST", "/api/v1/plans", map[string]any{"action": "pool.create",
		"pool": map[string]any{"name": "neu", "disks": []string{d1}}},
		http.StatusConflict, "disk_not_available")
	c.fail("POST", "/api/v1/plans", map[string]any{"action": "pool.create",
		"pool": map[string]any{"name": "tank", "disks": []string{d3}}},
		http.StatusConflict, "pool_name_taken")

	// 2. Regel 4: Platte verschwindet zwischen Vorschau und Bestätigung.
	pv = c.plan("weg", "", d3)
	k3 := kernelPath(t, "ORA-DATA-3")
	host := sh(t, "/usr/bin/readlink", "-f", "/sys/block/"+filepath.Base(k3)+"/device")
	if err := os.WriteFile("/sys/block/"+filepath.Base(k3)+"/device/delete", []byte("1"), 0); err != nil {
		t.Fatalf("Platte entfernen: %v", err)
	}
	sh(t, "/usr/bin/udevadm", "settle")
	c.fail("POST", "/api/v1/plans/"+pv.ID+"/execute", map[string]string{"confirm": "weg"},
		http.StatusConflict, "disk_changed")
	if poolExists("weg") {
		t.Fatal("Pool trotz getauschter Platte angelegt")
	}
	rescanSCSI(t, host)
	waitByID(t, d3)

	// 3. §18 Nr. 6: Pool aus einer einzelnen Platte nur mit Warnung.
	c.call("POST", "/api/v1/pools/layouts", map[string]any{"disks": []string{d3}}, http.StatusOK, &lc)
	if lc.Recommended.Kind != "single" {
		t.Fatalf("Empfehlung für eine Platte: %+v", lc)
	}
	pv = c.plan("einzeln", "", d3)
	if pv.Summary.Layout.Kind != "single" || len(pv.Summary.Warnings) == 0 {
		t.Fatalf("Einzelplatte ohne Warnung: %+v", pv.Summary)
	}
	c.execute(pv)

	// 4. Regel 5: Platte mit Dateisystem wird nur mit Löschschritt verwendet.
	_, by = c.disks()
	if d := by["ORA-DATA-5"]; !d.HasData || d.Role != "available" {
		t.Fatalf("ORA-DATA-5 mit ext4 nicht markiert: %+v", d)
	}
	t.Logf("ORA-DATA-5 Hinweise: %v", by["ORA-DATA-5"].DataHints)
	pv = c.plan("daten", "mirror", d4, d5id)
	w := hasCmd(pv.Commands, "wipefs", "")
	if w == nil || !slices.Contains(w, "--all") || w[len(w)-1] != d5id || len(pv.Summary.Wipe) != 1 {
		t.Fatalf("Löschschritt fehlt oder trifft die falsche Platte: %v", pv.Commands)
	}
	if cr := hasCmd(pv.Commands, "zpool", "create"); !slices.Contains(cr, "-f") || slices.Contains(cr, d1) {
		t.Fatalf("zpool create: %v", cr)
	}
	c.execute(pv)
	if out := sh(t, "/usr/sbin/blkid", "-o", "export", d5id); strings.Contains(out, "TYPE=ext4") {
		t.Errorf("ext4 nach wipefs noch da:\n%s", out)
	}

	// 5. Alte ZFS-Kennungen: zerstörter Pool hinterlässt Labels → Löschschritt.
	sh(t, "/usr/sbin/zpool", "destroy", "einzeln")
	sh(t, "/usr/bin/udevadm", "settle")
	_, by = c.disks()
	if d := by["ORA-DATA-3"]; !d.HasData || d.Role != "available" {
		t.Fatalf("ORA-DATA-3 mit alten ZFS-Labels: %+v", d)
	}
	t.Logf("ORA-DATA-3 Hinweise nach zpool destroy: %v", by["ORA-DATA-3"].DataHints)
	pv = c.plan("wieder", "", d3)
	if hasCmd(pv.Commands, "wipefs", "") == nil {
		t.Fatalf("alte ZFS-Labels ohne Löschschritt: %v", pv.Commands)
	}
	c.execute(pv)

	// Pools über die API (echtes JSON von zpool).
	var pools struct {
		Pools []struct {
			Name   string `json:"name"`
			Health string `json:"health"`
			State  string `json:"state"`
			Vdevs  []struct {
				Type     string `json:"type"`
				Children []struct {
					Path string `json:"path"`
					GUID string `json:"guid"`
				} `json:"children"`
			} `json:"vdevs"`
			SizeBytes uint64 `json:"sizeBytes"`
		} `json:"pools"`
		ZFSAvailable bool `json:"zfsAvailable"`
	}
	c.call("GET", "/api/v1/pools", nil, http.StatusOK, &pools)
	names := []string{}
	for _, p := range pools.Pools {
		names = append(names, p.Name)
		if p.Health != "ONLINE" || p.SizeBytes == 0 || len(p.Vdevs) == 0 {
			t.Errorf("Pool %+v", p)
		}
		if p.Name == "tank" {
			if p.Vdevs[0].Type != "mirror" || len(p.Vdevs[0].Children) != 2 ||
				!strings.HasPrefix(p.Vdevs[0].Children[0].Path, "/dev/disk/by-id/") {
				t.Errorf("tank-Aufbau: %+v", p.Vdevs)
			}
		}
	}
	slices.Sort(names)
	if !pools.ZFSAvailable || !slices.Equal(names, []string{"daten", "tank", "wieder"}) {
		t.Fatalf("Pools: %v (zfs=%v)", names, pools.ZFSAvailable)
	}

	// Audit-Log: alle Befehle protokolliert, Kette intakt.
	var audit struct {
		Entries []struct {
			Action string          `json:"action"`
			Event  string          `json:"event"`
			Detail json.RawMessage `json:"detail"`
		} `json:"entries"`
	}
	c.call("GET", "/api/v1/audit?limit=500", nil, http.StatusOK, &audit)
	events := map[string]int{}
	wiped := false
	for _, e := range audit.Entries {
		events[e.Event]++
		if e.Event == "command" && strings.Contains(string(e.Detail), "wipefs --all") {
			wiped = true
		}
	}
	t.Logf("Audit-Ereignisse: %v", events)
	// tank 1 + einzeln 1 + daten 3 + wieder 3 Befehle; 1 falsche Bestätigung; 1 Abbruch (disk_changed).
	if events["command"] < 8 || events["rejected"] < 1 || events["failed"] < 1 || events["done"] < 4 || !wiped {
		t.Errorf("Audit unvollständig: %v (wipefs protokolliert: %v)", events, wiped)
	}
	var ver struct {
		OK bool `json:"ok"`
	}
	c.call("GET", "/api/v1/audit/verify", nil, http.StatusOK, &ver)
	if !ver.OK {
		t.Error("Audit-Kette nicht intakt")
	}

	// Neustart: Konto und Pools bleiben, keine erneute Einrichtung.
	o.stop()
	c2 := o.start()
	var need struct {
		Needed bool `json:"needed"`
	}
	c2.call("GET", "/api/v1/setup", nil, http.StatusOK, &need)
	if need.Needed {
		t.Fatal("nach Neustart wird wieder eine Einrichtung verlangt")
	}
	c2.login()
	c2.call("GET", "/api/v1/pools", nil, http.StatusOK, &pools)
	if len(pools.Pools) != 3 {
		t.Fatalf("nach Neustart %d Pools", len(pools.Pools))
	}

	// Reparatur wie im Assistenten: Eine Seite des Spiegels fällt weg.
	// Die größere Platte aus dem Testpool „daten“ wird frei und dient als Ersatz.
	var oldGUID string
	for _, p := range pools.Pools {
		if p.Name == "tank" && len(p.Vdevs) == 1 {
			for _, child := range p.Vdevs[0].Children {
				if strings.TrimSuffix(child.Path, "-part1") == d1 {
					oldGUID = child.GUID
				}
			}
		}
	}
	if oldGUID == "" {
		t.Fatal("Kennung der ersten Spiegelplatte fehlt")
	}
	sh(t, "/usr/sbin/zpool", "destroy", "daten")
	sh(t, "/usr/sbin/zpool", "offline", "tank", oldGUID)
	k1 := kernelPath(t, "ORA-DATA-1")
	if err := os.WriteFile("/sys/block/"+filepath.Base(k1)+"/device/delete", []byte("1"), 0); err != nil {
		t.Fatal(err)
	}
	sh(t, "/usr/bin/udevadm", "settle")
	_, by = c2.disks()
	if _, ok := by["ORA-DATA-1"]; ok || by["ORA-DATA-5"].Role != "available" {
		t.Fatalf("Inventar vor dem Tausch: %+v", by)
	}
	var swap struct {
		ID, State, ConfirmText string
		Commands               [][]string
	}
	c2.call("POST", "/api/v1/plans", map[string]any{"action": "pool.replace",
		"poolReplace": map[string]string{"pool": "tank", "old": oldGUID, "new": d5id}}, http.StatusCreated, &swap)
	cmd := hasCmd(swap.Commands, "zpool", "replace")
	if swap.State != "ready" || swap.ConfirmText != "ORA-DATA-5" || len(cmd) == 0 || !slices.Equal(cmd[1:], []string{"replace", "tank", oldGUID, d5id}) {
		t.Fatalf("Falsche Tauschvorschau: %+v", swap)
	}
	c2.execute(preview{ID: swap.ID, ConfirmText: swap.ConfirmText})
	sh(t, "/usr/sbin/zpool", "wait", "-t", "replace,resilver", "tank")
	status = sh(t, "/usr/sbin/zpool", "status", "-P", "tank")
	if zfsProp(t, "zpool", "health", "tank") != "ONLINE" || !strings.Contains(status, d5id) || !strings.Contains(status, d2) || strings.Contains(status, d1) {
		t.Fatalf("Spiegel nach der Reparatur: %s", status)
	}
	t.Log("Spiegel nach dem Plattentausch wieder ONLINE")
}

// rescanSCSI meldet eine entfernte Platte wieder an (wie Wiedereinstecken).
func rescanSCSI(t *testing.T, devPath string) {
	t.Helper()
	// devPath: /sys/devices/…/hostN/targetN:C:T/N:C:T:L
	devPath = strings.TrimSpace(devPath)
	hctl := strings.Split(filepath.Base(devPath), ":")
	var hostDir string
	for p := devPath; p != "/" && p != "."; p = filepath.Dir(p) {
		if strings.HasPrefix(filepath.Base(p), "host") {
			hostDir = filepath.Base(p)
			break
		}
	}
	if hostDir == "" || len(hctl) != 4 {
		t.Fatalf("SCSI-Adresse unklar: %s", devPath)
	}
	scan := "/sys/class/scsi_host/" + hostDir + "/scan"
	if err := os.WriteFile(scan, []byte(strings.Join(hctl[1:], " ")), 0); err != nil {
		t.Fatalf("SCSI-Rescan: %v", err)
	}
	sh(t, "/usr/bin/udevadm", "settle")
}

func waitByID(t *testing.T, id string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(id); err == nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("%s kam nicht zurück", id)
}
