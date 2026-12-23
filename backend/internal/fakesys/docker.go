package fakesys

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"oraos/internal/sysexec"
)

// Container beschreibt den simulierten Container einer App oder einen
// einzelnen Container ohne App.
type Container struct {
	Name, Image, State string
	// Health ist "", "starting", "healthy" oder "unhealthy".
	Health   string
	Restart  string // Neustart-Regel
	ExitCode int
	Project  string
	Networks string
	Mounts   string // Volumes und Ordner, mit Komma getrennt
}

func (c Container) id() string { return hexID(c.Name) }

func (c Container) status() string {
	switch {
	case c.State == "created":
		return "Created"
	case c.State != "running":
		return fmt.Sprintf("Exited (%d) 1 minute ago", c.ExitCode)
	case c.Health == "starting":
		return "Up 5 minutes (health: starting)"
	case c.Health != "":
		return "Up 5 minutes (" + c.Health + ")"
	}
	return "Up 5 minutes"
}

type dockerObject struct{ name, tag, project string }

// dockerState sind Docker-Objekte außerhalb der Compose-Projekte.
type dockerState struct {
	apps       map[string]Container // Zusätze zum Container eines Projekts
	containers []Container
	images     []dockerObject
	volumes    []dockerObject
	networks   []dockerObject
}

func newDockerState() dockerState {
	return dockerState{
		apps: map[string]Container{},
		containers: []Container{{Name: "test-webserver", Image: "nginx:1.27", State: "exited", Restart: "no",
			Networks: "bridge", Mounts: "webserver-daten"}},
		images:   []dockerObject{{name: "nginx", tag: "1.27"}, {name: "alpine", tag: "3.20"}},
		volumes:  []dockerObject{{name: "webserver-daten"}, {name: "alte-daten"}},
		networks: []dockerObject{{name: "bridge"}, {name: "host"}, {name: "none"}, {name: "altes-netz"}},
	}
}

func hexID(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

// DockerID liefert die ID eines simulierten Containers oder Netzwerks.
func DockerID(name string) string { return hexID(name) }

// ImageID liefert die ID eines simulierten Images.
func ImageID(ref string) string { return "sha256:" + hexID(ref) }

// SetContainer ändert Zustand, Gesundheit, Neustart-Regel und Rückgabewert
// des Containers eines Compose-Projekts. Starten setzt die Gesundheit zurück.
func (s *System) SetContainer(project string, c Container) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projects[project] = c.State
	s.dock.apps[project] = c
}

// AddContainer legt einen Container ohne App an.
func (s *System) AddContainer(c Container) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dock.containers = append(s.dock.containers, c)
}

// allContainers liefert die Container der Projekte und die einzelnen.
func (s *System) allContainers() []Container {
	var out []Container
	for _, name := range slices.Sorted(maps.Keys(s.projects)) {
		out = append(out, s.projectContainer(name))
	}
	return append(out, s.dock.containers...)
}

func (s *System) projectContainer(name string) Container {
	c := s.dock.apps[name]
	c.Name, c.Project, c.State, c.Networks = name+"-app-1", name, s.projects[name], name+"_default"
	return c
}

// setState startet oder stoppt einen Container.
func (s *System) setState(id, state string) bool {
	for name := range s.projects {
		if containerID(name) == id {
			s.setProject(name, state)
			return true
		}
	}
	for i := range s.dock.containers {
		if c := &s.dock.containers[i]; c.id() == id {
			c.State, c.Health, c.ExitCode = state, "", 0
			return true
		}
	}
	return false
}

func (s *System) setProject(name, state string) {
	s.projects[name] = state
	c := s.dock.apps[name]
	c.Health, c.ExitCode = "", 0
	s.dock.apps[name] = c
}

func jsonLines[T any](list []T, line func(T) map[string]any) (sysexec.Result, error) {
	var out []byte
	for _, x := range list {
		b, _ := json.Marshal(line(x))
		out = append(append(out, b...), '\n')
	}
	return sysexec.Result{Stdout: out}, nil
}

