// Package lxc verwaltet unprivilegierte Systemcontainer in einem eigenen
// Incus-Projekt. Es öffnet keinen Netzwerkzugang zum Incus-Daemon.
package lxc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"oraos/internal/svc"
)

const (
	endpoint = "http://unix.socket/1.0"
	project  = "oraos"
	owner    = "oraOS LXC (verwaltet)"
	managed  = "user.oraos.managed"
)

type object = map[string]any
type fields = map[string]string
type devices = map[string]fields

type client struct{ http *http.Client }

func localClient() client {
	return client{&http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "unix", "/var/lib/incus/unix.socket")
		}, IdleConnTimeout: 60 * time.Second, MaxIdleConnsPerHost: 4,
	}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func scoped(path string) string {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + "project=" + project
}

type reply struct {
	Type      string          `json:"type"`
	Metadata  json.RawMessage `json:"metadata"`
	Error     string          `json:"error"`
	Operation string          `json:"operation"`
}

var operationPath = regexp.MustCompile(`^/1\.0/operations/[a-fA-F0-9-]{36}$`)

func (r reply) path() (string, error) {
	op, err := url.Parse(r.Operation)
	if err != nil || !operationPath.MatchString(op.Path) {
		return "", errors.New("ungültige Incus-Operation")
	}
	return strings.TrimPrefix(op.Path, "/1.0"), nil
}

var missing = errors.New("Incus-Objekt fehlt")

func response(resp *http.Response) (reply, error) {
	defer resp.Body.Close()
	var r reply
	if resp.StatusCode == 404 {
		return r, missing
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&r); err != nil {
		return r, err
	}
	if resp.StatusCode >= 300 || r.Type == "error" {
		return r, fmt.Errorf("Incus %d: %s", resp.StatusCode, r.Error)
	}
	if r.Type != "sync" && r.Type != "async" {
		return r, errors.New("unerwartete Incus-Antwort")
	}
	return r, nil
}

func (c client) send(ctx context.Context, method, path string, body any) (reply, error) {
	var data io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return reply{}, err
		}
		data = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint+path, data)
	if err != nil {
		return reply{}, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return reply{}, err
	}
	return response(resp)
}

func (c client) get(ctx context.Context, path string, out any) error {
	r, err := c.send(ctx, "GET", path, nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(r.Metadata, out)
}

func (c client) wait(ctx context.Context, r reply) error {
	if r.Type != "async" {
		return nil
	}
	path, err := r.path()
	if err != nil {
		return err
	}
	var op struct {
		Code int    `json:"status_code"`
		Err  string `json:"err"`
	}
	// Operationen für Pools/Bridges laufen im Standardprojekt.
	u, _ := url.Parse(r.Operation)
	path += "/wait?timeout=-1"
	if u.Query().Get("project") == project {
		path = scoped(path)
	}
	if err = c.get(ctx, path, &op); err != nil {
		return err
	}
	if op.Code != 200 {
		return fmt.Errorf("Incus-Operation %d: %s", op.Code, op.Err)
	}
	return nil
}

func (c client) change(ctx context.Context, method, path string, body any) error {
	r, err := c.send(ctx, method, path, body)
	if err != nil {
		return err
	}
	return c.wait(ctx, r)
}

type resource struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Driver      string `json:"driver"`
	Config      fields `json:"config"`
}

func (c client) ensure(ctx context.Context, kind, name string, config fields, driver string, create bool) error {
	var res resource
	path := "/" + kind
	err := c.get(ctx, path+"/"+name, &res)
	if errors.Is(err, missing) && create {
		body := object{"name": name, "description": owner, "config": config}
		if driver != "" {
			body["driver"] = driver
		}
		if kind == "networks" {
			if overlaps() {
				return svc.Conflict("nat_conflict", "Das Netz 10.77.70.0/24 ist belegt. Wähle eine vorhandene Netzwerkbrücke.")
			}
			body["type"] = "bridge"
		}
		if driver == "zfs" {
			// Nie ein existierendes Dataset als Incus-Quelle übernehmen.
			config["source"] = strings.TrimPrefix(name, "oraos-zfs-") + "/oraos-lxc-" + token()
		}
		return c.change(ctx, "POST", path, body)
	}
	if err != nil {
		return err
	}
	if res.Description != owner || res.Driver != driver ||
		(driver == "zfs" && !validSource(name, res.Config["source"])) {
		return svc.Conflict("lxc_conflict", "Die Incus-Ressource „"+name+"“ gehört nicht zu oraOS.")
	}
	for k, v := range config {
		if res.Config[k] != v && !(res.Config[k] == "" && v == "false") {
			return svc.Conflict("lxc_config", "Die Einstellungen der Incus-Ressource „"+name+"“ haben sich geändert.")
		}
	}
	return nil
}

func validSource(name, source string) bool {
	suffix, found := strings.CutPrefix(source, strings.TrimPrefix(name, "oraos-zfs-")+"/oraos-lxc-")
	return found && idRE.MatchString(suffix)
}

func (c client) project(ctx context.Context, create bool) error {
	return c.ensure(ctx, "projects", project, fields{"features.images": "true", "features.profiles": "true", "features.storage.volumes": "true", "features.networks": "false"}, "", create)
}
