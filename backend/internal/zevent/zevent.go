// Package zevent reicht Ereignisse des ZFS-Ereignisdienstes (ZED) an orad
// weiter. Ein kleines zedlet ruft „orad zevent“ auf; das liest die
// ZEVENT_*-Umgebungsvariablen und schickt sie als JSON über einen
// Unix-Socket (nur root, 0600) an den laufenden Dienst. Der übersetzt sie in
// verständliche Meldungen (z. B. „Eine Festplatte ist ausgefallen“).
package zevent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultSocket liegt im RuntimeDirectory von orad.
const DefaultSocket = "/run/oraos/events.sock"

// maxEvent begrenzt ein Ereignis auf 4 KiB.
const maxEvent = 4096

// Event enthält die für oraOS relevanten Felder eines ZED-Ereignisses.
type Event struct {
	Class     string `json:"class"`              // z. B. ereport.fs.zfs.checksum
	Subclass  string `json:"subclass"`           // z. B. statechange, scrub_finish
	Pool      string `json:"pool,omitempty"`     // Poolname
	VdevPath  string `json:"vdevPath,omitempty"` // /dev/disk/by-id/...
	VdevState string `json:"vdevState,omitempty"`
	PoolState string `json:"poolState,omitempty"`
}

// FromEnv liest ein Ereignis aus den ZEVENT_*-Variablen.
func FromEnv(getenv func(string) string) Event {
	return Event{
		Class:     getenv("ZEVENT_CLASS"),
		Subclass:  getenv("ZEVENT_SUBCLASS"),
		Pool:      getenv("ZEVENT_POOL"),
		VdevPath:  getenv("ZEVENT_VDEV_PATH"),
		VdevState: getenv("ZEVENT_VDEV_STATE_STR"),
		PoolState: getenv("ZEVENT_POOL_STATE_STR"),
	}.clean()
}

func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if len(s) > n {
		s = s[:n]
	}
	return s
}

func (e Event) clean() Event {
	e.Class = clip(e.Class, 128)
	e.Subclass = clip(e.Subclass, 64)
	e.Pool = clip(e.Pool, 255)
	e.VdevPath = clip(e.VdevPath, 512)
	e.VdevState = strings.ToUpper(clip(e.VdevState, 32))
	e.PoolState = strings.ToUpper(clip(e.PoolState, 32))
	if e.Subclass == "" {
		if i := strings.LastIndexByte(e.Class, '.'); i >= 0 {
			e.Subclass = e.Class[i+1:]
		}
	}
	return e
}

// Send schickt ein Ereignis an den laufenden Dienst.
func Send(ctx context.Context, socket string, e Event) error {
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	return json.NewEncoder(conn).Encode(e)
}

// Notifier nimmt Meldungen entgegen (notify.Service).
type Notifier interface {
	Notify(ctx context.Context, level, title, msg, source string)
}

// Publisher verteilt Ereignisse an die Oberfläche (WebSocket).
type Publisher interface {
	Publish(kind string, data any)
}

// Listener nimmt Ereignisse am Socket entgegen.
type Listener struct {
	Path       string
	Notify     Notifier
	Events     Publisher
	Log        *slog.Logger
	OnTopology func() // Pool oder Datengeräte können sich geändert haben
}

func (l *Listener) log() *slog.Logger {
	if l.Log == nil {
		return slog.Default()
	}
	return l.Log
}

// Serve lauscht, bis ctx endet.
func (l *Listener) Serve(ctx context.Context) error {
	path := l.Path
	if path == "" {
		path = DefaultSocket
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	// Alter Socket von einem früheren Lauf.
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSocket != 0 {
		_ = os.Remove(path)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return err
	}
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			l.log().Warn("ZFS-Ereignis: Verbindung fehlgeschlagen", "err", err)
			continue
		}
		go l.handle(ctx, conn)
	}
}

