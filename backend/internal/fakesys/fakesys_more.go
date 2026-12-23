package fakesys

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"oraos/internal/sysexec"
)

// dataset ist ein simuliertes ZFS-Dateisystem.
type dataset struct {
	name    string
	quota   uint64
	kind    string
	managed bool
	used    uint64
}

type snapshot struct {
	name    string
	used    uint64
	created int64
}

// scanState ist eine simulierte Prüfung: Sie läuft scrubDuration lang.
type scanState struct {
	fn       string
	start    time.Time
	canceled time.Time
}

// scrubDuration ist die Dauer einer simulierten Prüfung.
const scrubDuration = 45 * time.Second

func guidOf(s string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return strconv.FormatUint(h.Sum64()>>1, 10)
}

// SetUsed setzt die belegte Größe eines Dateisystems (für Tests und Demo).
func (s *System) SetUsed(ds string, used uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.datasets[ds]; d != nil {
		d.used = used
	}
}

// Datasets liefert die Namen aller Dateisysteme (sortiert).
func (s *System) Datasets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.datasets))
	for k := range s.datasets {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Snapshots liefert die Namen aller Schnappschüsse (sortiert).
func (s *System) Snapshots() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.snapshots))
	for k := range s.snapshots {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Accounts liefert die Linux-Konten und ob ein aktives Samba-Konto existiert.
func (s *System) Accounts() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]bool{}
	for k := range s.accounts {
		out[k] = s.samba[k]
	}
	return out
}

// Power liefert die zuletzt angeforderte Energie-Aktion (reboot/poweroff).
func (s *System) Power() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.power
}

// Project liefert den Zustand eines Compose-Projekts ("" = unbekannt).
func (s *System) Project(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.projects[name]
}

func (s *System) usedIn(poolName string) uint64 {
	var total uint64
	for k, d := range s.datasets {
		if k == poolName || strings.HasPrefix(k, poolName+"/") {
			total += d.used
		}
	}
	return total
}

func (s *System) scanStats(p *pool) map[string]any {
	sc := p.scan
	if sc == nil {
		return nil
	}
	total := s.usedIn(p.name)
	if total == 0 {
		total = 1 << 30
	}
	elapsed := time.Since(sc.start)
	st := map[string]any{"function": strings.ToUpper(sc.fn), "start_time": sc.start.Unix(),
		"to_examine": total, "errors": 0}
	switch {
	case !sc.canceled.IsZero():
		st["state"] = "CANCELED"
		st["end_time"] = sc.canceled.Unix()
		st["examined"] = uint64(float64(total) * min(1, float64(sc.canceled.Sub(sc.start))/float64(scrubDuration)))
	case elapsed >= scrubDuration:
		st["state"] = "FINISHED"
		st["end_time"] = sc.start.Add(scrubDuration).Unix()
		st["examined"] = total
	default:
		st["state"] = "SCANNING"
		st["end_time"] = 0
		st["examined"] = uint64(float64(total) * float64(elapsed) / float64(scrubDuration))
	}
	return st
}

// now liefert eine streng steigende Zeit (Schnappschüsse sollen sich ordnen lassen).
func (s *System) now() int64 {
	t := time.Now().Unix()
	if s.Clock != nil {
		t = s.Clock().Unix()
	}
	if t <= s.clock {
		t = s.clock + 1
	}
	s.clock = t
	return t
}

func okText(text string) (sysexec.Result, error) {
	return sysexec.Result{Stdout: []byte(text)}, nil
}

