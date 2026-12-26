package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Die Update-Prüfung fragt die Registry des Herstellers (Docker Hub, GHCR,
// Quay …), welches Image hinter einem Tag wie „latest“ gerade steckt, und
// vergleicht den Digest mit dem lokal geladenen Image. Sie lädt dabei keine
// Image-Schichten: Ein HEAD auf das Manifest reicht für den Vergleich (zählt
// bei Docker Hub nicht als Pull). Nur wenn es etwas Neues gibt, wird einmal
// die Versionsnummer nachgeschlagen.

// imageRef ist eine zerlegte Image-Angabe.
type imageRef struct {
	// Registry ist der Rechner der Registry-API (z. B. registry-1.docker.io).
	Registry string
	// Repo ist der Pfad im Registry (z. B. library/postgres).
	Repo string
	Tag  string
}

func (r imageRef) hub() bool { return r.Registry == dockerHubRegistry }

// key ist der Name ohne Tag, wie er in RepoDigests steht (normalisiert).
func (r imageRef) key() string { return r.Registry + "/" + r.Repo }

const dockerHubRegistry = "registry-1.docker.io"

var (
	refTagRe  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	refRepoRe = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*$`)
)

// parseImageRef zerlegt z. B. „postgres:17-alpine“, „ghcr.io/x/y:release“
// oder „lscr.io/linuxserver/sonarr“. Fest per Digest angegebene Images
// (…@sha256:…) und ungültige Angaben liefern ok=false – sie werden nicht
// geprüft. withTag=false erlaubt Namen ohne Tag-Pflicht (RepoDigests).
func parseImageRef(s string) (imageRef, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "@") || len(s) > 255 {
		return imageRef{}, false
	}
	name, tag := s, "latest"
	if i := strings.LastIndex(s, ":"); i > strings.LastIndex(s, "/") {
		name, tag = s[:i], s[i+1:]
	}
	if !refTagRe.MatchString(tag) {
		return imageRef{}, false
	}
	return splitName(name, tag)
}

func splitName(name, tag string) (imageRef, bool) {
	host := "docker.io"
	if i := strings.Index(name, "/"); i > 0 {
		first := name[:i]
		if strings.ContainsAny(first, ".:") || first == "localhost" {
			host, name = strings.ToLower(first), name[i+1:]
		}
	}
	switch host {
	case "docker.io", "index.docker.io", "registry-1.docker.io":
		host = dockerHubRegistry
		if !strings.Contains(name, "/") {
			name = "library/" + name
		}
	}
	if !refRepoRe.MatchString(name) {
		return imageRef{}, false
	}
	return imageRef{Registry: host, Repo: name, Tag: tag}, true
}

// repoDigest zerlegt einen Eintrag aus RepoDigests („name@sha256:…“).
func repoDigest(s string) (key, digest string, ok bool) {
	name, d, found := strings.Cut(s, "@")
	if !found || !digestRe.MatchString(d) {
		return "", "", false
	}
	r, ok := splitName(name, "latest")
	if !ok {
		return "", "", false
	}
	return r.key(), d, true
}

var digestRe = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// Medientypen der Manifeste (Index/Liste für mehrere Plattformen und
// einzelne Manifeste).
const (
	mtOCIIndex     = "application/vnd.oci.image.index.v1+json"
	mtDockerList   = "application/vnd.docker.distribution.manifest.list.v2+json"
	mtOCIManifest  = "application/vnd.oci.image.manifest.v1+json"
	mtDockerManife = "application/vnd.docker.distribution.manifest.v2+json"
)

var manifestAccept = strings.Join([]string{mtOCIIndex, mtDockerList, mtOCIManifest, mtDockerManife}, ", ")

// Registry fragt Container-Registries ab (nur lesend, ohne Anmeldung).
type Registry struct {
	Client *http.Client
	// Base liefert die Adresse eines Registry-Rechners (Tests: httptest).
	// nil = https://<host>.
	Base func(host string) string
	// HubAPI ist die Adresse der Docker-Hub-API (nil = https://hub.docker.com).
	HubAPI string
	// Arch ist die Prozessor-Architektur (leer = runtime.GOARCH).
	Arch string

	mu     sync.Mutex
	tokens map[string]cachedToken
}

type cachedToken struct {
	token string
	until time.Time
}

// errRegistry ist ein verständlicher Fehler der Registry.
type errRegistry struct{ msg string }

func (e *errRegistry) Error() string { return e.msg }

func (r *Registry) base(host string) string {
	if r.Base != nil {
		return r.Base(host)
	}
	return "https://" + host
}

func (r *Registry) arch() string {
	if r.Arch != "" {
		return r.Arch
	}
	return runtime.GOARCH
}

// newRegistryClient ist ein HTTP-Client, der nur öffentliche Adressen
// erreicht (wie beim Laden von App-Bildern) und Weiterleitungen nur auf
// https folgt (Image-Konfigurationen liegen oft hinter einem CDN).
func newRegistryClient() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: publicOnly}
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           d.DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
			MaxIdleConns:          4,
			IdleConnTimeout:       30 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("zu viele Weiterleitungen")
			}
			if req.URL.Scheme != "https" {
				return errors.New("Weiterleitung ohne https")
			}
			return nil
		},
	}
}

func (r *Registry) client() *http.Client {
	if r.Client != nil {
		return r.Client
	}
	return http.DefaultClient
}

// get schickt eine Anfrage an die Registry und meldet sich bei 401 mit einem
// anonymen Token an (Bearer-Verfahren).
func (r *Registry) get(ctx context.Context, method string, ref imageRef, path, accept string) (*http.Response, error) {
	u := r.base(ref.Registry) + "/v2/" + ref.Repo + path
	do := func(u, token string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return nil, err
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		req.Header.Set("User-Agent", "oraOS")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return r.client().Do(req)
	}
	scopeKey := ref.Registry + "|" + ref.Repo
	resp, err := do(u, r.cached(scopeKey))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return resp, nil
	}
	ch := resp.Header.Get("WWW-Authenticate")
	// Manche Adressen leiten nur zu einer anderen Registry weiter (z. B.
	// docker.getoutline.com → Docker Hub). Go schickt das Token bei einem
	// Wechsel des Rechners nicht mit – deshalb gleich dort anfragen, wo es gilt.
	final := resp.Request.URL.String()
	drain(resp)
	token, err := r.token(ctx, ch, ref)
	if err != nil {
		return nil, err
	}
	r.store(scopeKey, token)
	return do(final, token)
}

func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
}

func (r *Registry) cached(key string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.tokens[key]; ok && time.Now().Before(t.until) {
		return t.token
	}
	return ""
}

func (r *Registry) store(key, token string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tokens == nil {
		r.tokens = map[string]cachedToken{}
	}
	// Anonyme Tokens gelten meist 5 Minuten; vorsichtig kürzer merken.
	r.tokens[key] = cachedToken{token: token, until: time.Now().Add(4 * time.Minute)}
}

var challengeRe = regexp.MustCompile(`(\w+)="([^"]*)"`)

