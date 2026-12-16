package sysexec

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oraos/internal/rules"
)

const (
	diskA = "/dev/disk/by-id/ata-QEMU_HARDDISK_ORA-DATA-1"
	diskB = "/dev/disk/by-id/ata-QEMU_HARDDISK_ORA-DATA-2"
	diskC = "/dev/disk/by-id/ata-QEMU_HARDDISK_ORA-DATA-3"
	diskD = "/dev/disk/by-id/ata-QEMU_HARDDISK_ORA-DATA-4"
)

func TestWhitelistHasNoShellAndAbsolutePaths(t *testing.T) {
	if len(programs) == 0 {
		t.Fatal("Whitelist leer")
	}
	for id, p := range Programs() {
		if rules.IsShell(p) || rules.IsShell(string(id)) {
			t.Errorf("Whitelist-Eintrag %s → %s ist eine Shell", id, p)
		}
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			t.Errorf("%s: Pfad %q ist nicht absolut/kanonisch", id, p)
		}
		if !strings.HasPrefix(p, "/usr/bin/") && !strings.HasPrefix(p, "/usr/sbin/") {
			t.Errorf("%s: Pfad %q liegt nicht in /usr/bin oder /usr/sbin", id, p)
		}
		if filepath.Base(p) != string(id) {
			t.Errorf("%s: Dateiname %q passt nicht zur ID", id, p)
		}
	}
}

func TestParseByID(t *testing.T) {
	ok := []string{
		diskA,
		"/dev/disk/by-id/nvme-Samsung_SSD_980_1TB_S64ANS0T123456X",
		"/dev/disk/by-id/wwn-0x5000c500a1b2c3d4",
		"/dev/disk/by-id/scsi-0QEMU_QEMU_HARDDISK_ORA-DATA-1",
		"/dev/disk/by-id/nvme-eui.0025385a11b2c3d4",
		"/dev/disk/by-id/usb-WD_Elements_25A3_5758:0",
	}
	for _, s := range ok {
		if _, err := ParseByID(s); err != nil {
			t.Errorf("ParseByID(%q) = %v", s, err)
		}
	}
	bad := []string{
		"", "/dev/sda", "/dev/disk/by-id/", "/dev/disk/by-id/..", "/dev/disk/by-id/.",
		"/dev/disk/by-id/ata-X-part1", "/dev/disk/by-id/ata-X-part12",
		"/dev/disk/by-id/../../sda", "/dev/disk/by-id/a b", "/dev/disk/by-id/a;b",
		"/dev/disk/by-id/a\nb", "/dev/disk/by-path/pci-0000", "dev/disk/by-id/ata-X",
		"/dev/disk/by-id/ata-X/", "/dev/disk/by-id/" + strings.Repeat("x", 300),
	}
	for _, s := range bad {
		if _, err := ParseByID(s); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseByID(%q) = %v, erwartet ErrInvalid", s, err)
		}
	}
}

func TestParsePoolName(t *testing.T) {
	for _, s := range []string{"tank", "daten", "a", "pool_2", "nas-1", strings.Repeat("a", 32)} {
		if _, err := ParsePoolName(s); err != nil {
			t.Errorf("ParsePoolName(%q) = %v", s, err)
		}
	}
	for _, s := range []string{
		"", "Tank", "1pool", "-x", "_x", "mirror", "mirror2", "raidz", "raidz1", "raidz2",
		"draid", "draid1x", "spare", "spares", "log", "cache", "special", "dedup",
		"c0", "c1t0d0", "boot", "var", "etc", "mnt", "home", "root", "usr", "tmp",
		"a.b", "a/b", "a b", "ä", strings.Repeat("a", 33), "pool;rm",
	} {
		if _, err := ParsePoolName(s); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParsePoolName(%q) = %v, erwartet ErrInvalid", s, err)
		}
	}
}

