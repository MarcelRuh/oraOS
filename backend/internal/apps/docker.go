package apps

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// --- Docker-Verwaltung (0.55) ------------------------------------------------
//
// Zeigt alle Container, Images, Volumes und Netzwerke, auch die ohne App.
// Entfernt wird immer genau ein unbenutztes Objekt nach einer Vorschau –
// niemals mit --force und kein „prune“. Was zu einer installierten App gehört,
// verwaltet weiter die App. Umgebung, Startbefehle und Treiber-Optionen fragt
// oraOS gar nicht erst ab: Dort stehen oft Passwörter.

// DockerObject sind die gemeinsamen Angaben aller Docker-Objekte.
type DockerObject struct {
	// ID ist bei Volumes der Name.
	ID   string `json:"id"`
	Name string `json:"name"`
	// App ist die ID der installierten App, zu der das Objekt gehört.
	App     string   `json:"app"`
	AppName string   `json:"appName"`
	UsedBy  []string `json:"usedBy"`
	// Actions sind die gerade möglichen Aktionen, Hint sagt, warum etwas fehlt.
	Actions []string `json:"actions"`
	Hint    string   `json:"hint"`
}

type DockerContainer struct {
	DockerObject
	Image   string `json:"image"`
	State   string `json:"state"`
	Health  string `json:"health"`
	Project string `json:"project"`
	Ports   string `json:"ports"`
	Created int64  `json:"created"`
}

type DockerImage struct {
	DockerObject
	Tags    []string `json:"tags"`
	Size    string   `json:"size"`
	Created int64    `json:"created"`
}

type DockerVolume struct {
	DockerObject
	Driver  string `json:"driver"`
	Project string `json:"project"`
}

type DockerNetwork struct {
	DockerObject
	Driver   string `json:"driver"`
	Internal bool   `json:"internal"`
	Project  string `json:"project"`
}

// DockerOverview ist alles, was Docker gerade kennt.
type DockerOverview struct {
	Containers []DockerContainer `json:"containers"`
	Images     []DockerImage     `json:"images"`
	Volumes    []DockerVolume    `json:"volumes"`
	Networks   []DockerNetwork   `json:"networks"`
}

// DockerRequest nennt ein Objekt und eine Aktion. Token und Confirm kommen
// beim Entfernen aus der Vorschau.
type DockerRequest struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Action  string `json:"action"`
	Token   string `json:"token"`
	Confirm string `json:"confirm"`
}

// DockerPreview beschreibt, was beim Entfernen passiert. Ist Confirm gesetzt,
// muss dieser Text zur Bestätigung eingetippt werden.
type DockerPreview struct {
	Token   string `json:"token"`
	Message string `json:"message"`
	Confirm string `json:"confirm"`
}

type dockerPreview struct {
	session  int64
	kind, id string
	object   string // Stand bei der Vorschau
	until    time.Time
}

type dockerState struct {
	run      sync.Mutex // eine Änderung zur selben Zeit
	mu       sync.Mutex
	previews map[string]dockerPreview
}

const dockerPreviewTime = 5 * time.Minute

var dockerRemoved = map[string]string{
	sysexec.DockerContainer: "Der Container",
	sysexec.DockerImage:     "Das Image",
	sysexec.DockerVolume:    "Das Volume",
	sysexec.DockerNetwork:   "Das Netzwerk",
}