// token holt ein anonymes Lese-Token laut WWW-Authenticate.
func (r *Registry) token(ctx context.Context, challenge string, ref imageRef) (string, error) {
	scheme, params, _ := strings.Cut(challenge, " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return "", &errRegistry{"Die Registry " + ref.Registry + " verlangt eine Anmeldung."}
	}
	p := map[string]string{}
	for _, m := range challengeRe.FindAllStringSubmatch(params, -1) {
		p[strings.ToLower(m[1])] = m[2]
	}
	realm, err := url.Parse(p["realm"])
	if err != nil || realm.Host == "" || (realm.Scheme != "https" && r.Base == nil) {
		return "", &errRegistry{"Die Registry " + ref.Registry + " nennt keinen gültigen Anmeldedienst."}
	}
	q := realm.Query()
	if p["service"] != "" {
		q.Set("service", p["service"])
	}
	scope := p["scope"]
	if scope == "" {
		scope = "repository:" + ref.Repo + ":pull"
	}
	q.Set("scope", scope)
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "oraOS")
	resp, err := r.client().Do(req)
	if err != nil {
		return "", err
	}
	defer drain(resp)
	if resp.StatusCode != http.StatusOK {
		return "", &errRegistry{fmt.Sprintf("Die Registry %s verweigert den Zugriff (%d) – das Image ist evtl. privat.", ref.Registry, resp.StatusCode)}
	}
	var t struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&t); err != nil {
		return "", err
	}
	if t.Token == "" {
		t.Token = t.AccessToken
	}
	if t.Token == "" {
		return "", &errRegistry{"Die Registry " + ref.Registry + " liefert kein Token."}
	}
	return t.Token, nil
}

