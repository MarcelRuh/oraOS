package lxc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/coder/websocket"
)

type Console struct {
	net.Conn
	control *websocket.Conn
	data    *websocket.Conn
}

func (c *Console) Close() error {
	_ = c.control.CloseNow()
	return c.data.CloseNow()
}

func (c *Console) Resize(ctx context.Context, b []byte) error {
	var size struct{ Cols, Rows int }
	if len(b) > 100 || json.Unmarshal(b, &size) != nil || size.Cols < 2 || size.Cols > 500 || size.Rows < 2 || size.Rows > 200 {
		return errors.New("ungültige Terminalgröße")
	}
	msg, _ := json.Marshal(object{"command": "window-resize", "args": fields{"width": strconv.Itoa(size.Cols), "height": strconv.Itoa(size.Rows)}})
	return c.control.Write(ctx, websocket.MessageText, msg)
}

// Die Anmeldung läuft ausschließlich im Container. Weder Befehl noch
// Argumente, Zielprojekt oder Pfad lassen sich vom Browser vorgeben.
func (s *Service) Console(ctx context.Context, name string) (*Console, error) {
	if s.dev || !nameRE.MatchString(name) {
		return nil, invalid()
	}
	connect, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := s.project(connect, false); err != nil {
		return nil, err
	}
	var x instance
	path := "/instances/" + name
	if err := s.get(connect, scoped(path), &x); err != nil {
		return nil, err
	}
	if !x.owned() || x.Status != "Running" {
		return nil, absent()
	}
	r, err := s.send(connect, "POST", scoped(path+"/exec"), object{"command": []string{"/bin/login", "-f", "root"}, "interactive": true, "wait-for-websocket": true, "width": 100, "height": 30, "environment": fields{"TERM": "xterm-256color"}})
	if err != nil {
		return nil, err
	}
	op, err := r.path()
	if err != nil {
		return nil, err
	}
	var data struct{ Metadata struct{ FDs fields } }
	if json.Unmarshal(r.Metadata, &data) != nil || data.Metadata.FDs["0"] == "" || data.Metadata.FDs["control"] == "" {
		return nil, errors.New("Incus-Terminal ist nicht verbunden")
	}
	open := func(fd string) (*websocket.Conn, error) {
		addr := "ws://unix.socket/1.0" + scoped(op+"/websocket?secret="+url.QueryEscape(data.Metadata.FDs[fd]))
		c, _, e := websocket.Dial(connect, addr, &websocket.DialOptions{HTTPClient: s.http})
		if e != nil {
			return nil, errors.New("Incus-Terminal konnte nicht verbunden werden")
		}
		return c, nil
	}
	control, err := open("control")
	if err != nil {
		return nil, err
	}
	control.CloseRead(ctx)
	raw, err := open("0")
	if err != nil {
		control.CloseNow()
		return nil, err
	}
	return &Console{websocket.NetConn(ctx, raw, websocket.MessageBinary), control, raw}, nil
}
