package lxc

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"oraos/internal/plans"
	"oraos/internal/single"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
	"oraos/internal/zfs"
)

const bridge = "oraosbr0"

var subnet = netip.MustParsePrefix("10.77.70.0/24")
var nameRE = regexp.MustCompile("^[a-z][a-z0-9-]{0,38}[a-z0-9]$")
var zName = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_.-]{0,48}$")

func token() string { return strings.ToLower(rand.Text()) }

type Template struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

var standard = []Template{{"debian", "Debian 13"}, {"ubuntu", "Ubuntu 24.04 LTS"}, {"alpine", "Alpine Linux"}, {"fedora", "Fedora"}}
var images = fields{"debian": "debian/13", "ubuntu": "ubuntu/noble", "alpine": "alpine/3.24", "fedora": "fedora/44"}

type Request struct {
	Action   string `json:"action"`
	Name     string `json:"name"`
	Template string `json:"template"`
	Cores    int    `json:"cores"`
	Memory   int    `json:"memory"`
	Disk     int    `json:"disk"`
	Pool     string `json:"pool"`
	Network  string `json:"network"`
	IP       string `json:"ip"`
	Auto     bool   `json:"auto"`
	Daily    bool   `json:"daily"`
	Target   string `json:"target"`
	Preview  bool   `json:"preview"`
	Confirm  string `json:"confirm"`
}

type Container struct {
	Name           string   `json:"name"`
	Template       string   `json:"template"`
	Running        bool     `json:"running"`
	State          string   `json:"state"`
	CPU            float64  `json:"cpu"`
	RAM            int64    `json:"ram"`
	CPUPending     bool     `json:"cpuPending,omitempty"`
	CPUUnavailable bool     `json:"cpuUnavailable,omitempty"`
	RAMUnavailable bool     `json:"ramUnavailable,omitempty"`
	Cores          int      `json:"cores"`
	Memory         int      `json:"memory"`
	Disk           int      `json:"disk"`
	Pool           string   `json:"pool"`
	Network        string   `json:"network"`
	IP             string   `json:"ip"`
	Address        string   `json:"address"`
	Auto           bool     `json:"auto"`
	Daily          bool     `json:"daily"`
	Snapshots      []string `json:"snapshots"`
}

type List struct {
	SingleDisk *single.VirtualDisk `json:"singleDisk,omitempty"`
	Available  bool                `json:"available"`
	Reason     string              `json:"reason,omitempty"`
	Busy       bool                `json:"busy"`
	Pools      []string            `json:"pools"`
	Bridges    []string            `json:"bridges"`
	LANs       []LAN               `json:"lans"`
	Templates  []Template          `json:"templates"`
	Containers []Container         `json:"containers"`
	Backups    []Backup            `json:"backups"`
}

type instance struct {
	Name, Type, Status string
	Created            string `json:"created_at"`
	Config             fields
	Devices            devices
	Profiles           []string
	State              struct {
		PID     int
		CPU     struct{ Usage *int64 }
		Memory  struct{ Usage *int64 }
		Network map[string]struct {
			Addresses []struct{ Address, Scope, Family string }
			Counters  struct {
				Rx *int64 `json:"bytes_received"`
				Tx *int64 `json:"bytes_sent"`
			}
		}
	}
	Snapshots []struct {
		Name    string
		Created string `json:"created_at"`
	}
}

func (x instance) owned() bool {
	return nameRE.MatchString(x.Name) && x.managedGuest()
}
func (x instance) managedGuest() bool {
	return x.Type == "container" && x.Config[managed] == "true" && x.Config["security.privileged"] == "false" && len(x.Profiles) == 0
}
func (x instance) view() Container {
	d, n := x.Devices["root"], x.Devices["eth0"]
	c := Container{Name: x.Name, State: x.Status, Running: x.Status == "Running", Pool: strings.TrimPrefix(d["pool"], "oraos-zfs-"),
		Network: n["parent"], IP: n["ipv4.address"], Template: x.Config["user.oraos.template"], Auto: x.Config["boot.autostart"] == "true", Daily: x.Config["user.oraos.daily"] == "true", Snapshots: []string{}}
	if id := singleID(d["pool"]); id != "" {
		c.Pool = id
	} else if c.Pool == "oraos-local" {
		c.Pool = "local"
	}
	iface := "eth0"
	if n["network"] == bridge {
		c.Network = "nat"
	}
	if lan := x.Devices["lan0"]; lan["nictype"] == "routed" {
		iface = "lan0"
		c.Network = lanPrefix + lan["parent"]
		c.IP = lan["ipv4.address"]
	}
	c.Cores, _ = strconv.Atoi(x.Config["limits.cpu"])
	c.Memory, _ = strconv.Atoi(strings.TrimSuffix(x.Config["limits.memory"], "MiB"))
	c.Disk, _ = strconv.Atoi(strings.TrimSuffix(d["size"], "GiB"))
	for _, sn := range x.Snapshots {
		c.Snapshots = append(c.Snapshots, sn.Name)
	}
	if c.Running {
		if ram := x.State.Memory.Usage; ram != nil && *ram >= 0 {
			c.RAM = *ram
		} else {
			c.RAMUnavailable = true
		}
		for _, ip := range x.State.Network[iface].Addresses {
			if ip.Scope == "global" && ip.Family == "inet" {
				c.Address = ip.Address
				break
			}
		}
	}
	return c
}

