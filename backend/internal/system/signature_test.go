package system

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
)

var testSigningKey = ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))

func TestSigningKey(t *testing.T) {
	b, err := os.ReadFile("../../../installer/netinstall/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if len(releaseKey()) != ed25519.PublicKeySize || !bytes.Contains(b, releasePEM) || bytes.Equal(releaseKey(), testSigningKey.Public().(ed25519.PublicKey)) {
		t.Fatal("Installationsskript und Updater brauchen denselben gültigen Release-Schlüssel")
	}
}

func TestUnsignedUpdateRejected(t *testing.T) {
	deb := []byte("Paket")
	sums := []byte(fmt.Sprintf("%x  oraos_0.2.0_"+runtime.GOARCH+".deb\n", sha256.Sum256(deb)))
	signature := ed25519.Sign(testSigningKey, sums)
	for _, tc := range []struct {
		name string
		sig  []byte
		prod bool
	}{
		{"fehlt", nil, false},
		{"zu kurz", signature[:63], false},
		{"zu lang", append(bytes.Clone(signature), 0), false},
		{"Prüfsummen verändert", ed25519.Sign(testSigningKey, append(bytes.Clone(sums), ' ')), false},
		{"fremder Schlüssel", signature, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, dir := newService(t)
			var fetched atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/SHA256SUMS":
					_, _ = w.Write(sums)
				case "/SHA256SUMS.sig":
					_, _ = w.Write(tc.sig)
				default:
					fetched.Store(true)
					_, _ = w.Write(deb)
				}
			}))
			defer srv.Close()
			u := NewUpdater(s, filepath.Join(dir, "updates"))
			u.DownloadPrefix = srv.URL + "/"
			if !tc.prod {
				u.verificationKey = testSigningKey.Public().(ed25519.PublicKey)
			}
			rel := &release{Tag: "v0.2.0"}
			for _, name := range []string{"SHA256SUMS", "SHA256SUMS.sig", "oraos_0.2.0_" + runtime.GOARCH + ".deb"} {
				if tc.sig == nil && name == "SHA256SUMS.sig" {
					continue
				}
				rel.Assets = append(rel.Assets, releaseAsset{Name: name, URL: srv.URL + "/" + name})
			}
			u.install(rel)
			if st := u.Status(); st.State != UpdateFailed || fetched.Load() {
				t.Fatalf("Paket trotz Signaturfehler geladen oder falscher Zustand: %+v", st)
			}
			if _, err := os.Stat(filepath.Join(u.Dir, PendingDeb)); !os.IsNotExist(err) {
				t.Fatalf("pending.deb: %v", err)
			}
		})
	}
}
