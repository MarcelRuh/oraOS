package vms

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"oraos/internal/svc"
)

// Nur der Dienst bestimmt die Quellen. Temporäre Microsoft-Links dürfen
// weder in die Konfiguration noch in Protokolle oder Fehlermeldungen geraten.
const (
	isoTimeout = 2 * time.Hour
	isoIdle    = time.Minute
	// CreateTimeout umfasst auch die Reservierung der virtuellen Platte.
	CreateTimeout = isoTimeout + 30*time.Minute
	debianCD      = "https://cdimage.debian.org/debian-cd/current/amd64/iso-cd/"
	debianMirror  = "https://ftp.fau.de/debian-cd/current/amd64/iso-cd/"
	winPage       = "https://www.microsoft.com/en-us/software-download/windows11"
	winAPI        = "https://www.microsoft.com/software-download-connector/api/"
)

var (
	winImage   = regexp.MustCompile(`(?i)^/(?:[a-z0-9_.-]+/)*win11_[a-z0-9_.-]+_x64[a-z0-9_.-]*\.iso$`)
	winHash    = regexp.MustCompile(`(?i)<td[^>]*>\s*([^<>]{1,70}?)\s+64-bit\s*</td>\s*<td[^>]*>\s*([0-9a-f]{64})\s*</td>`)
	winEdition = regexp.MustCompile(`(?i)<option[^>]*value=["']([0-9]{3,8})["'][^>]*>[^<]{0,150}Windows 11[^<]{0,100}x64`)
)

// distro ist ein Linux, dessen Abbild samt Prüfsumme beim Hersteller liegt.
type distro struct {
	name         string
	memory, disk int // MiB und GiB, darunter bricht die Installation ab
	base, sums   string
	image        *regexp.Regexp // Gruppen: sum, file und optional point
}

var distros = map[string]distro{
	"debian13": {"Debian 13", 512, 4, debianCD, "SHA256SUMS",
		regexp.MustCompile(`(?m)^(?P<sum>[a-fA-F0-9]{64})[ \t]+\*?(?P<file>debian-13\.[0-9]+\.[0-9]+-amd64-netinst\.iso)\r?$`)},
	"ubuntu2604": {"Ubuntu Server 26.04 LTS", 2048, 10, "https://releases.ubuntu.com/26.04/", "SHA256SUMS",
		regexp.MustCompile(`(?m)^(?P<sum>[a-fA-F0-9]{64})[ \t]+\*?(?P<file>ubuntu-26\.04(?:\.(?P<point>[0-9]{1,2}))?-live-server-amd64\.iso)\r?$`)},
	"almalinux10": {"AlmaLinux 10", 2048, 10, "https://repo.almalinux.org/almalinux/10/isos/x86_64/", "CHECKSUM",
		regexp.MustCompile(`(?m)^SHA256 \((?P<file>AlmaLinux-10-latest-x86_64-minimal\.iso)\) = (?P<sum>[a-fA-F0-9]{64})\r?$`)},
}

type medium struct {
	link, name string
	sums       map[string]bool
}

func microsoftISO(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.RawPath != "" || filepath.Clean(u.Path) != u.Path || len(u.String()) > 8192 || !winImage.MatchString(u.Path) {
		return false
	}
	switch u.Host {
	case "software.download.prss.microsoft.com", "software-static.download.prss.microsoft.com", "software-download.microsoft.com":
		return true
	}
	return false
}

func mediaClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, Timeout: isoTimeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		u := req.URL
		if len(via) > 4 || u.Scheme != "https" || u.User != nil {
			return http.ErrUseLastResponse
		}
		first := via[0].URL
		if microsoftISO(first) && microsoftISO(u) {
			req.Header.Del("Referer")
			return nil
		}
		switch first.Host {
		case "cdimage.debian.org", "ftp.fau.de", "releases.ubuntu.com", "repo.almalinux.org", "www.microsoft.com":
			if first.Host == u.Host {
				return nil
			}
		}
		return http.ErrUseLastResponse
	}}
}