type Service struct {
	Single single.VirtualStorage
	client
	WithPool            func(string, func() error) error
	Notify              func(context.Context, string, string, string, string)
	run                 sysexec.Runner
	store               *store.Store
	log                 *slog.Logger
	dev                 bool
	dir                 string
	busy                atomic.Bool
	plans               map[int64]approval // Zugriff nur innerhalb von Action (busy)
	liveCPU, historyCPU cpuSampler
}

func New(run sysexec.Runner, st *store.Store, log *slog.Logger, dev bool) *Service {
	return &Service{client: localClient(), run: run, store: st, log: log, dev: dev, dir: "/var/lib/oraos-lxc/backups", plans: map[int64]approval{}}
}
func (s *Service) Busy() bool { return s.busy.Load() }

func (s *Service) pools(ctx context.Context) []string {
	return s.poolsFor(ctx, s.Single.Current())
}

func (s *Service) poolsFor(ctx context.Context, d *single.VirtualDisk) []string {
	pools := []string{"local"}
	if d != nil {
		pools = append(pools, d.ID)
	}
	firstZFS := len(pools)
	if s.run == nil || s.dev {
		return pools
	}
	res, err := s.run.Run(ctx, sysexec.ZpoolListJSON())
	if err != nil {
		return pools
	}
	ps, err := zfs.ParsePoolList(res.Stdout)
	if err != nil {
		return pools
	}
	for name, p := range ps {
		if zName.MatchString(name) && name != "local" && p.Health == "ONLINE" {
			pools = append(pools, name)
		}
	}
	sort.Strings(pools[firstZFS:])
	return pools
}

func bridges() []string {
	out := []string{}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Name == bridge || strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "br-") || strings.HasPrefix(i.Name, "incusbr") {
			continue
		}
		if _, err := os.Stat("/sys/class/net/" + i.Name + "/bridge"); err == nil {
			out = append(out, i.Name)
		}
	}
	return out
}
func overlaps() bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return true
	}
	for _, a := range addrs {
		if p, e := netip.ParsePrefix(a.String()); e == nil && p.Overlaps(subnet) {
			return true
		}
	}
	return false
}

// Fremde Gäste im Projekt belegen ebenfalls Adressen. Nur eigene Gäste
// dürfen in der Oberfläche erscheinen oder ein Aktionsziel werden.
func (s *Service) projectInstances(ctx context.Context) ([]instance, error) {
	var all []instance
	if err := s.get(ctx, scoped("/instances?recursion=2"), &all); err != nil {
		return nil, err
	}
	if all == nil {
		return nil, errors.New("Incus hat keine Instanzliste geliefert")
	}
	return all, nil
}

func (s *Service) instances(ctx context.Context) ([]instance, error) {
	all, err := s.projectInstances(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(i instance) bool { return !i.owned() }), nil
}
func (s *Service) templates(ctx context.Context) (fields, error) {
	var list []struct {
		Fingerprint string
		Aliases     []struct{ Name string }
		Properties  fields
	}
	if err := s.get(ctx, scoped("/images?recursion=1"), &list); err != nil {
		return nil, err
	}
	custom := fields{}
	for _, im := range list {
		for _, a := range im.Aliases {
			if strings.HasPrefix(a.Name, "custom-") && nameRE.MatchString(strings.TrimPrefix(a.Name, "custom-")) && im.Properties[managed] == "true" {
				custom[a.Name] = im.Fingerprint
			}
		}
	}
	return custom, nil
}
func (s *Service) List(ctx context.Context) (List, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out := List{Busy: s.Busy(), Pools: []string{"local"}, Bridges: []string{}, LANs: []LAN{}, Templates: slices.Clone(standard), Containers: []Container{}, Backups: []Backup{}}
	if s.dev {
		out.Reason = "LXC ist im Entwicklungsmodus ausgeschaltet."
		return out, nil
	}
	if err := s.project(ctx, false); err != nil && !errors.Is(err, missing) {
		out.Reason = "Der lokale Incus-Dienst ist nicht erreichbar oder das Projekt „oraos“ ist belegt."
		return out, nil
	} else if err == nil {
		all, err := s.instances(ctx)
		if err != nil {
			return out, err
		}
		out.Containers = s.usage(all, time.Now())
		custom, err := s.templates(ctx)
		if err != nil {
			return out, err
		}
		for id := range custom {
			out.Templates = append(out.Templates, Template{id, strings.TrimPrefix(id, "custom-")})
		}
		sort.Slice(out.Templates[len(standard):], func(i, j int) bool { return out.Templates[len(standard)+i].ID < out.Templates[len(standard)+j].ID })
	}
	out.Available = true
	out.SingleDisk = s.Single.Current()
	out.Pools = s.poolsFor(ctx, out.SingleDisk)
	out.Bridges = bridges()
	out.LANs = hostLANs().choices
	var err error
	out.Backups, err = s.backups()
	return out, err
}

