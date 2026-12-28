package system

import (
	"bufio"
	"context"
	"strings"
	"testing"
	"time"

	"oraos/internal/disks"
	"oraos/internal/plans"
	"oraos/internal/sysexec"
)

func TestEnergySchedule(t *testing.T) {
	s, fs, a, _ := newService(t)
	ctx := t.Context()
	e := &Energy{S: s}
	in := EnergyInput{Action: "schedule", Time: "21:35"}
	if status(e.Change(ctx, a, in)) != 400 {
		t.Fatal("ohne Bestätigung")
	}
	in.Confirm = true
	if status(e.Change(ctx, plans.Actor{}, in)) != 403 {
		t.Fatal("ohne Rechte")
	}
	if err := e.Change(ctx, a, in); err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation(s.Timezone(ctx))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 21, 35, 0, 0, zone)
	e.Busy = func(context.Context) string { return "Sicherung" }
	if status(e.step(ctx, at)) != 409 {
		t.Fatal("Sicherung nicht berücksichtigt")
	}
	e.Busy = nil
	calls := 0
	s.BeforePower = func(context.Context) error { calls++; return nil }
	for _, now := range []time.Time{at.Add(time.Second), at.AddDate(0, 0, 1), at.AddDate(0, 0, 1).Add(time.Second)} {
		if err := e.step(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("%d statt einer Anforderung", calls)
	}
	for deadline := time.Now().Add(time.Second); fs.Power() != "poweroff"; {
		if time.Now().After(deadline) {
			t.Fatal("kein Ausschalten")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestEnergyHardware(t *testing.T) {
	s, _, a, _ := newService(t)
	s.Dev = true
	d := &disks.Disk{Role: disks.RoleAvailable, ByID: "/dev/disk/by-id/ata-X", Serial: "X", Rotational: true, Transport: "sata"}
	inv := &disks.Inventory{Disks: []*disks.Disk{d}}
	locked := false
	e := Energy{S: s, LockDisk: func(id string, run func() error) error {
		if id != d.ByID {
			t.Fatal("falsche Platte")
		}
		locked = true
		defer func() { locked = false }()
		return run()
	}, Identify: func(context.Context) (*disks.Inventory, error) {
		if !locked {
			t.Fatal("keine Sperre")
		}
		return inv, nil
	}}
	in := EnergyInput{Action: "standby", ID: d.ByID, Minutes: 30, Confirm: true}
	if err := e.Change(t.Context(), a, in); err != nil {
		t.Fatal(err)
	}
	d.Role = disks.RoleSystem
	if status(e.Change(t.Context(), a, in)) != 409 {
		t.Fatal("Systemplatte")
	}
	d.Role = disks.RoleAvailable
	d.Rotational = false
	if status(e.Change(t.Context(), a, in)) != 409 {
		t.Fatal("SSD")
	}
	d.Rotational = true
	inv.FailClosed = true
	e.restore(t.Context())
	if !e.failed[d.ByID] {
		t.Fatal("unsichere Erkennung beim Start")
	}
	if _, err := sysexec.Standby("/dev/sdb", 30); err == nil {
		t.Fatal("Kernelname")
	}
	if _, err := sysexec.WakeOnLAN("-h", true); err == nil {
		t.Fatal("Option")
	}
	c, err := sysexec.Standby(d.ByID, 30)
	if err != nil || c.Class() != sysexec.Change || c.Args()[1] != "241" {
		t.Fatal(c, err)
	}
}
func TestNUT(t *testing.T) {
	const reply = "VAR home ups.status \"OB LB\"\nVAR home battery.charge \"14\"\n"
	var out strings.Builder
	state, pct := nutValues(bufio.NewReader(strings.NewReader(reply)), &out, "home")
	if !isLow(state) || pct == nil || *pct != 14 || out.String() != "GET VAR home ups.status\nGET VAR home battery.charge\n" {
		t.Fatal(state, pct, out.String())
	}
	if isLow("OL LB") || isLow("OB") || !isLow("FSD") || upsName.MatchString("home\nSET") {
		t.Fatal("USV-Zustand")
	}
	if status, _ := nutValues(bufio.NewReader(strings.NewReader(reply)), &out, "wrong"); status != "" {
		t.Fatal(status)
	}
}

type upsNotifications []string

func (n *upsNotifications) Notify(_ context.Context, level, _, _, _ string) { *n = append(*n, level) }

func TestUPSMonitor(t *testing.T) {
	var messages upsNotifications
	e := Energy{Notify: &messages}
	for _, status := range []string{"OL", "OB", "OL", "OB", "OB", "OB", "OB LB", "OB LB", "", "", ""} {
		if e.observeUPS(t.Context(), status, false) {
			t.Fatal("Abschaltung trotz reiner Überwachung")
		}
	}
	if strings.Join(messages, ",") != "warning,critical,warning" {
		t.Fatal(messages)
	}
	for i, status := range []string{"OB LB", "", "OB LB", "OB LB", "OB LB", "OB LB", "FSD", "FSD", "OL", "OL", "OB"} {
		if stop := e.observeUPS(t.Context(), status, true); stop != (i == 3 || i == 7) {
			t.Fatalf("Messung %d: abschalten=%t", i, stop)
		}
	}
}

func TestSleepPlanWindow(t *testing.T) {
	at := func(day, clock string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", day+" "+clock)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	const sat, sun, mon = "2026-02-28", "2026-03-01", "2026-03-02"
	for _, c := range []struct {
		days     []int
		from, to string
		now      time.Time
		want     bool
	}{
		{[]int{0}, "08:00", "12:00", at(sun, "08:00"), true},
		{[]int{0}, "08:00", "12:00", at(sun, "12:00"), false},
		{[]int{0}, "08:00", "12:00", at(mon, "09:00"), false},
		{[]int{0}, "22:00", "06:00", at(sun, "23:59"), true},
		{[]int{0}, "22:00", "06:00", at(mon, "05:59"), true},
		{[]int{0}, "22:00", "06:00", at(mon, "06:00"), false},
		{[]int{0}, "22:00", "06:00", at(sun, "05:00"), false},
		{[]int{6}, "22:00", "06:00", at(sun, "05:00"), true},
		{[]int{6}, "10:00", "10:00", at(sun, "09:59"), true},
		{[]int{6}, "10:00", "10:00", at(sun, "10:00"), false},
		{[]int{6}, "10:00", "10:00", at(sat, "09:59"), false},
	} {
		p := SleepPlan{Days: c.days, From: c.from, To: c.to, Enabled: true}
		if p.active(c.now) != c.want {
			t.Errorf("%v %s–%s um %s: erwartet %v", c.days, c.from, c.to, c.now, c.want)
		}
		if p.Enabled = false; p.active(c.now) {
			t.Error("ausgeschalteter Plan läuft")
		}
	}
	all := []int{0, 1, 2, 3, 4, 5, 6}
	plan := func(from, to string, minutes int) SleepPlan {
		return SleepPlan{Days: all, From: from, To: to, Minutes: minutes, Disks: []string{"a"}, Enabled: true}
	}
	c := powerConfig{Sleep: map[string]int{"a": 30}, Plans: []SleepPlan{plan("00:00", "12:00", 60), plan("06:00", "12:00", 10), plan("08:00", "09:00", 0)}}
	for clock, want := range map[string]int{"05:00": 60, "07:00": 10, "08:30": 0, "11:00": 10, "13:00": 30} {
		if m, covered := c.sleepFor("a", at(sun, clock)); m != want || !covered {
			t.Errorf("%s: %d, erwartet %d", clock, m, want)
		}
	}
	if m, covered := c.sleepFor("b", at(sun, "07:00")); m != 0 || covered {
		t.Error("fremde Platte betroffen")
	}
}

// planRun beantwortet nur, was der Ruhezustand braucht, und merkt sich hdparm.
type planRun struct {
	asleep, silent, broken bool
	set                    []string
	other                  []string
}

func (r *planRun) Run(_ context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	switch c.Program() {
	case sysexec.Smartctl:
		out := `{"json_format_version":[1,0],"smartctl":{"exit_status":0},"smart_support":{"available":true,"enabled":true},"smart_status":{"passed":true}}`
		if r.asleep {
			out = `{"json_format_version":[1,0],"smartctl":{"exit_status":2,"messages":[{"string":"Device is in STANDBY mode, exit(2)","severity":"information"}]}}`
		}
		if r.silent {
			out = ``
		}
		return sysexec.Result{Stdout: []byte(out)}, nil
	case sysexec.Hdparm:
		if r.broken {
			return sysexec.Result{ExitCode: 5}, &sysexec.ExitError{Code: 5}
		}
		r.set = append(r.set, c.Args()[1])
		return sysexec.Result{}, nil
	}
	if c.Program() != sysexec.Timedatectl { // Zeitzone lesen
		r.other = append(r.other, string(c.Program()))
	}
	return sysexec.Result{}, nil
}

func TestSleepPlans(t *testing.T) {
	s, _, a, _ := newService(t)
	s.Dev = false
	run := &planRun{}
	s.Run = run
	ctx := t.Context()
	d := &disks.Disk{Role: disks.RoleAvailable, ByID: "/dev/disk/by-id/ata-X", Serial: "X", Rotational: true, Transport: "sata"}
	ssd := &disks.Disk{Role: disks.RoleAvailable, ByID: "/dev/disk/by-id/ata-SSD", Serial: "S", Transport: "sata"}
	inv := &disks.Inventory{Disks: []*disks.Disk{d, ssd}}
	e := &Energy{S: s, LockDisk: func(_ string, f func() error) error { return f() },
		Identify: func(context.Context) (*disks.Inventory, error) { return inv, nil }}
	change := func(in EnergyInput, want int) {
		t.Helper()
		in.Confirm = true
		if err := e.Change(ctx, a, in); want == 0 && err != nil || want != 0 && status(err) != want {
			t.Fatalf("%s %+v: %v, erwartet %d", in.Action, in.Plan, err, want)
		}
	}
	good := SleepPlan{Name: " Nachts ", Days: []int{3, 1, 3, 0, 2, 4, 5, 6}, From: "22:00", To: "06:00", Minutes: 10, Disks: []string{d.ByID}, Enabled: true}
	for name, edit := range map[string]func(*SleepPlan){
		"Name": func(p *SleepPlan) { p.Name = " " }, "Steuerzeichen": func(p *SleepPlan) { p.Name = "a\nb" },
		"keine Tage": func(p *SleepPlan) { p.Days = nil }, "Tag 7": func(p *SleepPlan) { p.Days = []int{7} },
		"Uhrzeit": func(p *SleepPlan) { p.From = "24:00" }, "Minuten": func(p *SleepPlan) { p.Minutes = 15 },
		"keine Platte": func(p *SleepPlan) { p.Disks = nil },
	} {
		p := good
		edit(&p)
		t.Log(name)
		change(EnergyInput{Action: "plan", Plan: &p}, 400)
	}
	p := good
	p.Disks = []string{ssd.ByID}
	change(EnergyInput{Action: "plan", Plan: &p}, 409)
	p = good
	p.ID = "gibtsnicht"
	change(EnergyInput{Action: "plan", Plan: &p}, 404)
	change(EnergyInput{Action: "plan"}, 400)
	change(EnergyInput{Action: "plan-delete", ID: "gibtsnicht"}, 404)
	if err := e.Change(ctx, a, EnergyInput{Action: "plan", Plan: &good}); status(err) != 400 {
		t.Fatalf("ohne Bestätigung: %v", err)
	}

	change(EnergyInput{Action: "standby", ID: d.ByID, Minutes: 30}, 0)
	change(EnergyInput{Action: "plan", Plan: &good}, 0)
	v, err := e.load(ctx)
	if err != nil || len(v.Plans) != 1 || v.Plans[0].Name != "Nachts" || len(v.Plans[0].Days) != 7 || v.Plans[0].ID == "" {
		t.Fatalf("%+v, %v", v.Plans, err)
	}
	loc, err := time.LoadLocation(s.Timezone(ctx))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, loc)
	expect := func(clock int, want string) {
		t.Helper()
		now = time.Date(2026, 3, now.Day()+1, clock, 0, 0, 0, loc)
		for i := range 3 {
			if err := e.runPlans(ctx, now.Add(time.Duration(i)*15*time.Second)); err != nil {
				t.Fatal(err)
			}
		}
		if got := strings.Join(run.set, " "); got != want {
			t.Fatalf("%d Uhr: hdparm %q, erwartet %q", clock, got, want)
		}
	}
	seq := uint64(1)
	e.diskSeq = func(string) uint64 { return seq }
	run.set = nil
	expect(12, "241")     // Grundeinstellung 30 Minuten, einmal
	expect(23, "241 120") // Fenster: 10 Minuten
	expect(23, "241 120") // unverändert: kein weiterer Befehl

	// Unbemerkt getrennt und mit derselben ID im selben Fenster wieder da.
	seq++
	expect(23, "241 120 120")
	run.set = nil

	// Eine Änderung von Hand im Fenster: Der Plan setzt danach seinen Wert neu.
	change(EnergyInput{Action: "standby", ID: d.ByID, Minutes: 60}, 0)
	expect(23, "242 120")

	// Schläft die Platte, bleibt sie unberührt, auch über das Fenster hinaus.
	run.set, run.asleep = nil, true
	expect(12, "")
	run.asleep, run.silent = false, true
	now = now.Add(time.Hour)
	if err := e.runPlans(ctx, now); err == nil || len(run.set) != 0 || !e.failed[d.ByID] {
		t.Fatalf("unklarer Zustand: %v, %v", err, run.set)
	}
	run.silent = false
	expect(12, "242")
	if e.failed[d.ByID] {
		t.Fatal("Fehler nicht gelöscht")
	}

	// Fehler: später erneut, nicht in jedem Takt.
	run.set, run.broken = nil, true
	now = time.Date(2026, 3, now.Day()+1, 23, 0, 0, 0, loc)
	if err := e.runPlans(ctx, now); err == nil {
		t.Fatal("Fehler verschluckt")
	}
	run.broken = false
	if err := e.runPlans(ctx, now.Add(time.Minute)); err != nil || len(run.set) != 0 {
		t.Fatalf("sofort wiederholt: %v %v", err, run.set)
	}
	if err := e.runPlans(ctx, now.Add(11*time.Minute)); err != nil || len(run.set) != 1 {
		t.Fatalf("nicht wiederholt: %v %v", err, run.set)
	}

	// Beim Start überlässt restore die Platte dem Zeitplan.
	run.set = nil
	e.restore(ctx)
	if len(run.set) != 0 {
		t.Fatalf("restore: %v", run.set)
	}
	// Gelöscht: Die Grundeinstellung kehrt zurück, danach ist Ruhe.
	change(EnergyInput{Action: "plan-delete", ID: v.Plans[0].ID}, 0)
	expect(23, "242")
	expect(23, "242")
	if len(e.applied) != 0 {
		t.Fatalf("noch vorgemerkt: %v", e.applied)
	}
	if len(run.other) != 0 {
		t.Fatalf("andere Befehle: %v", run.other)
	}
}
