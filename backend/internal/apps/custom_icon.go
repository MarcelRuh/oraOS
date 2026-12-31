package apps

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"oraos/internal/svc"
)

// Eigene Apps können ihr Original-Bild mitbringen: Vorlagen aus CasaOS/ZimaOS
// tragen es als „x-casaos: icon: https://…“ in der Compose-Datei, für oraOS
// geht auch „x-oraos: icon:“. oraOS lädt das Bild einmal bei der Installation
// und liefert es selbst aus – der Browser lädt also nichts von fremden Seiten
// (die CSP der Oberfläche erlaubt ohnehin nur eigene Bilder).

const (
	// maxIconSize begrenzt die Größe eines geladenen App-Bildes.
	maxIconSize = 512 << 10
	// iconBase ist der Dateiname (ohne Endung) im Projektordner der App.
	iconBase = "icon"
)

// iconTypes sind die erlaubten Bildformate mit Endung und Content-Type.
var iconTypes = map[string]string{
	"png":  "image/png",
	"jpg":  "image/jpeg",
	"gif":  "image/gif",
	"webp": "image/webp",
	"svg":  "image/svg+xml",
}

// IconURL liefert die Bild-Adresse aus einer Compose-Datei (x-oraos.icon,
// sonst x-casaos.icon – oben in der Datei oder beim ersten Dienst, der eine
// hat). Nur https-Adressen zählen; ohne Angabe ist das Ergebnis leer.
func IconURL(raw []byte) string {
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil || doc == nil {
		return ""
	}
	pick := func(m map[string]any) string {
		for _, key := range []string{"x-oraos", "x-casaos"} {
			ext, _ := m[key].(map[string]any)
			if u, ok := ext["icon"].(string); ok && validIconURL(u) {
				return strings.TrimSpace(u)
			}
		}
		return ""
	}
	if u := pick(doc); u != "" {
		return u
	}
	services, _ := doc["services"].(map[string]any)
	names := make([]string, 0, len(services))
	for n := range services {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if m, ok := services[n].(map[string]any); ok {
			if u := pick(m); u != "" {
				return u
			}
		}
	}
	return ""
}

func validIconURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && len(raw) <= 2048
}

// iconClient verwendet keine Umgebungs-Proxys oder Cookies.
func (s *Service) iconClient(allowed func(string) bool) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: publicOnly}
	var transport http.RoundTripper = &http.Transport{
		DialContext:            d.DialContext,
		TLSHandshakeTimeout:    10 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		DisableKeepAlives:      true,
	}
	if s != nil && s.IconClient != nil && s.IconClient.Transport != nil {
		transport = s.IconClient.Transport
	}
	return &http.Client{
		Timeout:   20 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || !allowed(req.URL.String()) {
				return errors.New("unzulässige Weiterleitung")
			}
			req.Header.Del("Referer")
			return nil
		},
	}
}

// publicOnly läuft nach der Namensauflösung für jede tatsächlich gewählte IP.
func publicOnly(_, address string, _ syscall.RawConn) error {
	addr, err := netip.ParseAddrPort(address)
	if err != nil || !publicIconIP(addr.Addr()) {
		return fmt.Errorf("Adresse %s ist nicht öffentlich", address)
	}
	return nil
}

// Auch spezielle Netzbereiche ausschließen, die IsGlobalUnicast einschließt.
var reservedIconNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func publicIconIP(ip netip.Addr) bool {
	if ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	// Nur weltweit vergebener IPv6-Unicast (2000::/3), insbesondere kein NAT64.
	if ip.Is6() && ip.As16()[0]&0xe0 != 0x20 {
		return false
	}
	for _, block := range reservedIconNetworks {
		if block.Contains(ip) {
			return false
		}
	}
	return true
}

// FetchHomeIcon liefert nur eine Vorschau. Die Oberfläche verkleinert sie wie
// eine lokale Datei. Die Adresse und das Original werden nicht gespeichert.
func (s *Service) FetchHomeIcon(ctx context.Context, rawURL string) ([]byte, string, error) {
	data, ext, err := s.downloadIcon(ctx, strings.TrimSpace(rawURL), 5<<20, validHomeIconURL)
	if err != nil {
		return nil, "", err
	}
	if ext == "svg" {
		return nil, "", errors.New("kein unterstütztes Kachelbild")
	}
	return data, iconTypes[ext], nil
}

func validHomeIconURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		return publicIconIP(ip)
	}
	return strings.Contains(host, ".") && !strings.HasSuffix(host, ".localhost") && !strings.HasSuffix(host, ".local")
}

// fetchIcon lädt das Bild einer eigenen App und legt es im Projektordner ab.
// Fehler sind nicht schlimm – die App zeigt dann ihr Ersatzsymbol.
func (s *Service) fetchIcon(ctx context.Context, id string, compose []byte) {
	u := IconURL(compose)
	if u == "" {
		return
	}
	if err := s.storeIcon(ctx, id, u); err != nil {
		s.log().Warn("App-Bild konnte nicht geladen werden", "app", id, "err", err)
	}
}

func (s *Service) storeIcon(ctx context.Context, id, rawURL string) error {
	data, ext, err := s.downloadIcon(ctx, rawURL, maxIconSize, validIconURL)
	if err != nil {
		return err
	}
	dir := filepath.Join(s.Dir, id)
	s.removeIcons(dir)
	return writeFileAtomic(filepath.Join(dir, iconBase+"."+ext), data, 0o644)
}

// downloadIcon prüft die Adresse auch bei jeder Weiterleitung. Die tatsächliche
// Ziel-IP wird unabhängig davon beim Verbindungsaufbau geprüft.
func (s *Service) downloadIcon(ctx context.Context, rawURL string, limit int, allowed func(string) bool) ([]byte, string, error) {
	if !allowed(rawURL) {
		return nil, "", errors.New("ungültige Bildadresse")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "image/*")
	req.Header.Set("User-Agent", "oraOS")
	resp, err := s.iconClient(allowed).Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("Antwort %d", resp.StatusCode)
	}
	if resp.ContentLength > int64(limit) {
		return nil, "", errors.New("Bild ist zu groß")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > limit {
		return nil, "", errors.New("Bild ist zu groß")
	}
	ext := iconExt(data)
	if ext == "" {
		return nil, "", errors.New("kein unterstütztes Bildformat")
	}
	return data, ext, nil
}

// iconExt erkennt das Format anhand des Inhalts (nicht anhand der Adresse).
func iconExt(data []byte) string {
	switch http.DetectContentType(data) {
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpg"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	}
	head := bytes.TrimSpace(data)
	if bytes.HasPrefix(head, []byte("\xef\xbb\xbf")) {
		head = head[3:]
	}
	if len(head) > 1024 {
		head = head[:1024]
	}
	lower := bytes.ToLower(head)
	if bytes.HasPrefix(lower, []byte("<svg")) ||
		((bytes.HasPrefix(lower, []byte("<?xml")) || bytes.HasPrefix(lower, []byte("<!--"))) && bytes.Contains(lower, []byte("<svg"))) {
		return "svg"
	}
	return ""
}

func (s *Service) removeIcons(dir string) {
	for ext := range iconTypes {
		_ = os.Remove(filepath.Join(dir, iconBase+"."+ext))
	}
}

// iconFile liefert Pfad und Content-Type des geladenen Bildes einer App.
func (s *Service) iconFile(id string) (string, string, bool) {
	if !validID(id) {
		return "", "", false
	}
	for _, ext := range []string{"svg", "png", "webp", "jpg", "gif"} {
		p := filepath.Join(s.Dir, id, iconBase+"."+ext)
		if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() && fi.Size() <= maxIconSize {
			return p, iconTypes[ext], true
		}
	}
	return "", "", false
}

// AppIcon liefert das geladene Bild einer installierten App mit Content-Type.
func (s *Service) AppIcon(ctx context.Context, id string) ([]byte, string, error) {
	if _, err := s.appByID(ctx, id); err != nil {
		return nil, "", err
	}
	p, ct, ok := s.iconFile(id)
	if !ok {
		return nil, "", svc.NotFound("app_icon_not_found", "Diese App hat kein eigenes Bild.")
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, "", svc.NotFound("app_icon_not_found", "Diese App hat kein eigenes Bild.")
	}
	return data, ct, nil
}
