package single

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"oraos/internal/sysexec"
)

func TestReturnStatusAndGuards(t *testing.T) {
	m := &Manager{Dir: t.TempDir()}
	c := testConfig()
	c.ReturnBoot = c.UUID
	for _, state := range []string{"ready", "failed", "pending"} {
		c.State = state
		if c.Valid() {
			t.Fatal("unexpected return from", state)
		}
	}
	c.State = "active"
	if err := m.save(c); err != nil {
		t.Fatal(err)
	}
	v, err := m.Status()
	if err != nil || v.Disks[0].State != "active" || !v.Disks[0].ReturnPending || v.Disks[0].Returned {
		t.Fatal(v, err)
	}
	c.Returned = true
	if c.Valid() {
		t.Fatal("returned and active")
	}
	c.Returned = false
	c.ReturnBoot = "../bad"
	if c.Valid() {
		t.Fatal("invalid boot id")
	}
	c.ReturnBoot = ""
	if err := m.save(c); err != nil {
		t.Fatal(err)
	}
	for _, in := range [][2]string{{c.ByID, "wrong"}, {"other", c.Name}, {c.ByID, c.Name}} {
		if m.ScheduleReturn(in[0], in[1], func() error { t.Fatal("scheduled offline return"); return nil }) == nil {
			t.Fatal("accepted", in)
		}
	}
	if got, err := m.read(); err != nil || got != c {
		t.Fatal(got, err)
	}
}

func TestReturnCommit(t *testing.T) {
	for _, failure := range []error{nil, errors.New("verification failed"), os.ErrPermission} {
		m := &Manager{Dir: t.TempDir()}
		c := testConfig()
		c.State, c.ReturnBoot = "active", c.UUID
		if err := m.save(c); err != nil {
			t.Fatal(err)
		}
		got, err := m.returnToSystem(c, func() error {
			// A power cut even just after the swap must boot from the SSD.
			disk, err := m.read()
			if err != nil || disk.State != "active" || disk.ReturnBoot != "" || disk.Error == "" {
				t.Fatal(disk, err)
			}
			return failure
		})
		if err != nil {
			t.Fatal(err)
		}
		saved, err := m.read()
		if err != nil || saved != got || got.ReturnBoot != "" || got.Returned != (failure == nil) {
			t.Fatal(got, err)
		}
		if failure == nil && (got.State != "ready" || got.Error != "") || failure != nil && (got.State != "active" || got.Error == "") {
			t.Fatal(got)
		}
	}
}

func TestReturnCannotRecordStart(t *testing.T) {
	// No writable state directory. Even creating a temp file would fail.
	m := &Manager{Dir: filepath.Join(t.TempDir(), "blocked")}
	if err := os.WriteFile(m.Dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	c := testConfig()
	c.State, c.ReturnBoot = "active", c.UUID
	got, err := m.returnToSystem(c, func() error {
		t.Fatal("started copying without durable state")
		return nil
	})
	if err != nil || got.State != "active" || got.Returned {
		t.Fatal("original drive must still be mounted", got, err)
	}
}

func TestReturnSpace(t *testing.T) {
	src := t.TempDir()
	f := filepath.Join(src, "file")
	if err := os.WriteFile(f, make([]byte, 8192), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(f, f+"2"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/missing", f+"3"); err != nil {
		t.Fatal(err)
	}
	if err := checkReturnSpace(t.Context(), src, Capacity{Total: 1 << 30, Available: 1}); !errors.Is(err, errReturnSpace) {
		t.Fatal(err)
	}
	if err := checkReturnSpace(t.Context(), src, Capacity{Total: 1 << 30, Available: 1 << 29}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := checkReturnSpace(ctx, src, Capacity{Total: 1 << 30, Available: 1 << 29}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestReturnCopyAndVerify(t *testing.T) {
	for _, r := range []copier{{}, {fail: 1}, {fail: 2}, {delta: "*deleting extra"}, {delta: ">fc........ changed"}} {
		r.back = true
		err := copyAndVerify(t.Context(), &r, sysexec.ReturnSystemData)
		if (err == nil) != (r.fail == 0 && r.delta == "") || r.n != 2 && r.fail != 1 {
			t.Fatal(r, err)
		}
	}
}