// runMore beantwortet die Befehle für Ordner, Schnappschüsse, Konten,
// Dienste und Apps.
func (s *System) runMore(c sysexec.Cmd, args []string) (sysexec.Result, error, bool) {
	wrap := func(r sysexec.Result, err error) (sysexec.Result, error, bool) { return r, err, true }
	switch c.Program() {
	case sysexec.Zfs:
		if len(args) > 0 && args[0] == "list" {
			if slices.Contains(args, "snapshot") {
				return wrap(ok(s.zfsListSnapshots()))
			}
			return wrap(ok(s.zfsList()))
		}
		return wrap(s.zfs(args))
	case sysexec.Zpool:
		return wrap(s.zpoolMore(args))
	case sysexec.Smartctl:
		return wrap(okText("Testing has begun.\n"))
	case sysexec.Useradd:
		name := args[len(args)-1]
		if s.accounts[name] {
			return wrap(fail(9, "useradd: user '"+name+"' already exists"))
		}
		s.accounts[name] = true
		return wrap(sysexec.Result{}, nil)
	case sysexec.Userdel:
		name := args[len(args)-1]
		if !s.accounts[name] {
			return wrap(fail(6, "userdel: user '"+name+"' does not exist"))
		}
		delete(s.accounts, name)
		return wrap(sysexec.Result{}, nil)
	case sysexec.Smbpasswd:
		name := args[len(args)-1]
		switch args[0] {
		case "-s":
			if !s.accounts[name] {
				return wrap(fail(1, "Failed to add entry for user "+name+"."))
			}
			if _, had := s.samba[name]; !had {
				s.samba[name] = true
			}
		case "-e", "-d":
			if _, had := s.samba[name]; !had {
				return wrap(fail(1, "Failed to find entry for user "+name+"."))
			}
			s.samba[name] = args[0] == "-e"
		case "-x":
			if _, had := s.samba[name]; !had {
				return wrap(fail(1, "Failed to find entry for user "+name+"."))
			}
			delete(s.samba, name)
		}
		return wrap(sysexec.Result{}, nil)
	case sysexec.Smbcontrol:
		return wrap(sysexec.Result{}, nil)
	case sysexec.Systemctl:
		return wrap(s.systemctl(args))
	case sysexec.Hostnamectl:
		if args[0] == "set-hostname" {
			s.hostname = args[1]
			return wrap(sysexec.Result{}, nil)
		}
		return wrap(okText(s.hostname + "\n"))
	case sysexec.Timedatectl:
		switch args[0] {
		case "set-timezone":
			s.timezone = args[1]
			return wrap(sysexec.Result{}, nil)
		case "list-timezones":
			return wrap(okText("Africa/Cairo\nAmerica/New_York\nAsia/Tokyo\nEurope/Berlin\nEurope/London\nEurope/Vienna\nEurope/Zurich\nUTC\n"))
		}
		return wrap(okText("Timezone=" + s.timezone + "\n"))
	case sysexec.Docker:
		return wrap(s.docker(args))
	}
	return sysexec.Result{}, nil, false
}

func (s *System) zfsList() any {
	prop := func(v any) map[string]any { return map[string]any{"value": v} }
	out := map[string]any{}
	for name, d := range s.datasets {
		poolName, _, _ := strings.Cut(name, "/")
		p := s.pools[poolName]
		if p == nil {
			continue
		}
		size := s.poolSize(p)
		used := s.usedIn(poolName)
		avail := uint64(0)
		if size > used {
			avail = size - used
		}
		if d.quota > 0 {
			avail = 0
			if d.quota > d.used {
				avail = d.quota - d.used
			}
		}
		managed, kind := "-", "-"
		if d.managed {
			managed = "yes"
		}
		if d.kind != "" {
			kind = d.kind
		}
		out[name] = map[string]any{"name": name, "type": "FILESYSTEM", "pool": poolName, "properties": map[string]any{
			"used": prop(d.used), "available": prop(avail), "referenced": prop(d.used),
			"mountpoint": prop(sysexec.MountRoot + name), "mounted": prop("yes"), "compression": prop("lz4"), "compressratio": prop("1.00"),
			"quota": prop(d.quota), "org.oraos:managed": prop(managed), "org.oraos:kind": prop(kind),
		}}
	}
	return map[string]any{"output_version": map[string]any{"command": "zfs list", "vers_major": 0, "vers_minor": 1},
		"datasets": out}
}

func (s *System) zfsListSnapshots() any {
	prop := func(v any) map[string]any { return map[string]any{"value": v} }
	out := map[string]any{}
	for name, sn := range s.snapshots {
		poolName, _, _ := strings.Cut(name, "/")
		poolName, _, _ = strings.Cut(poolName, "@")
		out[name] = map[string]any{"name": name, "type": "SNAPSHOT", "pool": poolName, "properties": map[string]any{
			"used": prop(sn.used), "creation": prop(sn.created),
		}}
	}
	return map[string]any{"output_version": map[string]any{"command": "zfs list", "vers_major": 0, "vers_minor": 1},
		"datasets": out}
}

