package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/sys/unix"
	"oraos/internal/svc"
)

func (s *Server) terminalReason(r *http.Request) string {
	switch {
	case s.TerminalSocket == "":
		return "Im Entwicklungsmodus ist das Webterminal ausgeschaltet."
	case r.TLS == nil:
		return "Öffne oraOS über HTTPS, um das Terminal zu nutzen."
	}
	fi, err := os.Lstat(s.TerminalSocket)
	if err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm()&0077 != 0 {
		return "Der Terminaldienst ist nicht verfügbar. Prüfe oraos-terminal.socket."
	}
	return ""
}

func (s *Server) handleTerminalStatus(w http.ResponseWriter, r *http.Request) {
	reason := s.terminalReason(r)
	writeJSON(w, http.StatusOK, map[string]any{"available": reason == "", "reason": reason})
}

func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	site := r.Header.Get("Sec-Fetch-Site")
	if r.TLS == nil || r.Header.Get("Origin") != "https://"+r.Host || (site != "" && site != "same-origin") {
		writeError(w, http.StatusForbidden, codeCSRF, "Öffne das Terminal direkt in oraOS über HTTPS.")
		return
	}
	if r.Method != "GET" || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		writeError(w, http.StatusBadRequest, codeBadRequest, "Das Terminal braucht eine WebSocket-Verbindung.")
		return
	}
	if reason := s.terminalReason(r); reason != "" {
		writeError(w, http.StatusServiceUnavailable, "terminal_unavailable", reason)
		return
	}
	name, _ := cookieNames(r)
	cookie, err := r.Cookie(name)
	if err != nil {
		unavailable(w)
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	a := actorOf(r)
	audit := func(event string) error {
		return svc.Audit(context.WithoutCancel(r.Context()), s.Store, s.log, a, "terminal.connect", event, nil)
	}
	if audit("started") != nil {
		return
	}
	master, err := receiveTerminal(r.Context(), s.TerminalSocket)
	if err != nil {
		_ = audit("failed")
		return
	}
	defer audit("done")
	valid := func(ctx context.Context) bool {
		session, err := s.Auth.Authenticate(ctx, cookie.Value)
		return err == nil && session.ID == a.SessionID && session.User.IsAdmin()
	}
	serveTerminal(r.Context(), c, master, valid, 10*time.Second, 15*time.Minute)
}

// Nur vom lokalen systemd-Socket einen PTY-Master übernehmen. Nicht
// blockierendes I/O lässt sich bei Sitzungsende mit Close abbrechen.
func receiveTerminal(ctx context.Context, path string) (*os.File, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unixpacket", path)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	var tag [1]byte
	oob := make([]byte, unix.CmsgSpace(4))
	n, size, flags, _, err := conn.(*net.UnixConn).ReadMsgUnix(tag[:], oob)
	if err != nil {
		return nil, err
	}
	msgs, err := unix.ParseSocketControlMessage(oob[:size])
	if err != nil || len(msgs) != 1 {
		return nil, errors.New("Terminal nicht übergeben")
	}
	fds, err := unix.ParseUnixRights(&msgs[0])
	if err != nil || len(fds) != 1 || n != 1 || tag[0] != 'T' || flags&(unix.MSG_CTRUNC|unix.MSG_TRUNC) != 0 {
		for _, fd := range fds {
			unix.Close(fd)
		}
		return nil, errors.New("Ungültige Terminalübergabe")
	}
	fd := fds[0]
	if err := unix.SetNonblock(fd, true); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), "terminal"), nil
}

func resizeTerminal(m *os.File, b []byte) error {
	var size struct{ Cols, Rows int }
	if len(b) > 100 || json.Unmarshal(b, &size) != nil || size.Cols < 2 || size.Cols > 500 || size.Rows < 2 || size.Rows > 200 {
		return errors.New("Ungültige Terminalgröße")
	}
	sc, err := m.SyscallConn()
	if err != nil {
		return err
	}
	var ioctlErr error
	err = sc.Control(func(fd uintptr) {
		ioctlErr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(size.Rows), Col: uint16(size.Cols)})
	})
	return errors.Join(err, ioctlErr)
}

// Der WebSocket transportiert TTY-Bytes, Fenstergröße und Quittungen. Keine
// Eingaben, Passwörter oder Ausgaben in Fehlertexte oder Audit übernehmen.
func serveTerminal(parent context.Context, c *websocket.Conn, m *os.File, valid func(context.Context) bool, check, idle time.Duration) {
	serveTTY(parent, c, m, func(_ context.Context, b []byte) error { return resizeTerminal(m, b) }, valid, check, idle)
}

func serveTTY(parent context.Context, c *websocket.Conn, m io.ReadWriteCloser, resize func(context.Context, []byte) error, valid func(context.Context) bool, check, idle time.Duration) {
	ctx, cancel := context.WithCancel(parent)
	c.SetReadLimit(128 << 10)
	tick := time.NewTicker(check)
	defer tick.Stop()
	timer := time.NewTimer(idle)
	defer timer.Stop()
	var wg sync.WaitGroup
	defer func() {
		cancel()
		m.Close()
		c.CloseNow()
		wg.Wait()
	}()
	// Höchstens 16 Blöcke (512 KiB) gleichzeitig im Browser aufstauen.
	// Bei langsamer Anzeige bremst der PTY das Programm im Terminal.
	pending := make(chan struct{}, 16)
	// Ein langsames Programm kann das Schreiben auf den PTY blockieren.
	// Pongs und Quittungen müssen trotzdem beim WebSocket ankommen, sonst
	// warten Leser und Schreiber bei großen Einfügungen aufeinander.
	input := make(chan []byte, 64)
	wg.Add(3)
	go func() {
		defer wg.Done()
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case b := <-input:
				if _, err := m.Write(b); err != nil {
					return
				}
			}
		}
	}()
	go func() {
		defer wg.Done()
		defer cancel()
		buf := make([]byte, 32<<10)
		for {
			n, err := m.Read(buf)
			if n > 0 {
				select {
				case pending <- struct{}{}:
				case <-ctx.Done():
					return
				}
				if c.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		defer cancel()
		for {
			t, b, err := c.Read(ctx)
			if err != nil {
				return
			}
			if t == websocket.MessageText {
				if string(b) == "ack" {
					select {
					case <-pending:
						continue
					default:
						return
					}
				}
				if resize(ctx, b) != nil {
					return
				}
			} else if len(b) > 0 {
				select {
				case input <- b:
					timer.Reset(idle)
				default:
					// Keinen unbegrenzten Rückstau von Eingaben zulassen.
					return
				}
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			return
		case <-tick.C:
			pctx, stop := context.WithTimeout(ctx, 5*time.Second)
			ok := valid(pctx) && c.Ping(pctx) == nil
			stop()
			if !ok {
				return
			}
		}
	}
}
