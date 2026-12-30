package single

import (
	"context"
	"errors"
	"oraos/internal/sysexec"
	"os"
	"testing"
)

func testConfig() Config {
	return Config{Name: "SSD 1 TB", ByID: "/dev/disk/by-id/ata-MOCK_SSD_123456", UUID: "8a9bae1a-c08a-4fee-99b1-e48000c3d6c6", State: "ready"}
}

func TestSingleState(t *testing.T) {
	m := &Manager{Dir: t.TempDir()}
	ctx := context.Background()
	if err := m.Boot(ctx, nil); err != nil {
		t.Fatal(err)
	}
	c := testConfig()
	if err := m.save(c); err != nil {
		t.Fatal(err)
	}
	if err := m.Available(); err == nil {
		t.Fatal("second drive allowed")
	}
	for _, in := range [][2]string{{c.ByID, "wrong"}, {"other", c.Name}, {c.ByID, c.Name}} {
		if err := m.Schedule(in[0], in[1], func() error { t.Fatal("offline migration"); return nil }); err == nil {
			t.Fatal("accepted unverified target")
		}
	}
	v, err := m.Status()
	if err != nil || len(v.Disks) != 1 || v.Disks[0].Online || v.Disks[0].State != "ready" || v.System.Total == 0 {
		t.Fatal(v, err)
	}
	c.State = "pending"
	if c.Valid() {
		t.Fatal("missing boot ID")
	}
	c.Boot = "../../other"
	if c.Valid() {
		t.Fatal("invalid boot ID")
	}
	c.Boot, err = bootID()
	if err != nil {
		t.Fatal(err)
	}
	if err = m.save(c); err != nil {
		t.Fatal(err)
	}
	if err = m.Boot(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := m.read(); err != nil || got != c {
		t.Fatal("migrated in same boot", err)
	}
	if err = m.fail(c, "interrupted"); err != nil {
		t.Fatal(err)
	}
	if got, err := m.read(); err != nil || got.State != "failed" || got.Boot != "" || got.Error == "" {
		t.Fatal(got, err)
	}
	if err = os.WriteFile(m.path(), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = m.Boot(ctx, nil); err == nil {
		t.Fatal("corrupt config treated as absent")
	}
}

func TestSingleMounts(t *testing.T) {
	bind := "1 2 3:4 / /DATA rw - ext4 /dev/test rw"
	if checkMounts(system, bind, true) != nil || checkMounts(system, bind+"\n1 2 3:4 / /DATA/nested rw - ext4 /dev/test rw", true) == nil {
		t.Fatal("expected only the active root bind")
	}
	for _, p := range []string{"/DATA", "/DATA/a", "/DATA/b/c", "/DATA/b\\040c"} {
		if checkMounts(system, "1 2 3:4 / "+p+" rw - ext4 /dev/test rw", false) == nil {
			t.Fatal(p)
		}
	}
	if err := checkMounts(system, "1 2 3:4 / /DATA2 rw - ext4 /dev/test rw", false); err != nil {
		t.Fatal(err)
	}
}

type copier struct {
	n, fail int
	back    bool
	delta   string
}

func (r *copier) Run(_ context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	r.n++
	command := sysexec.CopySystemData
	if r.back {
		command = sysexec.ReturnSystemData
	}
	if !c.Equal(command(r.n == 2)) || r.n == r.fail {
		return sysexec.Result{}, errors.New("copy failed")
	}
	if r.n == 2 {
		return sysexec.Result{Stdout: []byte(r.delta)}, nil
	}
	return sysexec.Result{}, nil
}

func TestSingleCopyAndVerify(t *testing.T) {
	for _, r := range []copier{{}, {fail: 1}, {fail: 2}, {delta: ">fc........ changed"}, {delta: "*deleting extra"}} {
		err := copyAndVerify(context.Background(), &r, sysexec.CopySystemData)
		if (err == nil) != (r.fail == 0 && r.delta == "") || r.n != 2 && r.fail != 1 {
			t.Fatal(r, err)
		}
	}
}
