//go:build integration

package lxc

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Nur in der eigens gestarteten Wegwerf-VM. Der Test legt echte Container,
// eine Netzwerkbrücke, Speicher und ein Incus-Projekt an.
func TestGuest(t *testing.T) {
	if os.Getenv("ORAOS_LXC_TEST") != "vm" {
		t.Skip("nur in der Test-VM")
	}
	s := New(sysexec.NewExec(nil), nil, nil, false)
	s.WithPool = (&plans.Service{}).WithLXCPool
	s.dir = "/var/lib/oraos-lxc-test/backups"
	ctx := context.Background()
	a := plans.Actor{UserName: "test", SessionID: 12}
	act := func(q Request) {
		t.Helper()
		t.Log(time.Now().Format(time.TimeOnly), q.Action, q.Name, q.Target)
		if warnings[q.Action] != "" {
			q.Preview = true
			p, err := s.Action(ctx, a, q)
			if err != nil {
				t.Fatal(err)
			}
			q.Preview = false
			q.Confirm = p.Confirm
		}
		if _, err := s.Action(ctx, a, q); err != nil {
			t.Fatal(err)
		}
	}
	template := os.Getenv("TEMPLATE")
	if template == "" {
		template = "alpine"
	}
	name := "test-" + template
	q := Request{Name: name, Action: "create", Cores: 1, Memory: 256, Pool: "local", Network: "nat", Template: template, IP: "10.77.70.43"}

	if br := os.Getenv("BRIDGE"); br != "" {
		q.Network = br
		q.IP = ""
	}
	if os.Getenv("DHCP") == "yes" {
		q.IP = ""
	}
	if lan := os.Getenv("LAN"); lan != "" {
		q.Network = lanPrefix + lan
		q.IP = os.Getenv("LAN_IP")
	}
	if os.Getenv("ZFS") == "yes" {
		q.Pool = "tank"
		q.Disk = 3
	}
	q.Daily = os.Getenv("DAILY") == "yes"
	conflict := func(other Request) {
		t.Helper()
		_, err := s.Action(ctx, a, other)
		var e *svc.Error
		if !errors.As(err, &e) || e.Status != 409 || e.Code != "ip" {
			t.Fatalf("Adresskonflikt für %s übersehen: %v", other.IP, err)
		}
		t.Log("Konflikt erkannt", other.Action, other.IP)
	}
	if taken := os.Getenv("LAN_TAKEN"); taken != "" && strings.HasPrefix(q.Network, lanPrefix) {
		other := q
		other.Name, other.IP = "konflikt", taken
		conflict(other)
	}
	act(q)
	if taken := os.Getenv("LAN_TAKEN"); taken != "" && strings.HasPrefix(q.Network, lanPrefix) {
		edit := q
		edit.Action, edit.IP = "edit", taken
		conflict(edit)
	}
	if q.IP != "" {
		other := q
		other.Name = "konflikt"
		conflict(other)
	}
	run := func(action, target string) { act(Request{Action: action, Name: name, Target: target}) }
	run("start", "")
	if os.Getenv("RESTART") == "yes" {
		run("restart", "")
	}
	for deadline := time.Now().Add(95 * time.Second); ; {
		list, err := s.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, c := range list.Containers {
			if c.Name == name && c.Running && c.Address != "" && (q.IP == "" || q.IP == c.Address) {
				found = true
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Keine IP", list.Containers)
		}
		time.Sleep(3 * time.Second)
	}
	if q.Network == "nat" {
		all, err := s.instances(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range all {
			if x.Name != name {
				continue
			}
			addr := x.view().Address
			expectIPError(t, s.checkUse(ctx, "nat", addr, instance{}), 409, "ip")
			if err := s.checkUse(ctx, "nat", addr, x); err != nil {
				t.Fatal("Eigene Reservierung gesperrt", err)
			}
			t.Log("Private Adresse nur für den Besitzer verfügbar", addr)
		}
	}
	tty, err := s.Console(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	if err = tty.Resize(ctx, []byte(`{"cols":90,"rows":24}`)); err != nil {
		t.Fatal(err)
	}
	tty.SetReadDeadline(time.Now().Add(25 * time.Second))
	// login leert den Eingabepuffer, bevor die Eingabeaufforderung kommt.
	time.Sleep(4 * time.Second)
	if _, err = tty.Write([]byte("id -u; hostname; echo test-$((6*7))\r")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	for !strings.Contains(out.String(), "test-42") {
		b := make([]byte, 4096)
		n, e := tty.Read(b)
		out.Write(b[:n])
		if e != nil || out.Len() > 16000 {
			t.Fatal(out.String(), e)
		}
	}
	t.Log("Terminal im Gast", out.String())
	tty.Close()
	list, err := s.List(ctx)
	if err != nil || len(list.Containers) < 1 {
		t.Fatal(list, err)
	}
	t.Log(list.Containers)
	if q.Daily {
		now := time.Now()
		for range 2 {
			if e := s.scheduled(ctx, now); e != nil {
				t.Fatal(e)
			}
		}
		h, e := s.history()
		if e != nil || len(h) != 1 || !h[0].Auto {
			t.Fatal(h, e)
		}
		t.Log("Tageslauf erzeugte genau eine Sicherung")
		act(Request{Action: "delete-backup", Name: h[0].ID})
	}
	if os.Getenv("LIVE") == "yes" {
		run("backup", "")
		l, e := s.List(ctx)
		if e != nil || len(l.Backups) == 0 {
			t.Fatal(l, e)
		}
		b := l.Backups[0]
		act(Request{Action: "restore", Name: b.ID, Target: "parallel"})
		act(Request{Action: "delete-backup", Name: b.ID})
		act(Request{Action: "start", Name: "parallel"})
		for deadline := time.Now().Add(60 * time.Second); ; {
			arr, e := s.instances(ctx)
			if e != nil {
				t.Fatal(e)
			}
			var src, dst instance
			for _, inst := range arr {
				if inst.Name == name {
					src = inst
				}
				if inst.Name == "parallel" {
					dst = inst
				}
			}
			if dst.view().Address != "" && src.view().Address != "" && src.view().Address != dst.view().Address && src.Config["volatile.uuid"] != dst.Config["volatile.uuid"] && dst.view().IP == "" {
				t.Log("Beide aktiv", src.view().Address, dst.view().Address)
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("Adressen", src.view(), dst.view())
			}
			time.Sleep(time.Second)
		}
		act(Request{Action: "stop", Name: "parallel"})
		act(Request{Action: "delete", Name: "parallel"})
	}
	if os.Getenv("SHORT") == "yes" {
		run("stop", "")
		run("delete", "")
		return
	}
	run("stop", "")
	q.Action = "edit"
	q.Memory = 384
	act(q)
	if q.Network == "nat" && q.IP != "" {
		// Nach dem Stoppen kann der DHCP-Server die zuvor ausgelieferte
		// Adresse weiter für die MAC des Originals reservieren. Für den
		// Rollback-Test eine noch nie ausgelieferte Adresse nehmen.
		q.IP = "10.77.70.77"
		act(q)
	}
	run("snapshot", "erstes")
	run("rollback", "erstes")
	run("clone", "kopie")
	if q.IP != "" {
		var clone instance
		if err := s.get(ctx, scoped("/instances/kopie"), &clone); err != nil {
			t.Fatal(err)
		}
		if c := clone.view(); c.Network != "nat" || c.IP != "" {
			t.Fatalf("Klon mit fremder IP: %+v", c)
		}
		act(Request{Action: "start", Name: "kopie"})
		act(Request{Action: "force", Name: "kopie"})
		old := q
		q.Network, q.IP = "nat", ""
		act(q)
		// Nach einer Neuvergabe darf kein Rollback dieselbe IP zurückholen.
		other := old
		other.Name = "kopie"
		act(other)
		if _, e := s.Action(ctx, a, Request{Action: "rollback", Name: name, Target: "erstes", Preview: true}); e == nil || !strings.Contains(e.Error(), "anderer Container") {
			t.Fatal("Doppelte IP beim Rollback nicht erkannt", e)
		}
		other.Network, other.IP = "nat", ""
		act(other)
		q = old
		act(q)
	}
	run("delete-snapshot", "erstes")
	run("publish", "eigen")
	run("backup", "")
	list, err = s.List(ctx)
	if err != nil || len(list.Backups) == 0 {
		t.Fatal(list, err)
	}
	t.Log(list.Templates)
	b := list.Backups[0]
	run("delete", "")
	act(Request{Action: "restore", Name: b.ID, Target: "wieder"})
	act(Request{Action: "delete-backup", Name: b.ID})
	q.Name = "test-eigen"
	q.Template = "custom-eigen"
	q.Action = "create"
	act(q)
	act(Request{Action: "delete-template", Name: "custom-eigen"})
	for _, n := range []string{"test-eigen", "kopie", "wieder"} {
		act(Request{Action: "delete", Name: n})
	}
}