// dockerObjects beantwortet die Befehle der Docker-Verwaltung. ok = false
// heißt: kein Befehl von hier.
func (s *System) dockerObjects(args []string) (res sysexec.Result, ok bool, err error) {
	reply := func(r sysexec.Result, e error) (sysexec.Result, bool, error) { return r, true, e }
	const created = "2026-10-01 12:00:00 +0000 UTC"
	switch verb := strings.Join(args[:min(2, len(args))], " "); {
	case args[0] == "ps" && args[len(args)-1] == sysexec.DockerContainersFormat:
		return reply(jsonLines(s.allContainers(), func(c Container) map[string]any {
			service := ""
			if c.Project != "" {
				service = "app"
			}
			return map[string]any{"id": c.id(), "name": c.Name, "image": c.Image, "state": c.State, "status": c.status(),
				"project": c.Project, "service": service, "networks": c.Networks, "mounts": c.Mounts, "ports": "", "created": created}
		}))
	case verb == "image ls":
		return reply(jsonLines(s.dock.images, func(o dockerObject) map[string]any {
			return map[string]any{"id": ImageID(o.name + ":" + o.tag), "repository": o.name, "tag": o.tag, "size": "187MB", "created": created}
		}))
	case verb == "volume ls":
		return reply(jsonLines(s.dock.volumes, func(o dockerObject) map[string]any {
			return map[string]any{"name": o.name, "driver": "local", "project": o.project}
		}))
	case verb == "network ls":
		all := slices.Clone(s.dock.networks)
		for _, name := range slices.Sorted(maps.Keys(s.projects)) {
			all = append(all, dockerObject{name: name + "_default", project: name})
		}
		return reply(jsonLines(all, func(o dockerObject) map[string]any {
			driver := "bridge"
			if o.name == "host" || o.name == "none" {
				driver = map[string]string{"host": "host", "none": "null"}[o.name]
			}
			return map[string]any{"id": hexID(o.name), "name": o.name, "driver": driver, "scope": "local", "internal": "false", "project": o.project}
		}))
	case verb == "container inspect" && len(args) > 4 && args[3] == sysexec.ContainerDetailsFormat:
		byID := map[string]Container{}
		for _, c := range s.allContainers() {
			byID[c.id()] = c
		}
		for _, id := range args[4:] {
			if _, ok := byID[id]; !ok {
				return reply(fail(1, "Error response from daemon: No such container: "+id))
			}
		}
		return reply(jsonLines(args[4:], func(id string) map[string]any {
			c := byID[id]
			return map[string]any{"id": id, "image": ImageID(c.Image), "restart": c.Restart, "exitCode": c.ExitCode}
		}))
	case verb == "container logs":
		return reply(okText("2026-10-01T12:00:00Z Container gestartet (Simulation)\n"))
	case verb == "container start", verb == "container restart":
		if s.setState(args[2], "running") {
			return reply(sysexec.Result{}, nil)
		}
	case verb == "container stop":
		if s.setState(args[2], "exited") {
			return reply(sysexec.Result{}, nil)
		}
	case verb == "container rm":
		for i, c := range s.dock.containers {
			if c.id() == args[2] {
				if c.State == "running" {
					return reply(fail(1, "Error response from daemon: cannot remove container: container is running"))
				}
				s.dock.containers = slices.Delete(s.dock.containers, i, i+1)
				return reply(sysexec.Result{}, nil)
			}
		}
	case verb == "image rm":
		return reply(remove(&s.dock.images, func(o dockerObject) bool {
			return args[2] == o.name+":"+o.tag || args[2] == ImageID(o.name+":"+o.tag)
		}))
	case verb == "volume rm":
		return reply(remove(&s.dock.volumes, func(o dockerObject) bool { return args[2] == o.name }))
	case verb == "network rm":
		return reply(remove(&s.dock.networks, func(o dockerObject) bool { return args[2] == hexID(o.name) }))
	default:
		return sysexec.Result{}, false, nil
	}
	return reply(fail(1, "Error response from daemon: No such container"))
}

func remove(list *[]dockerObject, is func(dockerObject) bool) (sysexec.Result, error) {
	n := len(*list)
	if *list = slices.DeleteFunc(*list, is); len(*list) == n {
		return fail(1, "Error response from daemon: not found")
	}
	return sysexec.Result{}, nil
}
