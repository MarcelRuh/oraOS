package apps

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"oraos/internal/fakesys"
	"oraos/internal/plans"
	"oraos/internal/sysexec"
)

type dockerEnv struct {
	*env
	t *testing.T
}

func newDockerEnv(t *testing.T) *dockerEnv {
	t.Helper()
	e := &dockerEnv{newEnv(t), t}
	e.mustDone(t)(e.s.Install(context.Background(), admin, InstallInput{CatalogID: "nextcloud", Pool: "tank", Settings: settingsFor["nextcloud"]}))
	return e
}

func (e *dockerEnv) object(kind, name string) (DockerObject, string, bool) {
	e.t.Helper()
	v, err := e.s.Docker(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	id := name
	switch kind {
	case sysexec.DockerContainer, sysexec.DockerNetwork:
		id = fakesys.DockerID(name)
	case sysexec.DockerImage:
		id = fakesys.ImageID(name)
	}
	o, state, _, ok := v.find(kind, id)
	return o, state, ok
}

// do führt eine Aktion aus, beim Entfernen mit Vorschau und Bestätigung.
func (e *dockerEnv) do(kind, name, action string) error {
	e.t.Helper()
	o, _, ok := e.object(kind, name)
	if !ok {
		e.t.Fatalf("%s %s fehlt", kind, name)
	}
	r := DockerRequest{Kind: kind, ID: o.ID, Action: action}
	if action == "remove" {
		p, err := e.s.PreviewDocker(context.Background(), admin, r)
		if err != nil {
			return err
		}
		r.Token, r.Confirm = p.Token, p.Confirm
	}
	return e.s.DockerAction(context.Background(), admin, r)
}

func (e *dockerEnv) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func TestDockerOverview(t *testing.T) {
	e := newDockerEnv(t)
	for _, tc := range []struct {
		kind, name, app string
		actions, usedBy []string
	}{
		{sysexec.DockerContainer, "oraos-nextcloud-app-1", "nextcloud", []string{"restart"}, nil},
		{sysexec.DockerContainer, "test-webserver", "", []string{"start", "remove"}, nil},
		{sysexec.DockerImage, "nginx:1.27", "", nil, []string{"test-webserver"}},
		{sysexec.DockerImage, "alpine:3.20", "", []string{"remove"}, nil},
		{sysexec.DockerVolume, "webserver-daten", "", nil, []string{"test-webserver"}},
		{sysexec.DockerVolume, "alte-daten", "", []string{"remove"}, nil},
		{sysexec.DockerNetwork, "bridge", "", nil, []string{"test-webserver"}},
		{sysexec.DockerNetwork, "host", "", nil, nil},
		{sysexec.DockerNetwork, "altes-netz", "", []string{"remove"}, nil},
		{sysexec.DockerNetwork, "oraos-nextcloud_default", "nextcloud", nil, []string{"oraos-nextcloud-app-1"}},
	} {
		o, _, ok := e.object(tc.kind, tc.name)
		if !ok || o.Name != tc.name || o.App != tc.app || !slices.Equal(o.Actions, tc.actions) || !slices.Equal(o.UsedBy, tc.usedBy) {
			t.Errorf("%s %s: %+v", tc.kind, tc.name, o)
		}
		if !slices.Contains(o.Actions, "remove") && o.Hint == "" {
			t.Errorf("%s %s: kein Hinweis, warum es bleibt", tc.kind, tc.name)
		}
	}
	// Leere Listen kommen als [], nicht als null.
	v, _ := e.s.Docker(context.Background())
	if b, _ := json.Marshal(v); strings.Contains(string(b), ":null") {
		t.Fatalf("null in %s", b)
	}
}

func TestDockerContainerActions(t *testing.T) {
	e := newDockerEnv(t)
	const kind, name = sysexec.DockerContainer, "test-webserver"
	want := func(state string) {
		t.Helper()
		if _, got, _ := e.object(kind, name); got != state {
			t.Fatalf("Zustand = %s, erwartet %s", got, state)
		}
	}
	e.must(e.do(kind, name, "start"))
	want("running")
	e.must(e.do(kind, name, "restart"))
	if err := e.do(kind, name, "remove"); status(err) != 409 {
		t.Fatalf("laufender Container: %v", err)
	}
	e.must(e.do(kind, name, "stop"))
	want("exited")
	e.must(e.do(kind, name, "remove"))
	if _, _, ok := e.object(kind, name); ok {
		t.Fatal("Container ist noch da")
	}
	// Erst jetzt sind Image und Volume frei.
	e.must(e.do(sysexec.DockerImage, "nginx:1.27", "remove"))
	e.must(e.do(sysexec.DockerVolume, "webserver-daten", "remove"))
	e.must(e.do(sysexec.DockerNetwork, "altes-netz", "remove"))
	if _, _, ok := e.object(sysexec.DockerVolume, "alte-daten"); !ok {
		t.Fatal("fremdes Volume mit entfernt")
	}
}

func TestDockerLeavesAppsAlone(t *testing.T) {
	e := newDockerEnv(t)
	const c = "oraos-nextcloud-app-1"
	for _, x := range [][3]string{
		{sysexec.DockerContainer, c, "stop"}, {sysexec.DockerContainer, c, "start"}, {sysexec.DockerContainer, c, "remove"},
		{sysexec.DockerNetwork, "oraos-nextcloud_default", "remove"}, {sysexec.DockerNetwork, "bridge", "remove"},
		{sysexec.DockerVolume, "webserver-daten", "remove"}, {sysexec.DockerImage, "nginx:1.27", "remove"},
		{sysexec.DockerImage, "alpine:3.20", "start"}, {sysexec.DockerVolume, "alte-daten", "prune"},
	} {
		if err := e.do(x[0], x[1], x[2]); status(err) != 409 && status(err) != 400 {
			t.Errorf("%v: %v", x, err)
		}
	}
	e.must(e.do(sysexec.DockerContainer, c, "restart"))
	if e.s.isBusy("nextcloud") {
		t.Fatal("App bleibt gesperrt")
	}
	e.must(e.s.acquire("nextcloud", "backup"))
	defer e.s.release("nextcloud")
	if err := e.do(sysexec.DockerContainer, c, "restart"); status(err) != 409 {
		t.Fatalf("Neustart während der Sicherung: %v", err)
	}
	if err := e.do(sysexec.DockerImage, "alpine:3.20", "remove"); status(err) != 409 {
		t.Fatalf("Entfernen während einer App-Änderung: %v", err)
	}
}

func TestDockerConfirm(t *testing.T) {
	e := newDockerEnv(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	e.s.Now = func() time.Time { return now }
	vol := DockerRequest{Kind: sysexec.DockerVolume, ID: "alte-daten", Action: "remove"}
	preview := func() DockerRequest {
		t.Helper()
		p, err := e.s.PreviewDocker(ctx, admin, vol)
		if err != nil {
			t.Fatal(err)
		}
		if p.Confirm != "alte-daten" || !strings.Contains(p.Message, "endgültig") {
			t.Fatalf("Vorschau = %+v", p)
		}
		r := vol
		r.Token, r.Confirm = p.Token, p.Confirm
		return r
	}
	other := admin
	other.SessionID = admin.SessionID + 1
	for name, step := range map[string]func() (plans.Actor, DockerRequest){
		"ohne Vorschau":  func() (plans.Actor, DockerRequest) { r := vol; r.Confirm = vol.ID; return admin, r },
		"falscher Name":  func() (plans.Actor, DockerRequest) { r := preview(); r.Confirm = "alte"; return admin, r },
		"andere Sitzung": func() (plans.Actor, DockerRequest) { return other, preview() },
		"abgelaufen": func() (plans.Actor, DockerRequest) {
			r := preview()
			now = now.Add(dockerPreviewTime)
			return admin, r
		},
		"anderes Objekt": func() (plans.Actor, DockerRequest) {
			r := preview()
			r.Kind, r.ID = sysexec.DockerNetwork, fakesys.DockerID("altes-netz")
			return admin, r
		},
	} {
		a, r := step()
		if err := e.s.DockerAction(ctx, a, r); status(err) != 409 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, ok := e.object(vol.Kind, vol.ID); !ok {
		t.Fatal("Volume ohne gültige Bestätigung gelöscht")
	}
	for _, r := range []DockerRequest{vol, {Kind: sysexec.DockerContainer, ID: fakesys.DockerID("test-webserver"), Action: "start"}} {
		if err := e.s.DockerAction(ctx, user, r); status(err) != 403 {
			t.Errorf("Benutzer: %v", err)
		}
	}
	if _, err := e.s.PreviewDocker(ctx, user, vol); status(err) != 403 {
		t.Errorf("Vorschau als Benutzer: %v", err)
	}
	r := preview()
	e.must(e.s.DockerAction(ctx, admin, r))
	if err := e.s.DockerAction(ctx, admin, r); status(err) != 404 {
		t.Errorf("zweimal: %v", err)
	}
}

// Fest benannte und fremde Volumes einer eigenen Compose-Datei gehören der
// App, auch wenn gerade kein Container existiert.
func TestDockerOwnsNamedVolumes(t *testing.T) {
	e := newDockerEnv(t)
	writeCompose(t, e.env, "nextcloud", "services: {}\nvolumes:\n  a: {name: alte-daten}\n  webserver-daten: {external: true}\n  leer:\nnetworks:\n  n: {name: altes-netz}\n")
	for _, x := range [][2]string{{sysexec.DockerVolume, "alte-daten"}, {sysexec.DockerVolume, "webserver-daten"}, {sysexec.DockerNetwork, "altes-netz"}} {
		if o, _, _ := e.object(x[0], x[1]); o.App != "nextcloud" || len(o.Actions) != 0 {
			t.Errorf("%v: %+v", x, o)
		}
	}
}

// imageRunner meldet zwei Images: eins mit zwei Namen, eins ohne.
type imageRunner struct {
	inner   sysexec.Runner
	removed []string
}

func (r *imageRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	a := c.Args()
	if len(a) > 1 && a[0] == "image" && a[1] == "ls" {
		two, none := fakesys.ImageID("zwei"), fakesys.ImageID("ohne")
		return sysexec.Result{Stdout: []byte(`{"id":"` + two + `","repository":"app","tag":"2","size":"1MB","created":"2026-12-05 18:55:23 +0000 UTC"}
{"id":"` + two + `","repository":"app","tag":"1","size":"1MB","created":""}
{"id":"` + none + `","repository":"<none>","tag":"<none>","size":"1MB","created":""}
`)}, nil
	}
	if len(a) > 1 && a[0] == "image" && a[1] == "rm" {
		if err := sysexec.Authorize(ctx, c); err != nil {
			return sysexec.Result{}, err
		}
		r.removed = append(r.removed, a[2])
		return sysexec.Result{}, nil
	}
	return r.inner.Run(ctx, c)
}

func TestDockerImageNames(t *testing.T) {
	e := newDockerEnv(t)
	r := &imageRunner{inner: e.run}
	e.s.Run = r
	v, err := e.s.Docker(context.Background())
	if err != nil || len(v.Images) != 2 {
		t.Fatalf("%+v, %v", v.Images, err)
	}
	if v.Images[1].Created != 1796496923 || !slices.Equal(v.Images[1].Tags, []string{"app:1", "app:2"}) {
		t.Fatalf("Image = %+v", v.Images[1])
	}
	e.must(e.do(sysexec.DockerImage, "zwei", "remove"))
	e.must(e.do(sysexec.DockerImage, "ohne", "remove"))
	if !slices.Equal(r.removed, []string{"app:1", "app:2", fakesys.ImageID("ohne")}) {
		t.Fatalf("entfernt = %v", r.removed)
	}
}

type logRunner struct{ sysexec.Runner }

func (logRunner) Run(context.Context, sysexec.Cmd) (sysexec.Result, error) {
	return sysexec.Result{Stdout: []byte("2026-10-01T12:00:01Z zwei\n2026-10-01T12:00:03Z vier\n"),
		Stderr: []byte("2026-10-01T12:00:00Z eins\r\n2026-10-01T12:00:02Z drei\n")}, nil
}

func TestDockerLogs(t *testing.T) {
	e := newDockerEnv(t)
	ctx := context.Background()
	id := fakesys.DockerID("test-webserver")
	for name, r := range map[string]struct {
		id    string
		lines int
	}{"Name statt ID": {"test-webserver", 10}, "Schalter": {"--details", 10}, "zu viele": {id, sysexec.MaxContainerLogLines + 1}, "keine": {id, 0}} {
		if _, err := e.s.DockerLogs(ctx, r.id, r.lines); status(err) != 400 {
			t.Errorf("%s: %v", name, err)
		}
	}
	e.s.Run = logRunner{}
	got, err := e.s.DockerLogs(ctx, id, 3)
	if err != nil || len(got) != 3 || !strings.HasSuffix(got[0], "zwei") || !strings.HasSuffix(got[1], "drei") {
		t.Fatalf("%q, %v", got, err)
	}
}

func writeCompose(t *testing.T, e *env, id, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.s.Dir, id, "compose.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