func (s *System) zfs(args []string) (sysexec.Result, error) {
	if len(args) == 0 {
		return fail(2, "zfs: Befehl fehlt")
	}
	target := args[len(args)-1]
	switch args[0] {
	case "create":
		if s.datasets[target] != nil {
			return fail(1, "cannot create '"+target+"': dataset already exists")
		}
		poolName, _, _ := strings.Cut(target, "/")
		if s.pools[poolName] == nil {
			return fail(1, "cannot create '"+target+"': no such pool '"+poolName+"'")
		}
		d := &dataset{name: target}
		for i := 1; i+1 < len(args); i++ {
			if args[i] != "-o" {
				continue
			}
			k, v, _ := strings.Cut(args[i+1], "=")
			switch k {
			case "org.oraos:managed":
				d.managed = v == "yes"
			case "org.oraos:kind":
				d.kind = v
			case "quota":
				d.quota, _ = strconv.ParseUint(v, 10, 64)
			}
		}
		// -p: fehlende Eltern anlegen (ohne Kennzeichnung, wie zfs)
		parts := strings.Split(target, "/")
		for i := 2; i < len(parts); i++ {
			parent := strings.Join(parts[:i], "/")
			if s.datasets[parent] == nil {
				s.datasets[parent] = &dataset{name: parent}
			}
		}
		s.datasets[target] = d
		return sysexec.Result{}, nil
	case "set":
		d := s.datasets[target]
		if d == nil {
			return fail(1, "cannot open '"+target+"': dataset does not exist")
		}
		k, v, _ := strings.Cut(args[1], "=")
		if k == "quota" {
			if v == "none" {
				d.quota = 0
			} else {
				q, _ := strconv.ParseUint(v, 10, 64)
				if q > 0 && q < d.used {
					return fail(1, "cannot set property for '"+target+"': size is less than current used or reserved space")
				}
				d.quota = q
			}
		}
		return sysexec.Result{}, nil
	case "snapshot":
		ds, _, _ := strings.Cut(target, "@")
		if s.datasets[ds] == nil {
			return fail(1, "cannot open '"+ds+"': dataset does not exist")
		}
		if s.snapshots[target] != nil {
			return fail(1, "cannot create snapshot '"+target+"': dataset already exists")
		}
		s.snapshots[target] = &snapshot{name: target, created: s.now()}
		return sysexec.Result{}, nil
	case "destroy":
		if strings.Contains(target, "@") {
			if s.snapshots[target] == nil {
				return fail(1, "could not find any snapshots to destroy; check snapshot names.")
			}
			delete(s.snapshots, target)
			return sysexec.Result{}, nil
		}
		if s.datasets[target] == nil {
			return fail(1, "cannot open '"+target+"': dataset does not exist")
		}
		for k := range s.datasets {
			if k == target || strings.HasPrefix(k, target+"/") {
				delete(s.datasets, k)
			}
		}
		for k := range s.snapshots {
			if strings.HasPrefix(k, target+"@") || strings.HasPrefix(k, target+"/") {
				delete(s.snapshots, k)
			}
		}
		return sysexec.Result{}, nil
	case "rollback":
		sn := s.snapshots[target]
		if sn == nil {
			return fail(1, "cannot open '"+target+"': dataset does not exist")
		}
		ds, _, _ := strings.Cut(target, "@")
		for k, o := range s.snapshots {
			if strings.HasPrefix(k, ds+"@") && o.created > sn.created {
				delete(s.snapshots, k)
			}
		}
		return sysexec.Result{}, nil
	}
	return fail(2, "zfs: unbekannter Befehl "+args[0])
}

