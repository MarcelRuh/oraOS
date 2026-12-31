package lxc

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"oraos/internal/notify"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

type approval struct {
	token    string
	request  Request
	identity string
	expires  time.Time
}
type Result struct {
	OK      bool   `json:"ok"`
	Confirm string `json:"confirm,omitempty"`
	Warning string `json:"warning,omitempty"`
}

var warnings = fields{
	"force":           "Sofort ausschalten. Nicht gespeicherte Daten im Container können verloren gehen.",
	"delete":          "Container einschließlich seiner Daten und Schnappschüsse endgültig löschen.",
	"rollback":        "Alle Änderungen seit diesem Schnappschuss einschließlich der Einstellungen gehen verloren.",
	"delete-snapshot": "Diesen Schnappschuss endgültig löschen.",
	"delete-template": "Diese eigene Vorlage endgültig löschen.",
	"delete-backup":   "Diese Sicherung endgültig löschen.",
}

func invalid() error { return svc.Bad("lxc_request", "Prüfe den Namen und die gewählte Aktion.") }
func absent() error {
	return svc.NotFound("lxc_missing", "Das gewählte Objekt existiert nicht mehr. Aktualisiere die Übersicht.")
}

func (s *Service) confirm(q Request, session int64, id string) (Result, error) {
	warning := warnings[q.Action]
	if warning == "" {
		if q.Preview || q.Confirm != "" {
			return Result{}, invalid()
		}
		return Result{OK: true}, nil
	}
	now := time.Now()
	for k, v := range s.plans {
		if !v.expires.After(now) {
			delete(s.plans, k)
		}
	}
	if q.Preview {
		q.Preview = false
		key := token()
		s.plans[session] = approval{key, q, id, now.Add(3 * time.Minute)}
		return Result{Confirm: key, Warning: warning}, nil
	}
	p, ok := s.plans[session]
	delete(s.plans, session)
	key := q.Confirm
	q.Confirm = ""
	if !ok || p.identity != id || p.token != key || p.request != q {
		return Result{}, svc.Conflict("lxc_preview", "Die Vorschau ist nicht mehr gültig. Prüfe die Aktion erneut.")
	}
	return Result{OK: true}, nil
}

func (s *Service) Action(ctx context.Context, a plans.Actor, q Request) (Result, error) {
	if s.dev {
		return Result{}, svc.Unavailable("lxc_offline", "LXC ist im Entwicklungsmodus ausgeschaltet.", nil)
	}
	if !s.busy.CompareAndSwap(false, true) {
		return Result{}, svc.Conflict("lxc_busy", "Eine andere Container-Aktion läuft noch.")
	}
	defer s.busy.Store(false)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Hour)
	defer cancel()
	id, apply, err := s.prepare(ctx, q)
	if err != nil {
		return Result{}, actionError(err)
	}
	result, err := s.confirm(q, a.SessionID, id)
	if err != nil || !result.OK {
		return result, err
	}
	if err = s.audit(ctx, a, q, "started"); err != nil {
		return Result{}, err
	}
	if err = apply(); err != nil {
		_ = s.audit(context.WithoutCancel(ctx), a, q, "failed")
		return Result{}, actionError(err)
	}
	_ = s.audit(context.WithoutCancel(ctx), a, q, "done")
	return result, nil
}

func actionError(err error) error {
	var e *svc.Error
	if errors.As(err, &e) {
		return err
	}
	if errors.Is(err, missing) {
		return absent()
	}
	if strings.Contains(err.Error(), "in use on parent network") {
		return svc.Conflict("ip", "Diese IP-Adresse ist im Heimnetz bereits belegt. Wähle unter „Bearbeiten“ eine freie Adresse.")
	}
	return svc.Unavailable("lxc_failed", "Incus konnte die Aktion nicht abschließen. Prüfe Speicher, Netzwerk und das Systemprotokoll.", err)
}