func statusErr(ref imageRef, code int) error {
	switch code {
	case http.StatusNotFound:
		return &errRegistry{fmt.Sprintf("Das Image %s:%s gibt es bei %s nicht (mehr).", ref.Repo, ref.Tag, ref.Registry)}
	case http.StatusTooManyRequests:
		return &errRegistry{"Die Registry " + ref.Registry + " begrenzt gerade die Anfragen. Später noch einmal versuchen."}
	case http.StatusUnauthorized, http.StatusForbidden:
		return &errRegistry{"Die Registry " + ref.Registry + " verweigert den Zugriff – das Image ist evtl. privat."}
	}
	return &errRegistry{fmt.Sprintf("Die Registry %s antwortet mit Fehler %d.", ref.Registry, code)}
}

// Digest liefert den Digest, auf den der Tag gerade zeigt.
func (r *Registry) Digest(ctx context.Context, ref imageRef) (string, error) {
	resp, err := r.get(ctx, http.MethodHead, ref, "/manifests/"+ref.Tag, manifestAccept)
	if err != nil {
		return "", err
	}
	defer drain(resp)
	if resp.StatusCode != http.StatusOK {
		return "", statusErr(ref, resp.StatusCode)
	}
	d := resp.Header.Get("Docker-Content-Digest")
	if !digestRe.MatchString(d) {
		return "", &errRegistry{"Die Registry " + ref.Registry + " nennt keinen Digest."}
	}
	return d, nil
}

type manifestDoc struct {
	MediaType string `json:"mediaType"`
	Manifests []struct {
		Digest   string `json:"digest"`
		Platform struct {
			OS           string `json:"os"`
			Architecture string `json:"architecture"`
		} `json:"platform"`
	} `json:"manifests"`
	Config struct {
		Digest string `json:"digest"`
	} `json:"config"`
}

func (r *Registry) manifest(ctx context.Context, ref imageRef, digest string) (manifestDoc, error) {
	var m manifestDoc
	resp, err := r.get(ctx, http.MethodGet, ref, "/manifests/"+digest, manifestAccept)
	if err != nil {
		return m, err
	}
	defer drain(resp)
	if resp.StatusCode != http.StatusOK {
		return m, statusErr(ref, resp.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&m)
	return m, err
}

// Version schlägt die Versionsnummer des Images mit diesem Digest nach:
// zuerst über die Tags bei Docker Hub (kostet dort keinen Pull), sonst über
// die Labels der Image-Konfiguration (org.opencontainers.image.version …).
// "" = keine Nummer gefunden.
func (r *Registry) Version(ctx context.Context, ref imageRef, digest string) (string, error) {
	if ref.hub() {
		if v, err := r.hubVersion(ctx, ref, digest); err == nil && v != "" {
			return v, nil
		}
	}
	m, err := r.manifest(ctx, ref, digest)
	if err != nil {
		return "", err
	}
	if len(m.Manifests) > 0 {
		pick := ""
		for _, e := range m.Manifests {
			if e.Platform.OS == "linux" && e.Platform.Architecture == r.arch() {
				pick = e.Digest
				break
			}
		}
		if pick == "" || !digestRe.MatchString(pick) {
			return "", nil
		}
		if m, err = r.manifest(ctx, ref, pick); err != nil {
			return "", err
		}
	}
	if !digestRe.MatchString(m.Config.Digest) {
		return "", nil
	}
	cfg, err := r.imageConfig(ctx, ref, m.Config.Digest)
	if err != nil {
		return "", err
	}
	return labelVersion(cfg.Config.Labels), nil
}

// imageConfig ist der Teil der Image-Konfiguration, den oraOS braucht.
type imageConfig struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	Config       struct {
		Labels map[string]string `json:"Labels"`
	} `json:"config"`
}