func (q Request) validate(pools, bridges []string, others []instance) error {
	if q.Cores < 1 || q.Cores > 64 || q.Memory < 128 || q.Memory > 131072 {
		return svc.Bad("limits", "Prüfe die Anzahl der Kerne und den Arbeitsspeicher.")
	}
	dirPool := q.Pool == "local" || single.VirtualUUID(q.Pool) != ""
	if !slices.Contains(pools, q.Pool) || (dirPool && q.Disk != 0) || (!dirPool && (q.Disk < 2 || q.Disk > 2048)) {
		return svc.Bad("pool", "Der Speicher oder die Plattengröße ist ungültig.")
	}
	if q.Network == "nat" || strings.HasPrefix(q.Network, lanPrefix) {
		except := ""
		if q.Action == "edit" {
			except = q.Name
		}
		return validateIP(q.Network, q.IP, except, others)
	}
	if !slices.Contains(bridges, q.Network) || q.IP != "" {
		return svc.Bad("bridge", "Wähle eine vorhandene Brücke. Feste Adressen richtest du dort im Container ein.")
	}
	return nil
}
func (s *Service) setup(ctx context.Context, q Request, create bool) error {
	name, driver := "oraos-local", "dir"
	if q.Pool != "local" && single.VirtualUUID(q.Pool) == "" {
		name, driver = "oraos-zfs-"+q.Pool, "zfs"
	}
	ensure := func() error {
		if single.VirtualUUID(q.Pool) != "" {
			return s.ensureSingle(ctx, q.Pool, create)
		}
		return s.ensure(ctx, "storage-pools", name, fields{}, driver, create)
	}
	if create && driver == "zfs" {
		if s.WithPool == nil {
			return errors.New("Speichersperre nicht verfügbar")
		}
		if err := s.WithPool(q.Pool, ensure); err != nil {
			return err
		}
	} else if err := ensure(); err != nil {
		return err
	}
	if q.Network == "nat" || strings.HasPrefix(q.Network, lanPrefix) {
		return s.ensure(ctx, "networks", bridge, fields{"ipv4.address": "10.77.70.1/24", "ipv4.nat": "true", "ipv6.address": "none"}, "", true)
	}
	return nil
}

func (q Request) spec(config fields, dev devices) object {
	config[managed] = "true"
	config["security.privileged"] = "false"
	config["security.nesting"] = "false"
	config["security.idmap.isolated"] = "true"
	config["limits.cpu"] = strconv.Itoa(q.Cores)
	config["limits.memory"] = fmt.Sprintf("%dMiB", q.Memory)
	config["limits.processes"] = "2048"
	config["boot.autostart"] = strconv.FormatBool(q.Auto)
	config["user.oraos.daily"] = strconv.FormatBool(q.Daily)
	config["user.oraos.template"] = q.Template
	d := fields{"type": "disk", "path": "/", "pool": "oraos-local"}
	if uuid := single.VirtualUUID(q.Pool); uuid != "" {
		d["pool"] = singlePrefix + uuid
	} else if q.Pool != "local" {
		d["pool"] = "oraos-zfs-" + q.Pool
		d["size"] = fmt.Sprintf("%dGiB", q.Disk)
	}
	n := fields{"type": "nic", "name": "eth0"}
	clearLAN(dev, config)
	if q.Network == "nat" || strings.HasPrefix(q.Network, lanPrefix) {
		n["network"] = bridge
		if q.Network != "nat" {
			dev["lan0"] = q.lanDevice()
		} else if q.IP != "" {
			n["ipv4.address"] = q.IP
		}
	} else {
		n["nictype"] = "bridged"
		n["parent"] = q.Network
	}
	dev["eth0"] = n
	dev["root"] = d
	return object{"config": config, "devices": dev, "profiles": []string{}}
}

func (s *Service) audit(ctx context.Context, a plans.Actor, q Request, event string) error {
	return svc.Audit(ctx, s.store, s.log, a, "lxc."+q.Action, event, fields{"name": q.Name, "target": q.Target})
}
