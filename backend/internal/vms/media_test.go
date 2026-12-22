package vms

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type mediaTransport func(*http.Request) (*http.Response, error)

func (f mediaTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const windowsURL = "https://software.download.prss.microsoft.com/dbazure/Win11_25H2_German_x64.iso?token=geheim"

func TestISOQuellen(t *testing.T) {
	for _, tc := range []struct {
		profile, source string
		allowed         bool
	}{
		{"custom", "auto", false}, {"debian13", "auto", true}, {"debian13", "auto:en", false},
		{"windows11", "auto", true}, {"windows11", "auto:en", true}, {"windows11", windowsURL, true},
		{"windows11", "http" + strings.TrimPrefix(windowsURL, "https"), false},
		{"windows11", strings.Replace(windowsURL, "prss.", "prss.test.", 1), false},
		{"windows11", strings.Replace(windowsURL, "https://", "https://name:pw@", 1), false},
		{"windows11", strings.Replace(windowsURL, "dbazure", "..", 1), false},
		{"windows11", strings.Replace(windowsURL, "_x64", "_arm64", 1), false},
		{"debian13", windowsURL, false},
	} {
		if got := remoteISO(Config{Template: tc.profile, ISO: tc.source}); got != tc.allowed {
			t.Errorf("%s %s: %v", tc.profile, tc.source, got)
		}
	}
}

func TestDownloadISO(t *testing.T) {
	for _, tc := range []struct{ name, profile, source, fail, code string }{
		{"Debian", "debian13", "auto", "", ""},
		{"Spiegel", "debian13", "auto", "redirect", ""},
		{"Keine andere Debian-Version", "debian13", "auto", "version", "vm_download"},
		{"Windows Deutsch", "windows11", "auto", "", ""},
		{"Windows Englisch", "windows11", "auto:en", "", ""},
		{"Befristeter Link", "windows11", windowsURL, "", ""},
		{"Umleitung zu fremdem Server", "windows11", windowsURL, "redirect", "vm_download"},
		{"Keine Links", "windows11", "auto", "nolink", "vm_download"},
		{"Keine Prüfsumme", "windows11", windowsURL, "nosum", "vm_download"},
		{"Falsche Prüfsumme", "debian13", "auto", "hash", "vm_iso"},
		{"Ungültige ISO", "debian13", "auto", "format", "vm_iso"},
		{"Unvollständig", "debian13", "auto", "partial", "vm_download"},
		{"Kein Platz", "windows11", "auto", "space", "vm_space"},
		{"Abbruch", "debian13", "auto", "cancel", "vm_download"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := make([]byte, 40<<10)
			if tc.fail != "format" {
				copy(data[16*2048+1:], "CD001")
			}
			hash := fmt.Sprintf("%x", sha256.Sum256(data))
			if tc.fail == "hash" {
				data[0]++
			}
			deb := "debian-13.8.0-amd64-netinst.iso"
			client := mediaClient()
			client.Transport = mediaTransport(func(r *http.Request) (*http.Response, error) {
				if err := r.Context().Err(); err != nil {
					return nil, err
				}
				res := &http.Response{StatusCode: 200, Header: make(http.Header)}
				var b []byte
				link := r.URL.String()
				switch {
				case link == debianCD+"SHA256SUMS":
					name := deb
					if tc.fail == "version" {
						name = "debian-14.0.0-amd64-netinst.iso"
					}
					b = []byte(hash + "  " + name + "\n")
				case link == winPage:
					if tc.fail != "nosum" {
						b = []byte(`<option value="3331">Windows 11 x64</option><td>German 64-bit</td><td>` + hash + `</td><td>English 64-bit</td><td>` + hash + `</td>`)
					}
				case strings.HasPrefix(link, winAPI+"getskuinformationbyproductedition?"):
					b = []byte(`"{\"Skus\":[{\"Id\":\"12\",\"Language\":\"German\"},{\"Id\":\"13\",\"Language\":\"English\"}]}"`)
				case strings.HasPrefix(link, winAPI+"GetProductDownloadLinksBySku?"):
					if (tc.source == "auto:en") != (r.URL.Query().Get("SKU") == "13") {
						t.Fatal("Falsche Sprache")
					}
					b = []byte(`{"ProductDownloadOptions":[{"Uri":"` + windowsURL + `"}]}`)
					if tc.fail == "nolink" {
						b = []byte("{}")
					}
				case link == windowsURL || link == debianCD+deb || link == debianMirror+deb:
					if tc.fail == "redirect" && link != debianMirror+deb {
						res.StatusCode = 302
						res.Header.Set("Location", "https://example.invalid/iso")
					} else {
						b = data
					}
				default:
					t.Fatalf("Unerwartete Adresse %s", link)
				}
				res.ContentLength = int64(len(b))
				if tc.fail == "partial" && link == debianCD+deb {
					res.ContentLength++
				}
				res.Body = io.NopCloser(bytes.NewReader(b))
				return res, nil
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.fail == "cancel" {
				cancel()
			}
			room := uint64(len(data))
			if tc.fail == "partial" {
				room++
			}
			if tc.fail == "space" {
				room--
			}
			dest := filepath.Join(t.TempDir(), "boot.iso")
			name, err := downloadISO(ctx, client, Config{Template: tc.profile, ISO: tc.source}, dest, room)
			if tc.code != "" {
				wantCode(t, err, tc.code)
				if strings.Contains(err.Error(), "geheim") {
					t.Fatal("Link im Fehler")
				}
				return
			}
			want := deb
			if tc.profile == "windows11" {
				want = "Win11_25H2_German_x64.iso"
			}
			if err != nil || name != want {
				t.Fatalf("%q %v", name, err)
			}
			saved, err := os.ReadFile(dest)
			if err != nil || !bytes.Equal(saved, data) {
				t.Fatal("Falscher ISO-Inhalt", err)
			}
		})
	}
}

func TestISOStorageAndTimeout(t *testing.T) {
	for _, err := range []error{syscall.ENOSPC, syscall.EDQUOT} {
		wantCode(t, isoWriteError(&os.PathError{Op: "write", Path: "boot.iso", Err: err}), "vm_space")
	}
	// Eine angehaltene Frist wird nur bei Fortschritt neu gestartet.
	timer := time.AfterFunc(time.Hour, func() {})
	defer timer.Stop()
	timer.Stop()
	stream := isoStream{strings.NewReader("a"), timer}
	buf := make([]byte, 1)
	if n, err := stream.Read(buf); n != 1 || err != nil || !timer.Stop() {
		t.Fatal("Daten haben Frist nicht verlängert")
	}
	if _, err := stream.Read(buf); err != io.EOF || timer.Stop() {
		t.Fatal("Frist ohne Fortschritt verlängert")
	}
}

func TestBusyDuringCreate(t *testing.T) {
	s, _, _ := setup(t)
	s.create.Lock()
	busy := s.Busy()
	s.create.Unlock()
	if !busy || s.Busy() {
		t.Fatal("VM-Erstellung für das automatische Update nicht richtig erkannt")
	}
	if !s.create.TryLock() {
		t.Fatal("Statusabfrage hat die VM-Erstellung gesperrt")
	}
	s.create.Unlock()
}