func (r *Registry) imageConfig(ctx context.Context, ref imageRef, digest string) (imageConfig, error) {
	var cfg imageConfig
	resp, err := r.get(ctx, http.MethodGet, ref, "/blobs/"+digest, "")
	if err != nil {
		return cfg, err
	}
	defer drain(resp)
	if resp.StatusCode != http.StatusOK {
		return cfg, statusErr(ref, resp.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&cfg)
	return cfg, err
}

// Platforms nennt die Prozessor-Architekturen, für die es das Image unter
// Linux gibt (sortiert, z. B. amd64, arm64). digest "" = der Tag. Bei Docker
// Hub hilft zuerst die Tag-Übersicht: Sie zählt nicht als Pull. Sie gilt aber
// nur, wenn sie denselben Digest nennt.
func (r *Registry) Platforms(ctx context.Context, ref imageRef, digest string) ([]string, error) {
	if ref.hub() {
		if arch, d, err := r.hubPlatforms(ctx, ref); err == nil && len(arch) > 0 && (digest == "" || digest == d) {
			return arch, nil
		}
	}
	want := digest
	if want == "" {
		want = ref.Tag
	}
	m, err := r.manifest(ctx, ref, want)
	if err != nil {
		return nil, err
	}
	var arch []string
	if len(m.Manifests) > 0 {
		for _, e := range m.Manifests {
			arch = append(arch, linuxArch(e.Platform.OS, e.Platform.Architecture))
		}
	} else if digestRe.MatchString(m.Config.Digest) {
		cfg, err := r.imageConfig(ctx, ref, m.Config.Digest)
		if err != nil {
			return nil, err
		}
		arch = append(arch, linuxArch(cfg.OS, cfg.Architecture))
	}
	if arch = cleanArch(arch); len(arch) == 0 {
		return nil, &errRegistry{fmt.Sprintf("Die Registry %s nennt für %s:%s keine Architektur.", ref.Registry, ref.Repo, ref.Tag)}
	}
	return arch, nil
}

var archRe = regexp.MustCompile(`^[a-z0-9_]{1,16}$`)

// linuxArch lässt nur echte Linux-Images durch (Signaturen und Herkunfts-
// nachweise stehen mit unknown/unknown im Index).
func linuxArch(os, arch string) string {
	if os != "linux" || arch == "unknown" || !archRe.MatchString(arch) {
		return ""
	}
	return arch
}

func cleanArch(in []string) []string {
	out := slices.DeleteFunc(slices.Clone(in), func(a string) bool { return a == "" })
	slices.Sort(out)
	return slices.Compact(out)
}

// hubPlatforms liest Architekturen und Digest eines Tags bei Docker Hub.
func (r *Registry) hubPlatforms(ctx context.Context, ref imageRef) ([]string, string, error) {
	base := r.HubAPI
	if base == "" {
		base = "https://hub.docker.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v2/repositories/"+ref.Repo+"/tags/"+url.PathEscape(ref.Tag), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "oraOS")
	resp, err := r.client().Do(req)
	if err != nil {
		return nil, "", err
	}
	defer drain(resp)
	if resp.StatusCode != http.StatusOK {
		return nil, "", statusErr(ref, resp.StatusCode)
	}
	var tag struct {
		Digest string `json:"digest"`
		Images []struct {
			OS           string `json:"os"`
			Architecture string `json:"architecture"`
			Digest       string `json:"digest"`
		} `json:"images"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&tag); err != nil {
		return nil, "", err
	}
	var arch []string
	for _, i := range tag.Images {
		arch = append(arch, linuxArch(i.OS, i.Architecture))
	}
	return cleanArch(arch), tag.Digest, nil
}

// versionLabels sind die üblichen Labels mit der Versionsnummer.
var versionLabels = []string{"org.opencontainers.image.version", "org.label-schema.version", "version", "build_version"}

func labelVersion(labels map[string]string) string {
	for _, k := range versionLabels {
		v := strings.TrimSpace(labels[k])
		if k == "build_version" {
			// linuxserver.io: „Linuxserver.io version:- 4.0.14.2939-ls270 Build-date:- …“
			if _, rest, ok := strings.Cut(v, "version:-"); ok {
				v = strings.TrimSpace(strings.Fields(rest + " ")[0])
			} else {
				continue
			}
		}
		if cleanVersion(v) != "" {
			return cleanVersion(v)
		}
	}
	return ""
}

var imageVersionRe = regexp.MustCompile(`^v?[0-9][0-9A-Za-z.+_-]{0,63}$`)

// cleanVersion lässt nur Versionsnummern durch (keine Beschreibungen,
// keine Platzhalter wie „latest“).
func cleanVersion(v string) string {
	v = strings.TrimSpace(v)
	if !imageVersionRe.MatchString(v) {
		return ""
	}
	return v
}

// hubVersion sucht bei Docker Hub einen Tag mit Versionsnummer, der auf
// denselben Digest zeigt (z. B. „latest“ = „2.0.2“).
func (r *Registry) hubVersion(ctx context.Context, ref imageRef, digest string) (string, error) {
	base := r.HubAPI
	if base == "" {
		base = "https://hub.docker.com"
	}
	u := base + "/v2/repositories/" + ref.Repo + "/tags?page_size=100&ordering=last_updated"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "oraOS")
	resp, err := r.client().Do(req)
	if err != nil {
		return "", err
	}
	defer drain(resp)
	if resp.StatusCode != http.StatusOK {
		return "", statusErr(ref, resp.StatusCode)
	}
	var page struct {
		Results []struct {
			Name   string `json:"name"`
			Digest string `json:"digest"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&page); err != nil {
		return "", err
	}
	var cands []string
	for _, t := range page.Results {
		// Der abgefragte Tag selbst zählt mit, wenn er schon eine Nummer ist
		// (fatedier/frps:v0.72.1); „latest“ fällt bei cleanVersion heraus.
		if t.Digest == digest && cleanVersion(t.Name) != "" {
			cands = append(cands, t.Name)
		}
	}
	return bestVersionTag(cands, ref.Tag), nil
}

// bestVersionTag wählt den genauesten Tag: mit derselben Endung wie der
// verfolgte Tag (z. B. „-alpine“), dann mit den meisten Punkten.
func bestVersionTag(cands []string, tag string) string {
	suffix := ""
	if i := strings.Index(tag, "-"); i >= 0 {
		suffix = tag[i:]
	}
	score := func(s string) int {
		n := strings.Count(s, ".") * 10
		if suffix != "" && strings.HasSuffix(s, suffix) {
			n += 100
		}
		if suffix == "" && !strings.Contains(s, "-") {
			n += 100
		}
		return n
	}
	slices.SortStableFunc(cands, func(a, b string) int {
		if d := score(b) - score(a); d != 0 {
			return d
		}
		return len(b) - len(a)
	})
	if len(cands) == 0 {
		return ""
	}
	return cands[0]
}
