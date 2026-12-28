package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"sync"
	"time"

	"oraos/internal/tlsutil"
)

type managedServer struct {
	Name        string `json:"name"`
	Address     string `json:"address"` // numeric LAN IP:port, never a URL
	Fingerprint string `json:"fingerprint"`
}
type serverState struct {
	Address string `json:"address"`
	State   string `json:"state"`
	Version string `json:"version,omitempty"`
	Uptime  int64  `json:"uptime"`
}

var pinPattern = regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`)
var versionPattern = regexp.MustCompile(`^[0-9a-zA-Z.+_-]{1,64}$`)

func (v managedServer) valid() bool {
	addr, e := netip.ParseAddrPort(v.Address)
	if e != nil || addr.String() != v.Address || addr.Addr().Zone() != "" || addr.Addr().Is4In6() || !addr.Addr().IsPrivate() {
		return false
	}
	return validLabel(v.Name) && pinPattern.MatchString(v.Fingerprint) && (addr.Port() == 443 || addr.Port() >= 1024)
}

// Pin the leaf before sending HTTP. No cookies, proxy, DNS, redirects,
// custom paths, or remote response bodies passed on to the browser.
func (v managedServer) probe(ctx context.Context, dial func(context.Context, string, string) (net.Conn, error)) serverState {
	out := serverState{Address: v.Address, State: "offline"}
	if !v.valid() {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	mismatch := errors.New("Zertifikat nicht bestätigt")
	tr := &http.Transport{DialContext: dial, DisableCompression: true, MaxResponseHeaderBytes: 8192, TLSClientConfig: &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // private self-signed certificates: verify explicit admin pin below
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return mismatch
			}
			leaf := cs.PeerCertificates[0]
			if tlsutil.Fingerprint(tls.Certificate{Certificate: [][]byte{leaf.Raw}}) != v.Fingerprint || time.Now().Before(leaf.NotBefore) || time.Now().After(leaf.NotAfter) {
				return mismatch
			}
			return nil
		},
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(resource string, target any) bool {
		req, err := http.NewRequestWithContext(ctx, "GET", "https://"+v.Address+"/api/v1/"+resource, nil)
		if err != nil {
			return false
		}
		res, err := client.Do(req)
		if errors.Is(err, mismatch) {
			out.State = "certificate"
		}
		if err != nil {
			return false
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return false
		}
		raw, e := io.ReadAll(io.LimitReader(res.Body, 4097))
		return e == nil && len(raw) <= 4096 && json.Unmarshal(raw, target) == nil
	}
	var health struct {
		Status        string
		UptimeSeconds int64
	}
	var build struct{ Version string }
	if get("health", &health) && health.Status == "ok" && health.UptimeSeconds >= 0 && get("version", &build) && versionPattern.MatchString(build.Version) {
		out.State = "online"
		out.Uptime = health.UptimeSeconds
		out.Version = build.Version
	}
	return out
}
func (s *Server) checkServers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.reports.fleet.TryLock() {
		writeError(w, 409, "fleet_busy", "Server werden geprüft.")
		return
	}
	defer s.reports.fleet.Unlock()
	cfg, err := s.reportSettings(r.Context())
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	list := make([]serverState, len(cfg.Servers))
	var wg sync.WaitGroup
	for i, v := range cfg.Servers {
		wg.Go(func() { list[i] = v.probe(r.Context(), nil) })
	}
	wg.Wait()
	writeJSON(w, 200, list)
}