func (s *Service) prepare(ctx context.Context, q Request) (string, func() error, error) {
	if q.Action == "delete-backup" || q.Action == "restore" {
		return s.prepareBackup(ctx, q)
	}
	if q.Action == "delete-template" {
		if !strings.HasPrefix(q.Name, "custom-") || !nameRE.MatchString(strings.TrimPrefix(q.Name, "custom-")) {
			return "", nil, invalid()
		}
		if err := s.project(ctx, false); err != nil {
			return "", nil, err
		}
		list, err := s.templates(ctx)
		if err != nil {
			return "", nil, err
		}
		fp := list[q.Name]
		if fp == "" {
			return "", nil, absent()
		}
		return fp, func() error { return s.change(ctx, "DELETE", scoped("/images/"+fp), nil) }, nil
	}
	if !nameRE.MatchString(q.Name) {
		return "", nil, invalid()
	}
	if q.Action == "create" {
		if !slices.ContainsFunc(standard, func(t Template) bool { return t.ID == q.Template }) &&
			!(strings.HasPrefix(q.Template, "custom-") && nameRE.MatchString(strings.TrimPrefix(q.Template, "custom-"))) {
			return "", nil, invalid()
		}
		var others []instance
		if q.IP != "" {
			if err := s.project(ctx, false); err == nil {
				others, err = s.projectInstances(ctx)
				if err != nil {
					return "", nil, err
				}
			} else if !errors.Is(err, missing) {
				return "", nil, err
			}
		}
		if err := q.validate(s.pools(ctx), bridges(), others); err != nil {
			return "", nil, err
		}
		// Bei einer belegten LAN-IP noch kein Projekt und keinen ZFS-Speicher anlegen.
		if strings.HasPrefix(q.Network, lanPrefix) {
			if err := s.checkUse(ctx, q.Network, q.IP, instance{}); err != nil {
				return "", nil, err
			}
		}
		return "", func() error {
			if err := s.project(ctx, true); err != nil {
				return err
			}
			src := object{"type": "image"}
			if alias := images[q.Template]; alias != "" {
				src["mode"] = "pull"
				src["server"] = "https://images.linuxcontainers.org"
				src["protocol"] = "simplestreams"
				src["alias"] = alias
			} else {
				list, err := s.templates(ctx)
				if err != nil {
					return err
				}
				if list[q.Template] == "" {
					return absent()
				}
				src["fingerprint"] = list[q.Template]
			}
			if err := s.setup(ctx, q, true); err != nil {
				return err
			}
			// DHCP-Zuteilungen sind erst nach Einrichtung der Brücke abrufbar.
			if q.Network == "nat" {
				if err := s.checkUse(ctx, q.Network, q.IP, instance{}); err != nil {
					return err
				}
			}
			body := q.spec(fields{}, devices{})
			body["name"] = q.Name
			body["type"] = "container"
			body["source"] = src
			return s.change(ctx, "POST", scoped("/instances"), body)
		}, nil
	}
	if err := s.project(ctx, false); err != nil {
		return "", nil, err
	}
	all, err := s.projectInstances(ctx)
	if err != nil {
		return "", nil, err
	}
	i := slices.IndexFunc(all, func(x instance) bool { return x.Name == q.Name && x.owned() })
	if i < 0 {
		return "", nil, absent()
	}
	x := all[i]
	if id := singleID(x.Devices["root"]["pool"]); id != "" && q.Action != "force" && q.Action != "stop" {
		if err := s.ensureSingle(ctx, id, false); err != nil {
			return "", nil, err
		}
	}
	if q.Action != "backup" {
		want := "Stopped"
		switch q.Action {
		case "force", "restart", "stop":
			want = "Running"
		}
		if x.Status != want {
			return "", nil, svc.Conflict("lxc_state", "Der Container ist nicht im passenden Zustand. Aktualisiere die Übersicht.")
		}
	}
	path := "/instances/" + q.Name
	id := x.Created + x.Config["volatile.uuid"]
	change := func(method, path string, body any) (string, func() error, error) {
		return id, func() error { return s.change(ctx, method, scoped(path), body) }, nil
	}
	switch q.Action {
	case "start", "stop", "restart", "force":
		action := q.Action
		if action == "start" || action == "restart" {
			if err := s.checkStoredIP(ctx, x, x, all, false); err != nil {
				return "", nil, err
			}
		}
		if action == "force" {
			action = "stop"
		}
		return change("PUT", path+"/state", object{"action": action, "timeout": 60, "force": q.Action == "force"})
	case "delete":
		return change("DELETE", path, nil)
	case "edit":
		v := x.view()
		q.Template = v.Template
		q.Pool = v.Pool
		if err := q.validate(s.pools(ctx), bridges(), all); err != nil {
			return "", nil, err
		}
		if q.Disk < v.Disk {
			return "", nil, svc.Bad("disk", "Der Speicher lässt sich nur vergrößern.")
		}
		return id, func() error {
			if err := s.setup(ctx, q, false); err != nil {
				return err
			}
			if err := s.checkUse(ctx, q.Network, q.IP, x); err != nil {
				return err
			}
			return s.change(ctx, "PUT", scoped(path), q.spec(x.Config, x.Devices))
		}, nil
	case "backup":
		return id, func() error {
			err := s.backup(ctx, x, false)
			notify.ManualBackup(ctx, s.Notify, "LXC-Sicherung", err)
			return err
		}, nil
	}
	if !nameRE.MatchString(q.Target) {
		return "", nil, invalid()
	}
	switch q.Action {
	case "snapshot":
		return change("POST", path+"/snapshots", object{"name": q.Target})
	case "rollback", "delete-snapshot":
		i := slices.IndexFunc(x.Snapshots, func(sn struct {
			Name    string
			Created string `json:"created_at"`
		}) bool {
			return sn.Name == q.Target
		})
		if i < 0 {
			return "", nil, absent()
		}
		id += x.Snapshots[i].Created
		if q.Action == "delete-snapshot" {
			return change("DELETE", path+"/snapshots/"+q.Target, nil)
		}
		// Ein Schnappschuss kann eine inzwischen anderweitig vergebene IP enthalten.
		var snap instance
		if err := s.get(ctx, scoped(path+"/snapshots/"+q.Target), &snap); err != nil {
			return "", nil, err
		}
		if err := s.checkStoredIP(ctx, snap, x, all, true); err != nil {
			return "", nil, err
		}
		return change("PUT", path, object{"restore": q.Target})
	case "clone":
		// Incus ergänzt beim Kopieren fehlende Geräte aus der Quelle.
		// Das LAN-Gerät deshalb im selben Auftrag ausdrücklich ausschließen.
		_, hadLAN := x.Devices["lan0"]
		resetNetwork(x.Devices, x.Config)
		if hadLAN {
			x.Devices["lan0"] = fields{"type": "none"}
		}
		return change("POST", "/instances", object{"name": q.Target, "type": "container", "profiles": []string{}, "config": fields{"boot.autostart": "false", "user.oraos.daily": "false"}, "devices": x.Devices,
			"source": object{"type": "copy", "source": x.Name, "project": project, "instance_only": true}})
	case "publish":
		return change("POST", "/images", object{"aliases": []fields{{"name": "custom-" + q.Target}}, "properties": fields{managed: "true"}, "source": fields{"type": "instance", "name": x.Name}, "public": false})
	}
	return "", nil, invalid()
}

func clearLAN(dev devices, c fields) {
	delete(dev, "lan0")
	for k := range c {
		if strings.HasPrefix(k, "volatile.lan0.") {
			delete(c, k)
		}
	}
}

func resetNetwork(dev devices, c fields) {
	clearLAN(dev, c)
	delete(dev["eth0"], "ipv4.address")
	delete(dev["eth0"], "hwaddr")
	delete(c, "volatile.eth0.hwaddr")
	c["boot.autostart"] = "false"
	c["user.oraos.daily"] = "false"
}