func (s *System) zpoolMore(args []string) (sysexec.Result, error) {
	if len(args) < 2 {
		return fail(2, "zpool: Angaben fehlen")
	}
	switch args[0] {
	case "scrub":
		name := args[len(args)-1]
		p := s.pools[name]
		if p == nil {
			return fail(1, "cannot open '"+name+"': no such pool")
		}
		if args[1] == "-s" {
			if p.scan == nil || !p.scan.canceled.IsZero() || time.Since(p.scan.start) >= scrubDuration {
				return fail(1, "cannot cancel scrubbing "+name+": there is no active scrub")
			}
			p.scan.canceled = time.Now()
			return sysexec.Result{}, nil
		}
		if p.scan != nil && p.scan.canceled.IsZero() && time.Since(p.scan.start) < scrubDuration {
			return fail(1, "cannot scrub "+name+": currently scrubbing")
		}
		p.scan = &scanState{fn: "scrub", start: time.Now()}
		return sysexec.Result{}, nil
	case "clear":
		if s.pools[args[1]] == nil {
			return fail(1, "cannot open '"+args[1]+"': no such pool")
		}
		return sysexec.Result{}, nil
	case "replace", "attach":
		if len(args) != 4 {
			return fail(2, "zpool "+args[0]+": falsche Angaben")
		}
		return s.zpoolReplaceAttach(args[0], args[1], args[2], args[3])
	case "add":
		p := s.pools[args[1]]
		if p == nil {
			return fail(1, "cannot open '"+args[1]+"': no such pool")
		}
		v := sysexec.Vdev{Kind: sysexec.VdevSingle}
		rest := args[2:]
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "/") {
			v.Kind = sysexec.VdevKind(rest[0])
			rest = rest[1:]
		}
		for _, a := range rest {
			d := s.byID(a)
			if d == nil {
				return fail(1, "cannot open '"+a+"': no such device")
			}
			if d.System || d.FSType != "" || d.pool != "" {
				return fail(1, "invalid vdev specification: "+a+" contains a filesystem")
			}
			v.Disks = append(v.Disks, sysexec.ByID(a))
		}
		for _, id := range v.Disks {
			s.byID(string(id)).pool = p.name
		}
		if v.Kind == sysexec.VdevSingle {
			for _, id := range v.Disks {
				p.vdevs = append(p.vdevs, sysexec.Vdev{Kind: sysexec.VdevSingle, Disks: []sysexec.ByID{id}})
			}
		} else {
			p.vdevs = append(p.vdevs, v)
		}
		return sysexec.Result{}, nil
	}
	return fail(2, "zpool: unbekannter Befehl "+args[0])
}

func (s *System) zpoolReplaceAttach(op, poolName, ref, newID string) (sysexec.Result, error) {
	p := s.pools[poolName]
	if p == nil {
		return fail(1, "cannot open '"+poolName+"': no such pool")
	}
	nd := s.byID(newID)
	if nd == nil {
		return fail(1, "cannot open '"+newID+"': no such device")
	}
	if nd.System || nd.FSType != "" || nd.pool != "" {
		return fail(1, "invalid vdev specification: "+newID+" contains a filesystem")
	}
	for i := range p.vdevs {
		v := &p.vdevs[i]
		vn := fmt.Sprintf("%s-%d", v.Kind, i)
		groupMatch := v.Kind != sysexec.VdevSingle && guidOf(poolName+"/"+vn) == ref
		if groupMatch && op == "attach" {
			if v.Kind == sysexec.VdevMirror {
				v.Disks = append(v.Disks, sysexec.ByID(newID))
			} else {
				v.Disks = append(v.Disks, sysexec.ByID(newID)) // raidz-Erweiterung
			}
			nd.pool = poolName
			p.scan = &scanState{fn: "resilver", start: time.Now().Add(-scrubDuration)}
			return sysexec.Result{}, nil
		}
		for j, id := range v.Disks {
			if guidOf(string(id)) != ref {
				continue
			}
			switch op {
			case "replace":
				if od := s.byID(string(id)); od != nil {
					od.pool = ""
				}
				v.Disks[j] = sysexec.ByID(newID)
			case "attach":
				if v.Kind == sysexec.VdevSingle {
					v.Kind = sysexec.VdevMirror
				}
				if v.Kind != sysexec.VdevMirror {
					return fail(1, "cannot attach "+newID+" to "+ref+": can only attach to mirrors and top-level disks")
				}
				v.Disks = append(v.Disks, sysexec.ByID(newID))
			}
			nd.pool = poolName
			p.scan = &scanState{fn: "resilver", start: time.Now().Add(-scrubDuration)}
			return sysexec.Result{}, nil
		}
	}
	return fail(1, "cannot "+op+" "+ref+": no such device in pool")
}