func dockerList[T any](ctx context.Context, s *Service, kind string) ([]T, error) {
	cmd, err := sysexec.DockerList(kind)
	if err != nil {
		return nil, err
	}
	res, err := s.Run.Run(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return parseLines[T](res.Stdout)
}

// Docker liefert die Übersicht aller Docker-Objekte.
func (s *Service) Docker(ctx context.Context) (DockerOverview, error) {
	if err := s.ready(); err != nil {
		return DockerOverview{}, err
	}
	v, err := s.dockerOverview(ctx)
	if err != nil {
		if e := userErr(err); e != err {
			return DockerOverview{}, e
		}
		return DockerOverview{}, svc.Unavailable("docker_unavailable", "Docker antwortet gerade nicht. Bitte gleich noch einmal versuchen.", err)
	}
	return v, nil
}

type rawContainer struct {
	listedContainer
	Mounts  string `json:"mounts"`
	Ports   string `json:"ports"`
	Created string `json:"created"`
}

func (s *Service) dockerOverview(ctx context.Context) (DockerOverview, error) {
	var out DockerOverview
	installed, err := s.Store.ListApps(ctx)
	if err != nil {
		return out, err
	}
	owners := s.dockerOwners(installed)

	containers, details, err := s.dockerContainers(ctx)
	if err != nil {
		return out, err
	}
	images, err := dockerList[struct{ ID, Repository, Tag, Size, Created string }](ctx, s, sysexec.DockerImage)
	if err != nil {
		return out, err
	}
	volumes, err := dockerList[struct{ Name, Driver, Project string }](ctx, s, sysexec.DockerVolume)
	if err != nil {
		return out, err
	}
	networks, err := dockerList[struct{ ID, Name, Driver, Internal, Project string }](ctx, s, sysexec.DockerNetwork)
	if err != nil {
		return out, err
	}

	usedImage, usedVolume, usedNetwork := map[string][]string{}, map[string][]string{}, map[string][]string{}
	out.Containers = make([]DockerContainer, 0, len(containers))
	for _, c := range containers {
		name := c.name()
		image := details[c.ID].Image
		usedImage[image] = append(usedImage[image], name)
		for _, m := range strings.Split(c.Mounts, ",") {
			usedVolume[m] = append(usedVolume[m], name)
		}
		for _, n := range strings.Split(c.Networks, ",") {
			usedNetwork[n] = append(usedNetwork[n], name)
		}
		v := DockerContainer{DockerObject: DockerObject{ID: c.ID, Name: name, UsedBy: []string{}},
			Image: c.Image, State: c.State, Health: c.health(), Project: c.Project, Ports: c.Ports, Created: dockerTime(c.Created)}
		owners.set(&v.DockerObject, c.Project, "")
		v.Actions, v.Hint = containerActions(v)
		out.Containers = append(out.Containers, v)
	}

	byID := map[string]int{}
	out.Images = make([]DockerImage, 0, len(images))
	for _, i := range images {
		n, ok := byID[i.ID]
		if !ok {
			n = len(out.Images)
			byID[i.ID] = n
			out.Images = append(out.Images, DockerImage{DockerObject: DockerObject{ID: i.ID}, Tags: []string{}, Size: i.Size, Created: dockerTime(i.Created)})
		}
		if i.Repository != "<none>" && i.Tag != "<none>" {
			out.Images[n].Tags = append(out.Images[n].Tags, i.Repository+":"+i.Tag)
		} else if i.Repository != "<none>" && out.Images[n].Name == "" {
			out.Images[n].Name = i.Repository
		}
	}
	for n := range out.Images {
		v := &out.Images[n]
		slices.Sort(v.Tags)
		if len(v.Tags) > 0 {
			v.Name = v.Tags[0]
		}
		v.use(usedImage[v.ID])
	}

	out.Volumes = make([]DockerVolume, 0, len(volumes))
	for _, x := range volumes {
		v := DockerVolume{DockerObject: DockerObject{ID: x.Name, Name: x.Name}, Driver: x.Driver, Project: x.Project}
		owners.set(&v.DockerObject, x.Project, sysexec.DockerVolume)
		v.use(usedVolume[x.Name])
		out.Volumes = append(out.Volumes, v)
	}

	out.Networks = make([]DockerNetwork, 0, len(networks))
	for _, x := range networks {
		v := DockerNetwork{DockerObject: DockerObject{ID: x.ID, Name: x.Name}, Driver: x.Driver, Internal: x.Internal == "true", Project: x.Project}
		owners.set(&v.DockerObject, x.Project, sysexec.DockerNetwork)
		v.use(usedNetwork[x.Name])
		if slices.Contains([]string{"bridge", "host", "none"}, x.Name) {
			v.Actions, v.Hint = []string{}, "Dieses Netzwerk gehört fest zu Docker."
		}
		out.Networks = append(out.Networks, v)
	}

	slices.SortFunc(out.Containers, func(a, b DockerContainer) int { return byName(a.DockerObject, b.DockerObject) })
	slices.SortFunc(out.Images, func(a, b DockerImage) int { return byName(a.DockerObject, b.DockerObject) })
	slices.SortFunc(out.Volumes, func(a, b DockerVolume) int { return byName(a.DockerObject, b.DockerObject) })
	slices.SortFunc(out.Networks, func(a, b DockerNetwork) int { return byName(a.DockerObject, b.DockerObject) })
	return out, nil
}

func byName(a, b DockerObject) int {
	return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
}

// dockerContainers liest alle Container samt Einzelheiten. Verschwindet
// dazwischen einer, lehnt Docker die zweite Abfrage ab – dann noch einmal.
func (s *Service) dockerContainers(ctx context.Context) (list []rawContainer, details map[string]containerDetail, err error) {
	for range 3 {
		if list, err = dockerList[rawContainer](ctx, s, sysexec.DockerContainer); err != nil {
			return nil, nil, err
		}
		ids := make([]string, 0, len(list))
		for i := range list {
			list[i].State = strings.ToLower(list[i].State)
			ids = append(ids, list[i].ID)
		}
		if details, err = s.containerDetails(ctx, ids); err == nil || ctx.Err() != nil {
			break
		}
	}
	return list, details, err
}

func dockerTime(s string) int64 {
	t, err := time.Parse("2006-01-02 15:04:05 -0700 MST", s)
	if err != nil {
		return 0
	}
	return t.Unix()
}

// use trägt ein, wer das Objekt benutzt, und ob es sich entfernen lässt.
func (o *DockerObject) use(by []string) {
	o.UsedBy, o.Actions = []string{}, []string{}
	for _, n := range by {
		if !slices.Contains(o.UsedBy, n) {
			o.UsedBy = append(o.UsedBy, n)
		}
	}
	slices.Sort(o.UsedBy)
	switch {
	case o.App != "":
		o.Hint = "Gehört zur App „" + o.AppName + "“."
	case len(o.UsedBy) > 0:
		o.Hint = "Wird noch von einem Container benutzt."
	default:
		o.Actions = []string{"remove"}
	}
}

func containerActions(c DockerContainer) ([]string, string) {
	if c.App != "" {
		hint := "Gehört zur App „" + c.AppName + "“. Starten, anhalten und entfernen geht bei der App."
		if c.State == "running" {
			return []string{"restart"}, hint
		}
		return []string{}, hint
	}
	switch c.State {
	case "running":
		return []string{"stop", "restart"}, "Zum Entfernen erst anhalten."
	case "paused", "restarting":
		return []string{"stop"}, "Zum Entfernen erst anhalten."
	case "exited", "created":
		return []string{"start", "remove"}, ""
	case "dead":
		return []string{"remove"}, ""
	}
	return []string{}, "Docker arbeitet gerade an diesem Container."
}

// dockerOwners ordnet Compose-Projekte und fest benannte Volumes und
// Netzwerke den installierten Apps zu.
type dockerOwners map[string]store.App

func (s *Service) dockerOwners(all []store.App) dockerOwners {
	out := dockerOwners{}
	for _, a := range all {
		out["project/oraos-"+a.ID] = a
		// Eigene Compose-Dateien dürfen Volumes und Netzwerke frei benennen.
		// Sie gehören der App auch, wenn gerade kein Container existiert.
		raw, err := os.ReadFile(filepath.Join(s.Dir, a.ID, "compose.yaml"))
		if err != nil {
			continue
		}
		type named map[string]*struct {
			Name     string `yaml:"name"`
			External any    `yaml:"external"`
		}
		var doc struct {
			Volumes  named `yaml:"volumes"`
			Networks named `yaml:"networks"`
		}
		if yaml.Unmarshal(raw, &doc) != nil {
			continue
		}
		for kind, list := range map[string]named{sysexec.DockerVolume: doc.Volumes, sysexec.DockerNetwork: doc.Networks} {
			for key, v := range list {
				if v == nil {
					continue
				}
				if v.Name != "" {
					out[kind+"/"+v.Name] = a
				} else if v.External != nil && v.External != false {
					out[kind+"/"+key] = a
				}
			}
		}
	}
	return out
}

func (o dockerOwners) set(v *DockerObject, project, kind string) {
	a, ok := o["project/"+project]
	if !ok && kind != "" {
		a, ok = o[kind+"/"+v.Name]
	}
	if ok {
		v.App, v.AppName = a.ID, a.Name
	}
}

// find sucht ein Objekt. tags sind nur bei Images gesetzt.
func (v DockerOverview) find(kind, id string) (o DockerObject, state string, tags []string, ok bool) {
	switch kind {
	case sysexec.DockerContainer:
		for _, x := range v.Containers {
			if x.ID == id {
				return x.DockerObject, x.State, nil, true
			}
		}
	case sysexec.DockerImage:
		for _, x := range v.Images {
			if x.ID == id {
				return x.DockerObject, "", x.Tags, true
			}
		}
	case sysexec.DockerVolume:
		for _, x := range v.Volumes {
			if x.ID == id {
				return x.DockerObject, "", nil, true
			}
		}
	case sysexec.DockerNetwork:
		for _, x := range v.Networks {
			if x.ID == id {
				return x.DockerObject, "", nil, true
			}
		}
	}
	return DockerObject{}, "", nil, false
}

// dockerTarget liest den aktuellen Stand und prüft, ob die Aktion geht.
func (s *Service) dockerTarget(ctx context.Context, a plans.Actor, r DockerRequest) (DockerObject, []string, error) {
	if !a.Admin {
		return DockerObject{}, nil, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if _, ok := dockerRemoved[r.Kind]; !ok || !slices.Contains([]string{"start", "stop", "restart", "remove"}, r.Action) {
		return DockerObject{}, nil, svc.Bad("docker_action", "Unbekannte Docker-Aktion.")
	}
	v, err := s.Docker(ctx)
	if err != nil {
		return DockerObject{}, nil, err
	}
	o, _, tags, ok := v.find(r.Kind, r.ID)
	if !ok {
		return DockerObject{}, nil, svc.NotFound("not_found", dockerRemoved[r.Kind]+" ist nicht mehr da.")
	}
	if !slices.Contains(o.Actions, r.Action) {
		return DockerObject{}, nil, svc.Conflict("docker_state", strings.TrimSpace("Das geht gerade nicht. "+o.Hint))
	}
	return o, tags, nil
}

func dockerFingerprint(o DockerObject, tags []string) string {
	return strings.Join(slices.Concat([]string{o.ID, o.Name}, tags), "\n")
}

// PreviewDocker prüft das Entfernen und liefert einen Beleg für diese Sitzung.
func (s *Service) PreviewDocker(ctx context.Context, a plans.Actor, r DockerRequest) (DockerPreview, error) {
	r.Action = "remove"
	o, tags, err := s.dockerTarget(ctx, a, r)
	if err != nil {
		return DockerPreview{}, err
	}
	name := cmp.Or(o.Name, "ohne Namen")
	var p DockerPreview
	switch r.Kind {
	case sysexec.DockerContainer:
		p.Message = "Der Container „" + name + "“ wird entfernt. Alles, was er außerhalb von Volumes und eingebundenen Ordnern gespeichert hat, geht verloren. Volumes und Image bleiben."
	case sysexec.DockerImage:
		p.Message = "Das Image „" + name + "“ wird entfernt."
		if len(tags) > 1 {
			p.Message = "Das Image wird mit allen Namen entfernt: " + strings.Join(tags, ", ") + "."
		}
		p.Message += " Wird es wieder gebraucht, muss es neu geladen oder gebaut werden."
	case sysexec.DockerVolume:
		p.Message = "Das Volume „" + name + "“ und alle Daten darin werden endgültig gelöscht. Das lässt sich nicht rückgängig machen."
		p.Confirm = o.Name
	case sysexec.DockerNetwork:
		p.Message = "Das Netzwerk „" + name + "“ wird entfernt."
	}
	p.Token = dockerToken()
	now := s.now()
	d := &s.docker
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.previews == nil {
		d.previews = map[string]dockerPreview{}
	}
	for k, x := range d.previews {
		if !x.until.After(now) || x.session == a.SessionID {
			delete(d.previews, k)
		}
	}
	d.previews[p.Token] = dockerPreview{a.SessionID, r.Kind, r.ID, dockerFingerprint(o, tags), now.Add(dockerPreviewTime)}
	return p, nil
}

func dockerToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// takeDockerPreview löst einen Beleg ein; er gilt nur einmal.
func (s *Service) takeDockerPreview(a plans.Actor, r DockerRequest, object string) bool {
	d := &s.docker
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.previews[r.Token]
	if !ok || p.session != a.SessionID {
		return false
	}
	delete(d.previews, r.Token)
	return p.kind == r.Kind && p.id == r.ID && p.object == object && p.until.After(s.now())
}

// DockerAction startet, stoppt oder entfernt genau ein Objekt.
func (s *Service) DockerAction(ctx context.Context, a plans.Actor, r DockerRequest) error {
	if !s.docker.run.TryLock() {
		return svc.Conflict("docker_busy", "Docker führt gerade eine andere Aktion aus. Bitte warte, bis sie fertig ist.")
	}
	defer s.docker.run.Unlock()
	o, tags, err := s.dockerTarget(ctx, a, r)
	if err != nil {
		return err
	}
	var cmds []sysexec.Cmd
	add := func(c sysexec.Cmd, err error) error {
		cmds = append(cmds, c)
		return err
	}
	remove := r.Action == "remove"
	switch {
	case !remove:
		err = add(sysexec.ContainerAction(o.ID, r.Action))
	case r.Kind == sysexec.DockerImage && len(tags) > 1:
		// Mit mehreren Namen lehnt Docker das Entfernen über die ID ab.
		for _, t := range tags {
			err = errors.Join(err, add(sysexec.DockerRemove(r.Kind, t)))
		}
	default:
		err = add(sysexec.DockerRemove(r.Kind, o.ID))
	}
	if err != nil {
		return svc.Bad("docker_object", "Dieses Objekt kann oraOS nicht verwalten. Sein Name ist ungewöhnlich.")
	}

	plan := ""
	if remove {
		if r.Kind == sysexec.DockerVolume && r.Confirm != o.Name || !s.takeDockerPreview(a, r, dockerFingerprint(o, tags)) {
			return svc.Conflict("docker_preview", "Die Bestätigung stimmt nicht mehr. Prüfe die Aktion erneut.")
		}
		// Eine App wird vielleicht gerade eingerichtet und braucht das Objekt gleich.
		if s.Busy() {
			return svc.Conflict("app_busy", "Gerade wird eine App eingerichtet oder geändert. Bitte warte, bis das fertig ist.")
		}
		plan = "docker-" + dockerToken()[:24]
	}
	if o.App != "" {
		app, err := s.appByID(ctx, o.App)
		if err != nil {
			return err
		}
		if err := s.acquireChange(ctx, app, r.Action); err != nil {
			return err
		}
		defer s.release(o.App)
	}

	// Nach Übernahme unabhängig von einem Verbindungsabbruch abschließen.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()
	detail := map[string]any{"kind": r.Kind, "id": o.ID, "name": o.Name, "action": r.Action}
	if plan != "" {
		detail["plan"] = plan
	}
	if err := svc.Audit(ctx, s.Store, s.log(), a, "docker.action", "started", detail); err != nil {
		return svc.Internal("", err)
	}
	for _, c := range cmds {
		if remove {
			_, err = s.Run.Run(sysexec.WithPermit(ctx, sysexec.Permit{PlanID: plan, Op: "docker.remove", Check: svc.Exactly(cmds...)}), c)
		} else {
			_, err = svc.Do(ctx, s.Run, "docker."+r.Action, c)
		}
		if err != nil {
			break
		}
	}
	event := "done"
	if err != nil {
		event = "failed"
	}
	s.audit(ctx, a, "docker.action", event, detail)
	s.publish(o.App)
	if err != nil {
		what := map[string]string{"start": "gestartet", "stop": "angehalten", "restart": "neu gestartet", "remove": "entfernt"}[r.Action]
		return userErr(svc.Failed(dockerRemoved[r.Kind]+" konnte nicht "+what+" werden. Einzelheiten stehen im Systemprotokoll.", err))
	}
	return nil
}

// Busy schließt manuelle Sicherungen und Wiederherstellungen ein,
// die nicht in der Warteschlange des Auftragsdiensts stehen.
func (s *Service) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.busy) > 0
}