func fetchMedia(ctx context.Context, client *http.Client, link string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, errors.New("ungültige ISO-Adresse")
	}
	if strings.HasPrefix(link, winAPI) {
		req.Header.Set("Referer", winPage)
		req.Header.Set("Accept", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("Verbindung zum Anbieter fehlgeschlagen")
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("Anbieter meldet HTTP %d", res.StatusCode)
	}
	return res, nil
}

func metadata(ctx context.Context, client *http.Client, link string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	res, err := fetchMedia(ctx, client, link)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	const limit = 2 << 20
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(b) > limit {
		return nil, errors.New("ungültige Antwort des Anbieters")
	}
	return b, nil
}

func (d distro) resolve(ctx context.Context, client *http.Client) (medium, error) {
	data, err := metadata(ctx, client, d.base+d.sums)
	if err != nil {
		return medium{}, err
	}
	var found medium
	newest := -1
	for _, m := range d.image.FindAllStringSubmatch(string(data), -1) {
		point := 0
		if i := d.image.SubexpIndex("point"); i > 0 && m[i] != "" {
			point, _ = strconv.Atoi(m[i])
		}
		if point > newest {
			file := m[d.image.SubexpIndex("file")]
			found = medium{d.base + file, file, map[string]bool{strings.ToLower(m[d.image.SubexpIndex("sum")]): true}}
			newest = point
		}
	}
	if newest < 0 {
		return medium{}, errors.New("kein passendes Abbild in der Prüfsummenliste")
	}
	return found, nil
}

// Der Microsoft-Download ist an eine Sitzung gebunden. Die Produktnummer
// und die Prüfsummen stammen von der regulären x64-Downloadseite.
func windowsLink(ctx context.Context, client *http.Client, page []byte, lang string) (string, error) {
	edition := winEdition.FindStringSubmatch(string(page))
	if edition == nil {
		return "", errors.New("keine Windows-11-Edition gefunden")
	}
	id := randomID(16)
	session := fmt.Sprintf("%s-%s-4%s-8%s-%s", id[:8], id[8:12], id[13:16], id[17:20], id[20:])
	query := func(method, product, sku string, target any) error {
		values := url.Values{"profile": {"606624d44113"}, "ProductEditionId": {product}, "SKU": {sku}, "friendlyFileName": {"undefined"}, "Locale": {"en-US"}, "sessionID": {session}}
		b, err := metadata(ctx, client, winAPI+method+"?"+values.Encode())
		if err != nil {
			return err
		}
		// Der Connector liefert teils nochmals als JSON-String kodiertes JSON.
		var wrapped string
		if json.Unmarshal(b, &wrapped) == nil {
			b = []byte(wrapped)
		}
		if err := json.Unmarshal(b, target); err != nil {
			return fmt.Errorf("unbekannte Microsoft-Antwort %s: %w", method, err)
		}
		return nil
	}
	var options struct {
		Skus []struct{ ID, Language string }
	}
	if err := query("getskuinformationbyproductedition", edition[1], "undefined", &options); err != nil {
		return "", err
	}
	for _, sku := range options.Skus {
		if sku.Language != lang || sku.ID == "" {
			continue
		}
		var download struct {
			ProductDownloadOptions []struct{ URI string }
		}
		if err := query("GetProductDownloadLinksBySku", "undefined", sku.ID, &download); err != nil {
			return "", err
		}
		for _, d := range download.ProductDownloadOptions {
			if u, err := url.Parse(d.URI); err == nil && microsoftISO(u) {
				return d.URI, nil
			}
		}
		return "", errors.New("Microsoft hat keinen Downloadlink ausgegeben")
	}
	return "", errors.New("Windows-Sprache nicht verfügbar")
}

func resolveWindows(ctx context.Context, client *http.Client, source string) (medium, error) {
	page, err := metadata(ctx, client, winPage)
	if err != nil {
		return medium{}, err
	}
	lang := ""
	switch source {
	case "auto":
		lang = "German"
	case "auto:en":
		lang = "English"
	}
	sums := map[string]bool{}
	for _, m := range winHash.FindAllStringSubmatch(string(page), -1) {
		if lang == "" || strings.EqualFold(m[1], lang) {
			sums[strings.ToLower(m[2])] = true
		}
	}
	if len(sums) == 0 {
		return medium{}, errors.New("Microsoft-Prüfsumme fehlt")
	}
	if lang != "" {
		source, err = windowsLink(ctx, client, page, lang)
		if err != nil {
			return medium{}, err
		}
	}
	u, err := url.Parse(source)
	if err != nil || !microsoftISO(u) {
		return medium{}, errors.New("ungültiger Microsoft-Link")
	}
	return medium{source, filepath.Base(u.Path), sums}, nil
}

