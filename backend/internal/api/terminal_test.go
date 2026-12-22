package api

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/sys/unix"
)

func TestTerminalAccess(t *testing.T) {
	e := newEnv(t)
	const path = "/api/v1/terminal"
	e.call("GET", path, nil, 401, nil)
	e.call("GET", path+"/status", nil, 401, nil)
	e.setup()
	var status struct {
		Available bool
		Reason    string
	}
	e.call("GET", path+"/status", nil, 200, &status)
	if status.Available || status.Reason == "" {
		t.Fatal("Terminal ohne Dienst freigegeben")
	}
	e.call("GET", path, nil, 403, nil, hdr("Origin", e.ts.URL))
	for _, tc := range []struct {
		origin, site string
		want         int
	}{
		{"", "", 403},
		{"https://fremd.invalid", "", 403},
		{"https://ora.test", "cross-site", 403},
		{"https://ora.test", "same-origin", 503},
	} {
		r := httptest.NewRequest("GET", "https://ora.test"+path, nil)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Sec-Fetch-Site", tc.site)
		r.Header.Set("Upgrade", "websocket")
		w := httptest.NewRecorder()
		e.srv.handleTerminal(w, r)
		if w.Code != tc.want {
			t.Errorf("%+v: %d", tc, w.Code)
		}
	}
}

func TestReceiveTerminal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.sock")
	l, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: path, Net: "unixpacket"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	sent := make(chan error, 1)
	go func() {
		c, err := l.AcceptUnix()
		if err == nil {
			defer c.Close()
			_, _, err = c.WriteMsgUnix([]byte{'T'}, unix.UnixRights(int(m.Fd())), nil)
		}
		sent <- err
	}()
	f, err := receiveTerminal(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{"", `{"cols":0,"rows":24}`, `{"cols":120,"rows":201}`, `{"cols":501,"rows":24}`} {
		if resizeTerminal(f, []byte(b)) == nil {
			t.Errorf("Akzeptiert: %q", b)
		}
	}
	if err := resizeTerminal(f, []byte("{\"cols\":101,\"rows\":35}")); err != nil {
		t.Fatal(err)
	}
	actual, err := unix.IoctlGetWinsize(int(m.Fd()), unix.TIOCGWINSZ)
	if err != nil || actual.Col != 101 || actual.Row != 35 {
		t.Fatalf("Fenstergröße: %+v %v", actual, err)
	}
}

// Eine lokale Socket-Verbindung vertritt den PTY. Kein echtes Konto und
// kein Anmeldeprozess sind für die WebSocket-Tests erforderlich.
func TestTerminalStream(t *testing.T) {
	for _, tc := range []string{"Abmelden", "Leerlauf", "Trennen", "Textnachricht", "Ausgabefenster", "Abbruch bei voller Ausgabe"} {
		t.Run(tc, func(t *testing.T) {
			pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			m, peer := os.NewFile(uintptr(pair[0]), "master"), os.NewFile(uintptr(pair[1]), "peer")
			defer peer.Close()
			defer m.Close()
			if err := unix.SetsockoptInt(pair[0], unix.SOL_SOCKET, unix.SO_SNDBUF, 4096); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			if err := peer.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			check, idle := time.Minute, time.Minute
			if tc == "Abmelden" {
				check = 20 * time.Millisecond
			}
			if tc == "Leerlauf" {
				idle = 40 * time.Millisecond
			}
			done := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(done)
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				serveTerminal(r.Context(), c, m, func(context.Context) bool { return false }, check, idle)
			}))
			defer srv.Close()
			c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseNow()
			switch tc {
			case "Trennen":
				if err := c.Write(ctx, websocket.MessageBinary, []byte("hi")); err != nil {
					t.Fatal(err)
				}
				var buf [2]byte
				if _, err := io.ReadFull(peer, buf[:]); err != nil || string(buf[:]) != "hi" {
					t.Fatalf("Eingabe: %q %v", buf, err)
				}
				if _, err := peer.Write([]byte("ok")); err != nil {
					t.Fatal(err)
				}
				typ, b, err := c.Read(ctx)
				if err != nil || typ != websocket.MessageBinary || string(b) != "ok" {
					t.Fatalf("Ausgabe: %q %v", b, err)
				}
				c.CloseNow()
			case "Ausgabefenster", "Abbruch bei voller Ausgabe":
				// Die Gegenseite liest die Einfügung nicht. Dennoch muss
				// die Quittung unten den nächsten Ausgabeblock freigeben.
				if err := c.Write(ctx, websocket.MessageBinary, make([]byte, 96<<10)); err != nil {
					t.Fatal(err)
				}
				// Ein Block pro Runde. Ohne Quittung darf Block 17 nicht ankommen.
				for i := 0; i < 16; i++ {
					if _, err := peer.Write([]byte{byte(i)}); err != nil {
						t.Fatal(err)
					}
					if _, b, err := c.Read(ctx); err != nil || len(b) != 1 || b[0] != byte(i) {
						t.Fatalf("Block %d: %v %v", i, b, err)
					}
				}
				if _, err := peer.Write([]byte("mehr")); err != nil {
					t.Fatal(err)
				}
				more := make(chan string, 1)
				go func() {
					_, b, _ := c.Read(ctx)
					more <- string(b)
				}()
				select {
				case b := <-more:
					t.Fatalf("Ausgabe trotz fehlender Bestätigung: %q", b)
				case <-time.After(50 * time.Millisecond):
				}
				if tc == "Ausgabefenster" {
					if err := c.Write(ctx, websocket.MessageText, []byte("ack")); err != nil {
						t.Fatal(err)
					}
					if b := <-more; b != "mehr" {
						t.Fatalf("Ausgabe nach Bestätigung: %q", b)
					}
				}
				c.CloseNow()
			case "Textnachricht":
				if err := c.Write(ctx, websocket.MessageText, []byte("kein Format")); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("offene Sitzung")
			}
			if _, err := io.Copy(io.Discard, peer); err != nil {
				t.Fatalf("Terminal nicht geschlossen: %v", err)
			}
		})
	}
}