// DockerLogs liefert die letzten Zeilen eines Containers. Docker trennt
// normale Ausgabe und Fehler; der Zeitstempel führt beide wieder zusammen.
func (s *Service) DockerLogs(ctx context.Context, id string, lines int) ([]string, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	cmd, err := sysexec.ContainerLogs(id, lines)
	if err != nil {
		return nil, svc.Bad("docker_logs", "Ungültiger Container oder ungültige Zeilenzahl.")
	}
	res, err := s.Run.Run(ctx, cmd)
	var ee *sysexec.ExitError
	if errors.As(err, &ee) && strings.Contains(strings.ToLower(ee.Stderr), "no such container") {
		return nil, svc.NotFound("not_found", "Der Container ist nicht mehr da.")
	}
	if err != nil {
		return nil, userErr(svc.Failed("Die Protokolle konnten nicht gelesen werden.", err))
	}
	out := []string{}
	for _, part := range [][]byte{res.Stdout, res.Stderr} {
		for l := range strings.Lines(strings.ToValidUTF8(string(part), "?")) {
			if l = strings.TrimRight(l, "\r\n"); l != "" {
				out = append(out, l)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b string) int {
		ta, _, _ := strings.Cut(a, " ")
		tb, _, _ := strings.Cut(b, " ")
		return cmp.Compare(ta, tb)
	})
	return out[max(0, len(out)-lines):], nil
}
