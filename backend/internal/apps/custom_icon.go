package apps

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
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

// iconClient ist der HTTP-Client für App-Bilder. Er verbindet sich nur mit
// öffentlichen Adressen (kein Zugriff auf das lokale Netz über eine
// Compose-Datei) und folgt höchstens drei Weiterleitungen auf https.
func (s *Service) iconClient() *http.Client {
	if s.IconClient != nil {
		return s.IconClient
	}
	d := &net.Dialer{Timeout: 10 * time.Second, Control: publicOnly}
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         d.DialContext,
			TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConns:        1,
			IdleConnTimeout:     30 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("zu viele Weiterleitungen")
			}
			if req.URL.Scheme != "https" {
				return errors.New("Weiterleitung ohne https")
			}
			return nil
		},
	}
}

// publicOnly lehnt Verbindungen zu lokalen und privaten Adressen ab.
func publicOnly(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return fmt.Errorf("Adresse %s ist nicht öffentlich", host)
	}
	// 100.64.0.0/10 (Carrier-NAT) gehört ebenfalls nicht ins Internet.
	if v4 := ip.To4(); v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64 {
		return fmt.Errorf("Adresse %s ist nicht öffentlich", host)
	}
	return nil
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
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "image/*")
	req.Header.Set("User-Agent", "oraOS")
	resp, err := s.iconClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Antwort %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxIconSize+1))
	if err != nil {
		return err
	}
	if len(data) > maxIconSize {
		return errors.New("Bild ist zu groß")
	}
	ext := iconExt(data)
	if ext == "" {
		return errors.New("kein unterstütztes Bildformat")
	}
	dir := filepath.Join(s.Dir, id)
	s.removeIcons(dir)
	return writeFileAtomic(filepath.Join(dir, iconBase+"."+ext), data, 0o644)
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