func (l *Listener) handle(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	b, err := io.ReadAll(io.LimitReader(conn, maxEvent+1))
	if err != nil || len(b) > maxEvent {
		l.log().Warn("ZFS-Ereignis verworfen", "bytes", len(b), "err", err)
		return
	}
	var e Event
	if err := json.Unmarshal(b, &e); err != nil {
		l.log().Warn("ZFS-Ereignis unlesbar", "err", err)
		return
	}
	l.Handle(ctx, e.clean())
}

// Handle übersetzt ein Ereignis in Meldung und Oberflächen-Ereignis.
func (l *Listener) Handle(ctx context.Context, e Event) {
	l.log().Debug("ZFS-Ereignis", "class", e.Class, "pool", e.Pool, "vdev", e.VdevPath, "state", e.VdevState)
	switch e.Subclass {
	case "pool_create", "pool_import", "pool_export", "pool_destroy", "config_sync", "statechange",
		"vdev_add", "vdev_remove", "vdev_attach", "vdev_detach", "vdev_autoexpand", "resilver_finish":
		if l.OnTopology != nil {
			l.OnTopology()
		}
	}
	level, title, msg := Describe(e)
	if relevant(e) && l.Events != nil {
		l.Events.Publish("pool.changed", map[string]string{"pool": e.Pool, "event": e.Subclass})
	}
	if title != "" && l.Notify != nil {
		l.Notify.Notify(ctx, level, title, msg, "zfs")
	}
}

func relevant(e Event) bool {
	switch {
	case e.Subclass == "statechange", e.Subclass == "config_sync", e.Subclass == "pool_import",
		e.Subclass == "pool_destroy", e.Subclass == "pool_export", e.Subclass == "vdev_add",
		e.Subclass == "vdev_remove", e.Subclass == "vdev_attach", e.Subclass == "vdev_clear",
		strings.HasPrefix(e.Subclass, "scrub_"), strings.HasPrefix(e.Subclass, "resilver_"):
		return true
	}
	return false
}

func disk(e Event) string {
	if e.VdevPath == "" {
		return "Eine Festplatte"
	}
	return "Die Festplatte „" + filepath.Base(e.VdevPath) + "“"
}

func pool(e Event) string {
	if e.Pool == "" {
		return "einem Speicherbereich"
	}
	return "dem Speicherbereich „" + e.Pool + "“"
}

// Describe liefert Stufe, Titel und Text; leerer Titel = keine Meldung.
func Describe(e Event) (level, title, msg string) {
	switch e.Subclass {
	case "statechange":
		switch e.VdevState {
		case "FAULTED", "REMOVED", "UNAVAIL":
			return "critical", "Eine Festplatte ist ausgefallen",
				fmt.Sprintf("%s in %s ist nicht mehr erreichbar (Zustand: %s). Wenn die anderen Platten laufen, sind deine Daten noch da – tausche die Platte aber bald aus.",
					disk(e), pool(e), e.VdevState)
		case "DEGRADED":
			return "warning", "Eine Festplatte macht Probleme",
				fmt.Sprintf("%s in %s arbeitet nur noch eingeschränkt. Bitte unter „Festplatten“ nachsehen.", disk(e), pool(e))
		}
	case "io", "checksum", "data":
		return "warning", "Lesefehler auf einer Festplatte",
			fmt.Sprintf("%s in %s hat Daten nicht richtig gelesen. ZFS hat sie, wenn möglich, automatisch repariert. Häufen sich solche Meldungen, sollte die Platte getauscht werden.",
				disk(e), pool(e))
	case "scrub_finish":
		return "info", "Prüfung abgeschlossen",
			fmt.Sprintf("Die regelmäßige Prüfung von %s ist fertig. Details stehen unter „Speicher“.", pool(e))
	case "resilver_finish":
		return "info", "Wiederherstellung abgeschlossen",
			fmt.Sprintf("Die Daten in %s sind wieder vollständig auf allen Platten verteilt.", pool(e))
	case "pool_destroy":
		return "warning", "Speicherbereich gelöscht", fmt.Sprintf("Der Speicherbereich „%s“ wurde gelöscht.", e.Pool)
	}
	return "", "", ""
}