func TestZpoolCreate(t *testing.T) {
	c, err := ZpoolCreate("tank", []Vdev{{Kind: VdevMirror, Disks: []ByID{diskA, diskB}}, {Kind: VdevMirror, Disks: []ByID{diskC, diskD}}}, CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := "zpool create -o ashift=12 -o autotrim=off -O compression=lz4 -O xattr=sa -O acltype=posixacl -O atime=off -O org.oraos:managed=yes -m /mnt/tank tank mirror " +
		diskA + " " + diskB + " mirror " + diskC + " " + diskD
	if c.String() != want {
		t.Errorf("String()\n got %s\nwant %s", c, want)
	}
	if !c.Destructive() {
		t.Error("zpool create muss verändernd sein")
	}
	if got := c.Devices(); len(got) != 4 || got[0] != diskA || got[3] != diskD {
		t.Errorf("Devices() = %v", got)
	}

	c, err = ZpoolCreate("solo", []Vdev{{Kind: VdevSingle, Disks: []ByID{diskA}}}, CreateOptions{Ashift: 13, Autotrim: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(c.String(), "-m /mnt/solo solo "+diskA) || !strings.Contains(c.String(), "ashift=13 -o autotrim=on") {
		t.Errorf("single: %s", c)
	}
	if strings.Contains(c.String(), " -f ") {
		t.Errorf("ohne Force kein -f: %s", c)
	}

	c, err = ZpoolCreate("tank", []Vdev{{Kind: VdevMirror, Disks: []ByID{diskA, diskB}}}, CreateOptions{Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(c.String(), "zpool create -f -o ashift=12 ") {
		t.Errorf("Force: %s", c)
	}

	bad := []struct {
		name  string
		pool  PoolName
		vdevs []Vdev
		o     CreateOptions
	}{
		{"Poolname", "Mirror", []Vdev{{VdevMirror, []ByID{diskA, diskB}}}, CreateOptions{}},
		{"keine Gruppe", "tank", nil, CreateOptions{}},
		{"mirror mit 1", "tank", []Vdev{{VdevMirror, []ByID{diskA}}}, CreateOptions{}},
		{"raidz1 mit 2", "tank", []Vdev{{VdevRaidZ1, []ByID{diskA, diskB}}}, CreateOptions{}},
		{"raidz2 mit 3", "tank", []Vdev{{VdevRaidZ2, []ByID{diskA, diskB, diskC}}}, CreateOptions{}},
		{"single mit 2", "tank", []Vdev{{VdevSingle, []ByID{diskA, diskB}}}, CreateOptions{}},
		{"doppelt", "tank", []Vdev{{VdevMirror, []ByID{diskA, diskA}}}, CreateOptions{}},
		{"doppelt über Gruppen", "tank", []Vdev{{VdevMirror, []ByID{diskA, diskB}}, {VdevMirror, []ByID{diskB, diskC}}}, CreateOptions{}},
		{"gemischt", "tank", []Vdev{{VdevMirror, []ByID{diskA, diskB}}, {VdevRaidZ1, []ByID{diskC, diskD, diskA}}}, CreateOptions{}},
		{"unbekannter Typ", "tank", []Vdev{{"draid", []ByID{diskA, diskB, diskC}}}, CreateOptions{}},
		{"Partition", "tank", []Vdev{{VdevMirror, []ByID{diskA, diskB + "-part1"}}}, CreateOptions{}},
		{"kernelname", "tank", []Vdev{{VdevMirror, []ByID{diskA, "/dev/sdb"}}}, CreateOptions{}},
		{"option als platte", "tank", []Vdev{{VdevMirror, []ByID{diskA, "-f"}}}, CreateOptions{}},
		{"ashift", "tank", []Vdev{{VdevMirror, []ByID{diskA, diskB}}}, CreateOptions{Ashift: 20}},
	}
	for _, b := range bad {
		if _, err := ZpoolCreate(b.pool, b.vdevs, b.o); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, erwartet ErrInvalid", b.name, err)
		}
	}
}

func TestDestructiveClassification(t *testing.T) {
	scan, _ := WipefsScan(diskA)
	all, _ := WipefsAll(diskA)
	smart, _ := SmartctlAll(diskA)
	destroy, _ := ZpoolDestroy("tank")
	cases := map[string]struct {
		c    Cmd
		want bool
	}{
		"lsblk":         {LsblkJSON(), false},
		"findmnt":       {FindmntJSON(), false},
		"zpool status":  {ZpoolStatusJSON(), false},
		"zpool list":    {ZpoolListJSON(), false},
		"zfs list":      {ZfsListJSON(), false},
		"zpool version": {ZpoolVersion(), false},
		"udev settle":   {UdevSettle(), false},
		"wipefs scan":   {scan, false},
		"smartctl":      {smart, false},
		"wipefs all":    {all, true},
		"zpool destroy": {destroy, true},
		// Formen, die kein Bauer erzeugt, gelten als verändernd.
		"udevadm trigger":    {Cmd{prog: Udevadm, args: []string{"trigger"}, timeout: time.Second}, true},
		"smartctl test":      {Cmd{prog: Smartctl, args: []string{"-t", "long", diskA}, timeout: time.Second}, true},
		"wipefs ohne no-act": {Cmd{prog: Wipefs, args: []string{diskA}, timeout: time.Second}, true},
		"wipefs gemischt":    {Cmd{prog: Wipefs, args: []string{"--no-act", "-a", diskA}, timeout: time.Second}, true},
		"zfs destroy":        {Cmd{prog: Zfs, args: []string{"destroy", "tank/x"}, timeout: time.Second}, true},
		"zpool leer":         {Cmd{prog: Zpool, timeout: time.Second}, true},
	}
	for name, tc := range cases {
		if got := tc.c.Destructive(); got != tc.want {
			t.Errorf("%s: Destructive() = %v, erwartet %v", name, got, tc.want)
		}
	}
}

func TestCmdJSONRoundTripAndTamper(t *testing.T) {
	c, err := ZpoolCreate("tank", []Vdev{{Kind: VdevMirror, Disks: []ByID{diskA, diskB}}}, CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var back Cmd
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !back.Equal(c) {
		t.Errorf("Rundreise: %s != %s", back, c)
	}

	for name, raw := range map[string]string{
		"fremdes Programm": `{"program":"rm","args":["-rf","/"],"timeoutMs":1000}`,
		"Pfad statt ID":    `{"program":"/usr/sbin/zpool","args":["status"],"timeoutMs":1000}`,
		"Kernelname":       `{"program":"wipefs","args":["--all","/dev/sda"],"timeoutMs":1000}`,
		"Partition":        `{"program":"wipefs","args":["--all","` + diskA + `-part1"],"timeoutMs":1000}`,
		"NUL":              `{"program":"zpool","args":["status\u0000"],"timeoutMs":1000}`,
		"Steuerzeichen":    `{"program":"zpool","args":["status\n"],"timeoutMs":1000}`,
		"Zeitlimit 0":      `{"program":"zpool","args":["status"],"timeoutMs":0}`,
		"Zeitlimit riesig": `{"program":"zpool","args":["status"],"timeoutMs":99999999999}`,
	} {
		var x Cmd
		if err := json.Unmarshal([]byte(raw), &x); err == nil {
			t.Errorf("%s: manipulierter Befehl wurde angenommen: %s", name, x)
		}
	}
}

func TestQuote(t *testing.T) {
	for in, want := range map[string]string{
		"tank": "tank", "a b": "'a b'", "it's": `'it'\''s'`, "": "''", "x=1,y": "x=1,y",
	} {
		if got := quote(in); got != want {
			t.Errorf("quote(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

func TestAuthorize(t *testing.T) {
	all, _ := WipefsAll(diskA)
	ctx := context.Background()

	if err := Authorize(ctx, LsblkJSON()); err != nil {
		t.Errorf("lesender Befehl: %v", err)
	}
	if err := Authorize(ctx, all); !errors.Is(err, ErrNoPermit) {
		t.Errorf("ohne Freigabe: %v", err)
	}
	if err := Authorize(WithPermit(ctx, Permit{PlanID: "p1"}), all); !errors.Is(err, ErrNoPermit) {
		t.Errorf("Freigabe ohne Check: %v", err)
	}
	if err := Authorize(WithPermit(ctx, Permit{Check: func(context.Context, Cmd) error { return nil }}), all); !errors.Is(err, ErrNoPermit) {
		t.Errorf("Freigabe ohne Plan-ID: %v", err)
	}
	errSerial := errors.New("Seriennummer geändert")
	var seen []ByID
	p := Permit{PlanID: "p1", Check: func(_ context.Context, c Cmd) error {
		seen = c.Devices()
		return errSerial
	}}
	if err := Authorize(WithPermit(ctx, p), all); !errors.Is(err, errSerial) {
		t.Errorf("fehlschlagender Check: %v", err)
	}
	if len(seen) != 1 || seen[0] != diskA {
		t.Errorf("Check sah Platten %v", seen)
	}
	p.Check = func(context.Context, Cmd) error { return nil }
	if err := Authorize(WithPermit(ctx, p), all); err != nil {
		t.Errorf("gültige Freigabe: %v", err)
	}
	if err := Authorize(ctx, Cmd{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("Nullwert: %v", err)
	}
}

func TestExecRefusesWithoutPermitBeforeTouchingAnything(t *testing.T) {
	e := NewExec(nil)
	e.statFn = func(string) (os.FileInfo, error) {
		t.Fatal("Programmdatei geprüft, obwohl die Freigabe fehlt")
		return nil, nil
	}
	all, _ := WipefsAll(diskA)
	if _, err := e.Run(context.Background(), all); !errors.Is(err, ErrNoPermit) {
		t.Fatalf("err = %v", err)
	}
}

type fakeInfo struct {
	mode fs.FileMode
}

func (f fakeInfo) Name() string       { return "x" }
func (f fakeInfo) Size() int64        { return 1 }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return nil }

func TestCheckBinary(t *testing.T) {
	e := NewExec(nil)
	e.statFn = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	if err := e.checkBinary("/usr/sbin/zpool"); !errors.Is(err, ErrProgramMissing) {
		t.Errorf("fehlend: %v", err)
	}
	for _, m := range []fs.FileMode{0o777, 0o775, 0o757, fs.ModeDir | 0o755, fs.ModeSymlink | 0o755} {
		e.statFn = func(string) (os.FileInfo, error) { return fakeInfo{m}, nil }
		if err := e.checkBinary("/x"); !errors.Is(err, ErrUnsafeProgram) {
			t.Errorf("Modus %v: %v", m, err)
		}
	}
	e.statFn = func(string) (os.FileInfo, error) { return fakeInfo{0o755}, nil }
	if err := e.checkBinary("/x"); err != nil {
		t.Errorf("0755: %v", err)
	}
}

func TestExecZFSUnavailableWithoutDevice(t *testing.T) {
	e := NewExec(nil)
	e.statFn = func(p string) (os.FileInfo, error) {
		if p == zfsDevice {
			return nil, os.ErrNotExist
		}
		return fakeInfo{0o755}, nil
	}
	for _, c := range []Cmd{ZpoolStatusJSON(), ZfsListAll()} {
		if _, err := e.Run(context.Background(), c); !errors.Is(err, ErrZFSUnavailable) {
			t.Errorf("%s: err = %v", c, err)
		}
	}
	// Fehlen die Werkzeuge selbst, bleibt es bei „nicht installiert“.
	e.statFn = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	if _, err := e.Run(context.Background(), ZpoolStatusJSON()); !errors.Is(err, ErrProgramMissing) {
		t.Errorf("ohne zpool: err = %v", err)
	}
}

func TestCapBuffer(t *testing.T) {
	b := &capBuffer{limit: 5}
	n, err := b.Write([]byte("abc"))
	if n != 3 || err != nil || b.over {
		t.Fatal("erster Schreibvorgang")
	}
	n, _ = b.Write([]byte("defg"))
	if n != 4 || b.buf.String() != "abcde" || !b.over {
		t.Fatalf("Überlauf: %q over=%v", b.buf.String(), b.over)
	}
	n, _ = b.Write([]byte("h"))
	if n != 1 || b.buf.String() != "abcde" {
		t.Fatal("nach Überlauf")
	}
}

// Führt einen echten, rein lesenden Befehl aus (findmnt gibt es überall).
func TestExecRealReadOnlyCommand(t *testing.T) {
	if _, err := os.Stat(programs[Findmnt]); err != nil {
		t.Skip("findmnt fehlt")
	}
	res, err := NewExec(nil).Run(context.Background(), FindmntJSON())
	if err != nil {
		t.Fatalf("findmnt: %v", err)
	}
	var v struct {
		Filesystems []struct {
			Target string `json:"target"`
		} `json:"filesystems"`
	}
	if err := json.Unmarshal(res.Stdout, &v); err != nil || len(v.Filesystems) == 0 {
		t.Fatalf("findmnt-JSON: %v (%d Einträge)", err, len(v.Filesystems))
	}
}