func (s *System) systemctl(args []string) (sysexec.Result, error) {
	switch args[0] {
	case "is-active":
		var b strings.Builder
		code := 0
		for _, u := range args[1:] {
			st := s.units[u]
			if st == "" {
				st = "active"
				if strings.HasPrefix(u, "oraos-update") || strings.HasPrefix(u, "oraos-network@") {
					st = "inactive"
				}
			}
			if st != "active" {
				code = 3
			}
			b.WriteString(st + "\n")
		}
		res := sysexec.Result{Stdout: []byte(b.String()), ExitCode: code}
		if code != 0 {
			return res, &sysexec.ExitError{Cmd: "systemctl", Code: code}
		}
		return res, nil
	case "reboot", "poweroff":
		s.power = args[0]
		return sysexec.Result{}, nil
	case "start", "restart", "reload", "try-restart":
		u := args[len(args)-1]
		if strings.HasPrefix(u, "oraos-update") || strings.HasPrefix(u, "oraos-network@") {
			return sysexec.Result{}, nil // läuft sofort durch
		}
		s.units[u] = "active"
		return sysexec.Result{}, nil
	case "stop":
		s.units[args[len(args)-1]] = "inactive"
		return sysexec.Result{}, nil
	case "enable", "disable", "set-property", "daemon-reload":
		return sysexec.Result{}, nil
	}
	return fail(1, "systemctl: unbekannte Aktion "+args[0])
}

func (s *System) docker(args []string) (sysexec.Result, error) {
	if len(args) > 0 && args[0] == "version" {
		return okText("27.5.1\n")
	}
	if len(args) > 1 {
		if res, ok, err := s.dockerObjects(args); ok {
			return res, err
		}
	}
	if len(args) >= 2 && args[0] == "image" {
		switch args[1] {
		case "inspect":
			// Lokal gebaut: ohne RepoDigests – die Update-Prüfung überspringt es.
			b, _ := json.Marshal(map[string]any{"Id": "sha256:fake", "RepoDigests": []string{},
				"Config": map[string]any{"Labels": map[string]string{}}})
			return sysexec.Result{Stdout: append(b, '\n')}, nil
		case "prune":
			return okText("Total reclaimed space: 0B\n")
		}
	}
	if len(args) > 0 && args[0] == "ps" {
		return s.containerList()
	}
	if len(args) > 5 && args[0] == "stats" {
		return s.containerStats(args[5:])
	}
	if len(args) < 8 || args[0] != "compose" {
		return fail(1, "docker: unbekannter Befehl")
	}
	name := args[2]
	sub := args[7:]
	if len(sub) > 2 && sub[0] == "--file" { // festgehaltene Images
		sub = sub[2:]
	}
	switch sub[0] {
	case "pull":
		return sysexec.Result{}, nil
	case "up", "start", "restart":
		if slices.Contains(sub, "--no-start") {
			if s.projects[name] != "running" {
				s.setProject(name, "created")
			}
			return sysexec.Result{}, nil
		}
		s.setProject(name, "running")
		return sysexec.Result{}, nil
	case "stop":
		if s.projects[name] != "" {
			s.setProject(name, "exited")
		}
		return sysexec.Result{}, nil
	case "down":
		delete(s.projects, name)
		delete(s.dock.apps, name)
		return sysexec.Result{}, nil
	case "ps":
		st := s.projects[name]
		if st == "" {
			return sysexec.Result{}, nil
		}
		b, _ := json.Marshal(map[string]any{"Name": name + "-app-1", "Service": "app", "State": st,
			"Status": s.projectContainer(name).status(), "Health": s.dock.apps[name].Health, "ExitCode": s.dock.apps[name].ExitCode})
		return sysexec.Result{Stdout: append(b, '\n')}, nil
	case "config":
		return composeConfig(name, args[4])
	case "logs":
		ts := time.Now().UTC().Format(time.RFC3339)
		return okText("app-1  | " + ts + " Container gestartet (Simulation)\napp-1  | " + ts + " Bereit.\n")
	}
	return fail(1, "docker compose: unbekannter Befehl "+sub[0])
}

// containerID liefert die feste ID des simulierten Containers eines Projekts.
func containerID(project string) string {
	return hexID(project + "-app-1")
}

// containerList ahmt docker ps im Format sysexec.ContainerListFormat nach.
func (s *System) containerList() (sysexec.Result, error) {
	var out []byte
	for _, name := range slices.Sorted(maps.Keys(s.projects)) {
		st := s.projects[name]
		b, _ := json.Marshal(map[string]string{"id": containerID(name), "name": name + "-app-1", "image": "",
			"state": st, "status": s.projectContainer(name).status(), "project": name, "networks": name + "_default"})
		out = append(append(out, b...), '\n')
	}
	return sysexec.Result{Stdout: out}, nil
}