func remoteISO(c Config) bool {
	switch c.Template {
	case "windows11":
		if c.ISO == "auto" || c.ISO == "auto:en" {
			return true
		}
		u, err := url.Parse(c.ISO)
		return err == nil && microsoftISO(u)
	}
	_, ok := distros[c.Template]
	return ok && c.ISO == "auto"
}

// isoStream verlängert die Wartezeit nur, wenn Daten angekommen sind.
type isoStream struct {
	body io.Reader
	idle *time.Timer
}

func (s isoStream) Read(b []byte) (int, error) {
	n, err := s.body.Read(b)
	if n > 0 {
		s.idle.Reset(isoIdle)
	}
	return n, err
}

func isoWriteError(err error) error {
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return svc.Conflict("vm_space", "Zu wenig Platz zum Speichern der ISO auf dem gewählten Speicher.")
	}
	return svc.Internal("Die ISO konnte nicht gespeichert werden.", err)
}

// Erst die Prüfsumme, dann das ISO-Abbild direkt im privaten Zwischenordner.
// Der aufrufende Code verwirft den Ordner bei Abbruch oder Prüffehler.
func downloadISO(ctx context.Context, client *http.Client, c Config, dest string, room uint64) (string, error) {
	var media medium
	var err error
	win := c.Template == "windows11"
	linux := distros[c.Template]
	if !remoteISO(c) {
		return "", svc.Bad("vm_iso", "Ungültige ISO-Quelle.")
	}
	if win {
		media, err = resolveWindows(ctx, client, c.ISO)
	} else {
		media, err = linux.resolve(ctx, client)
	}
	failure := func(err error) error {
		msg := linux.name + " konnte nicht geladen werden. Versuche es erneut oder wähle eine eigene ISO."
		if win {
			msg = "Windows 11 konnte nicht geladen werden. Verwende einen frischen Microsoft-Downloadlink oder eine eigene ISO."
		}
		return svc.Unavailable("vm_download", msg, err)
	}
	if err != nil {
		return "", failure(err)
	}
	ctx, cancel := context.WithTimeout(ctx, isoTimeout)
	defer cancel()
	idle := time.AfterFunc(isoIdle, cancel)
	defer idle.Stop()
	res, err := fetchMedia(ctx, client, media.link)
	if err != nil && c.Template == "debian13" && ctx.Err() == nil {
		// Das Debian-CDN leitet teilweise auf wechselnde Spiegelserver um.
		res, err = fetchMedia(ctx, client, debianMirror+media.name)
	}
	if err != nil {
		return "", failure(err)
	}
	defer res.Body.Close()
	if res.ContentLength <= 0 || res.ContentLength > 16*gib {
		return "", failure(errors.New("ungültige ISO-Größe"))
	}
	if uint64(res.ContentLength) > room {
		return "", svc.Conflict("vm_space", "Zu wenig Platz für die ISO und 2 GiB Reserve auf dem gewählten Speicher.")
	}
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return "", isoWriteError(err)
	}
	defer file.Close()
	hash := sha256.New()
	idle.Reset(isoIdle)
	written, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(isoStream{res.Body, idle}, res.ContentLength+1))
	idle.Stop()
	var pe *os.PathError
	if errors.As(err, &pe) {
		return "", isoWriteError(err)
	}
	if err != nil || written != res.ContentLength {
		return "", failure(errors.New("unvollständige ISO"))
	}
	if !media.sums[hex.EncodeToString(hash.Sum(nil))] || !installationImage(file, win) {
		return "", svc.Bad("vm_iso", "Die ISO stimmt nicht mit der Prüfsumme oder dem Format des Herstellers überein. Die Datei wurde verworfen.")
	}
	if err := file.Sync(); err != nil {
		return "", isoWriteError(err)
	}
	return media.name, nil
}