// containerStats ahmt docker stats im Format sysexec.ContainerStatsFormat
// nach: je Container feste Werte, beendete melden wie bei Docker Nullen.
func (s *System) containerStats(ids []string) (sysexec.Result, error) {
	states := map[string]string{}
	for name, st := range s.projects {
		states[containerID(name)] = st
	}
	var out []byte
	for _, id := range ids {
		st, ok := states[id]
		if !ok {
			return fail(1, "Error response from daemon: No such container: "+id)
		}
		e := map[string]string{"id": id, "cpu": "0.00%", "mem": "0B / 0B", "pids": "0", "net": "0B / 0B", "block": "0B / 0B"}
		if st == "running" {
			h := fnv.New32a()
			_, _ = h.Write([]byte(id))
			n := h.Sum32()
			e["cpu"] = fmt.Sprintf("%.2f%%", float64(n%1500)/100)
			e["mem"] = fmt.Sprintf("%dMiB / 15.5GiB", 40+n%700)
			e["pids"] = strconv.Itoa(int(5 + n%40))
			e["net"] = fmt.Sprintf("%dMB / %dkB", 1+n%900, 1+n%800)
			e["block"] = fmt.Sprintf("%dMB / %dMB", 1+n%700, 1+n%300)
		}
		b, _ := json.Marshal(e)
		out = append(append(out, b...), '\n')
	}
	return sysexec.Result{Stdout: out}, nil
}

var envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::?-([^}]*))?\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// composeConfig ahmt "docker compose config --format json" nach: Variablen
// aus .env einsetzen, YAML lesen, als JSON ausgeben.
func composeConfig(name, dir string) (sysexec.Result, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "compose.yaml"))
	if err != nil {
		return fail(1, "open compose.yaml: no such file or directory")
	}
	env := map[string]string{}
	if b, err := os.ReadFile(filepath.Join(dir, ".env")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
			if ok && k != "" && !strings.HasPrefix(k, "#") {
				env[k] = strings.Trim(v, `"'`)
			}
		}
	}
	text := strings.ReplaceAll(string(raw), "$$", "\x00")
	text = envRef.ReplaceAllStringFunc(text, func(m string) string {
		g := envRef.FindStringSubmatch(m)
		key, def := g[1], g[2]
		if key == "" {
			key = g[3]
		}
		if v, ok := env[key]; ok && v != "" {
			return v
		}
		return def
	})
	text = strings.ReplaceAll(text, "\x00", "$$") // wie docker compose config: $$ bleibt stehen
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return fail(15, "yaml: "+err.Error())
	}
	if doc == nil {
		doc = map[string]any{}
	}
	doc["name"] = name
	// env_file wird wie bei docker compose in environment übernommen.
	services, _ := doc["services"].(map[string]any)
	for _, v := range services {
		svc, _ := v.(map[string]any)
		ef, ok := svc["env_file"]
		if !ok {
			continue
		}
		delete(svc, "env_file")
		var files []string
		switch x := ef.(type) {
		case string:
			files = []string{x}
		case []any:
			for _, i := range x {
				switch y := i.(type) {
				case string:
					files = append(files, y)
				case map[string]any:
					p, _ := y["path"].(string)
					files = append(files, p)
				}
			}
		}
		envMap := map[string]any{}
		if list, ok := svc["environment"].([]any); ok {
			for _, i := range list {
				k, v, _ := strings.Cut(fmt.Sprint(i), "=")
				envMap[k] = v
			}
		} else if m, ok := svc["environment"].(map[string]any); ok {
			envMap = m
		}
		for _, f := range files {
			b, err := os.ReadFile(filepath.Join(dir, f))
			if err != nil {
				return fail(1, "env file "+f+" not found")
			}
			for _, line := range strings.Split(string(b), "\n") {
				k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
				if _, set := envMap[k]; ok && k != "" && !strings.HasPrefix(k, "#") && !set {
					envMap[k] = strings.Trim(v, `"'`)
				}
			}
		}
		svc["environment"] = envMap
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return fail(15, "json: "+err.Error())
	}
	return sysexec.Result{Stdout: b}, nil
}
