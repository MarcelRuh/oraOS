package system

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Update-Quelle: die Releases des öffentlichen Repositorys. Es wird nur auf
// Anfrage nachgesehen (keine Telemetrie, keine Gerätedaten).
const (
	DefaultReleaseAPI = "https://api.github.com/repos/MarcelRuh/oraOS/releases/latest"
	releaseDownload   = "https://github.com/MarcelRuh/oraOS/releases/download/"

	maxDebSize  = 256 << 20
	maxSumsSize = 64 << 10
	maxAPISize  = 2 << 20

	// PendingDeb und ResultFile teilen sich orad und /usr/lib/oraos/oraos-update.
	PendingDeb = "pending.deb"
	ResultFile = "result.json"
)

// Update-Zustände.
const (
	UpdateIdle        = "idle"
	UpdateChecking    = "checking"
	UpdateDownloading = "downloading"
	UpdateInstalling  = "installing"
	UpdateFailed      = "failed"
	UpdateDone        = "done"
)

// UpdateStatus ist die Antwort von GET/POST /system/update.
type UpdateStatus struct {
	Current   string     `json:"current"`
	Latest    string     `json:"latest,omitempty"`
	Available bool       `json:"available"`
	State     string     `json:"state"`
	Message   string     `json:"message,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	Notes     string     `json:"notes,omitempty"`
}

type releaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

type release struct {
	Tag        string         `json:"tag_name"`
	Body       string         `json:"body"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Assets     []releaseAsset `json:"assets"`
}

// scriptResult schreibt das Update-Skript nach der Installation.
type scriptResult struct {
	State   string `json:"state"`
	Version string `json:"version"`
	Message string `json:"message"`
}

// Updater sucht und installiert neue oraOS-Versionen.
type Updater struct {
	S *Service
	// Dir ist DataDir/updates (Download und Ergebnis des Skripts).
	Dir string
	// API ist die Adresse der Release-Abfrage (Tests: httptest).
	API string
	// DownloadPrefix begrenzt, woher Pakete geladen werden dürfen.
	DownloadPrefix string
	Client         *http.Client

	mu  sync.Mutex
	st  UpdateStatus
	rel *release
}

// NewUpdater legt den Updater an und übernimmt das Ergebnis eines
// vorherigen Updates (orad wurde dabei neu gestartet).
func NewUpdater(s *Service, dir string) *Updater {
	u := &Updater{S: s, Dir: dir, API: DefaultReleaseAPI, DownloadPrefix: releaseDownload,
		Client: &http.Client{Timeout: 10 * time.Minute}}
	u.st = UpdateStatus{Current: s.Version, State: UpdateIdle}
	u.loadResult()
	return u
}

// Status liefert den aktuellen Stand.
func (u *Updater) Status() UpdateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.st
}

func (u *Updater) set(f func(st *UpdateStatus)) UpdateStatus {
	u.mu.Lock()
	f(&u.st)
	st := u.st
	u.mu.Unlock()
	svc.Publish(u.S.Events, "update", st)
	return st
}

func (u *Updater) busy() bool {
	switch u.st.State {
	case UpdateChecking, UpdateDownloading, UpdateInstalling:
		return true
	}
	return false
}

// loadResult liest das Ergebnis des Update-Skripts (einmalig nach dem Neustart).
func (u *Updater) loadResult() {
	p := filepath.Join(u.Dir, ResultFile)
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	_ = os.Remove(p)
	var r scriptResult
	if json.Unmarshal(b, &r) != nil {
		return
	}
	switch r.State {
	case UpdateDone:
		u.st.State = UpdateDone
		u.st.Message = "Das Update auf Version " + r.Version + " wurde installiert."
	case UpdateFailed:
		u.st.State = UpdateFailed
		u.st.Message = "Das Update konnte nicht installiert werden. oraOS läuft mit der bisherigen Version weiter."
		u.S.log().Error("Update fehlgeschlagen", "version", r.Version, "detail", r.Message)
	}
}

// StartCheck sucht im Hintergrund nach einer neuen Version.
func (u *Updater) StartCheck(a plans.Actor) (UpdateStatus, error) {
	if !a.Admin {
		return UpdateStatus{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	u.mu.Lock()
	if u.busy() {
		st := u.st
		u.mu.Unlock()
		return st, nil
	}
	u.st.State, u.st.Message = UpdateChecking, ""
	st := u.st
	u.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = u.Check(ctx)
	}()
	return st, nil
}

// Check fragt die neueste Version ab (blockierend).
func (u *Updater) Check(ctx context.Context) error {
	return u.check(ctx, nil)
}

// check fragt die neueste Version ab. Mit prev (automatische Suche) bleibt
// ein Fehlschlag still: nur ein Log-Eintrag, der vorherige Stand bleibt.
func (u *Updater) check(ctx context.Context, prev *UpdateStatus) error {
	rel, err := u.fetchRelease(ctx)
	now := time.Now().UTC()
	if u.S.nowFn != nil {
		now = u.S.nowFn()
	}
	if err != nil {
		if prev != nil {
			u.S.log().Info("automatische Update-Suche fehlgeschlagen", "err", err)
			u.mu.Lock()
			if u.st.State == UpdateChecking {
				u.st.State, u.st.Message = prev.State, prev.Message
			}
			u.mu.Unlock()
			return err
		}
		u.S.log().Warn("Update-Suche fehlgeschlagen", "err", err)
		u.set(func(st *UpdateStatus) {
			st.State = UpdateFailed
			st.Message = "Die Suche nach Updates hat nicht geklappt. Bitte prüfe die Internetverbindung und versuche es später noch einmal."
		})
		return err
	}
	latest := strings.TrimPrefix(rel.Tag, "v")
	avail := newerVersion(latest, u.S.Version)
	u.mu.Lock()
	u.rel = rel
	u.mu.Unlock()
	u.set(func(st *UpdateStatus) {
		st.State = UpdateIdle
		st.Latest = latest
		st.Available = avail
		st.CheckedAt = &now
		st.Notes = shorten(rel.Body, 4000)
		switch {
		case avail:
			st.Message = "Version " + latest + " ist verfügbar."
		case prev != nil && prev.State == UpdateDone:
			// Die Meldung „Update installiert“ bleibt sichtbar.
			st.State, st.Message = prev.State, prev.Message
		default:
			st.Message = "oraOS ist auf dem neuesten Stand."
		}
	})
	return nil
}

// Notifier meldet eine neue Version (notify.Service erfüllt das).
type Notifier interface {
	Notify(ctx context.Context, level, title, msg, source string)
}

// notifiedFile merkt sich, welche Version schon gemeldet wurde – auch über
// Neustarts hinweg, damit dieselbe Meldung nicht täglich erscheint.
const notifiedFile = "notified-version"

// RunAutoCheck sucht nach first und danach alle every nach einer neuen
// Version und meldet jede neue Version genau einmal. Abgefragt wird nur die
// öffentliche Release-Liste; es werden keine Gerätedaten übertragen.
func (u *Updater) RunAutoCheck(ctx context.Context, first, every time.Duration, n Notifier) {
	t := time.NewTimer(first)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if v := u.autoCheck(ctx); v != "" && n != nil && v != u.notified() {
			n.Notify(ctx, "info", "Neue oraOS-Version",
				"Version "+v+" ist verfügbar. Installieren unter System → Update.", "update")
			u.setNotified(v)
		}
		t.Reset(every)
	}
}

// autoCheck sucht still nach Updates und liefert die neue Version (oder "").
func (u *Updater) autoCheck(ctx context.Context) string {
	u.mu.Lock()
	if u.busy() {
		u.mu.Unlock()
		return ""
	}
	prev := u.st
	u.st.State = UpdateChecking
	u.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if u.check(cctx, &prev) != nil {
		return ""
	}
	if st := u.Status(); st.Available {
		return st.Latest
	}
	return ""
}

func (u *Updater) notified() string {
	b, err := os.ReadFile(filepath.Join(u.Dir, notifiedFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (u *Updater) setNotified(v string) {
	if err := os.MkdirAll(u.Dir, 0o700); err != nil {
		u.S.log().Warn("Update-Verzeichnis nicht anlegbar", "err", err)
		return
	}
	if err := os.WriteFile(filepath.Join(u.Dir, notifiedFile), []byte(v+"\n"), 0o600); err != nil {
		u.S.log().Warn("gemeldete Version nicht speicherbar", "err", err)
	}
}

func shorten(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	cut := s[:n]
	for len(cut) > 0 && !utf8Start(cut[len(cut)-1]) {
		cut = cut[:len(cut)-1]
	}
	if len(cut) > 0 {
		cut = cut[:len(cut)-1]
	}
	return cut + " …"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

func (u *Updater) fetchRelease(ctx context.Context) (*release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.API, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "oraOS-updater")
	resp, err := u.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("release-abfrage: HTTP %d", resp.StatusCode)
	}
	var rel release
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAPISize)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("release-abfrage: %w", err)
	}
	if rel.Draft || rel.Prerelease || parseVersion(strings.TrimPrefix(rel.Tag, "v")) == nil {
		return nil, fmt.Errorf("release-abfrage: unbrauchbares Release %q", rel.Tag)
	}
	return &rel, nil
}

// StartInstall lädt das Paket, prüft die Prüfsumme und startet die
// Installation (eigene systemd-Unit, orad wird dabei neu gestartet).
func (u *Updater) StartInstall(ctx context.Context, a plans.Actor) (UpdateStatus, error) {
	if !a.Admin {
		return UpdateStatus{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if u.S.Dev {
		return UpdateStatus{}, svc.Forbidden("dev_mode", "Im Entwicklungsmodus werden keine Updates installiert.")
	}
	u.mu.Lock()
	if u.busy() {
		st := u.st
		u.mu.Unlock()
		return st, nil
	}
	rel := u.rel
	if rel == nil || !u.st.Available {
		u.mu.Unlock()
		return UpdateStatus{}, svc.Conflict("no_update", "Es ist kein Update verfügbar. Bitte zuerst nach Updates suchen.")
	}
	u.st.State, u.st.Message = UpdateDownloading, "Das Update wird geladen …"
	st := u.st
	u.mu.Unlock()
	_ = svc.Audit(ctx, u.S.Store, u.S.log(), a, "system.update", "started", map[string]any{"version": strings.TrimPrefix(rel.Tag, "v")})
	go u.install(rel)
	return st, nil
}

func (u *Updater) fail(msg string, err error) {
	u.S.log().Error("Update fehlgeschlagen", "err", err)
	u.set(func(st *UpdateStatus) { st.State, st.Message = UpdateFailed, msg })
}

func (u *Updater) install(rel *release) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	version := strings.TrimPrefix(rel.Tag, "v")
	debName := "oraos_" + version + "_amd64.deb"
	var deb, sums *releaseAsset
	for i := range rel.Assets {
		switch rel.Assets[i].Name {
		case debName:
			deb = &rel.Assets[i]
		case "SHA256SUMS":
			sums = &rel.Assets[i]
		}
	}
	if deb == nil || sums == nil {
		u.fail("Zu dieser Version gibt es kein passendes Paket.", errors.New("asset fehlt"))
		return
	}
	if err := os.MkdirAll(u.Dir, 0o700); err != nil {
		u.fail("Das Update konnte nicht gespeichert werden.", err)
		return
	}
	sumsBody, err := u.download(ctx, sums.URL, maxSumsSize, nil)
	if err != nil {
		u.fail("Das Update konnte nicht geladen werden. Bitte später noch einmal versuchen.", err)
		return
	}
	want, err := sumFor(sumsBody, debName)
	if err != nil {
		u.fail("Die Prüfsumme des Updates fehlt.", err)
		return
	}
	part := filepath.Join(u.Dir, debName+".part")
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		u.fail("Das Update konnte nicht gespeichert werden.", err)
		return
	}
	h := sha256.New()
	_, err = u.download(ctx, deb.URL, maxDebSize, io.MultiWriter(f, h))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(part)
		u.fail("Das Update konnte nicht geladen werden. Bitte später noch einmal versuchen.", err)
		return
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		_ = os.Remove(part)
		u.fail("Das geladene Update ist beschädigt (Prüfsumme passt nicht). Es wurde nichts installiert.",
			fmt.Errorf("sha256 %s != %s", got, want))
		return
	}
	pending := filepath.Join(u.Dir, PendingDeb)
	if err := os.Rename(part, pending); err != nil {
		u.fail("Das Update konnte nicht gespeichert werden.", err)
		return
	}
	_ = os.Remove(filepath.Join(u.Dir, ResultFile))
	u.set(func(st *UpdateStatus) {
		st.State, st.Message = UpdateInstalling, "Das Update wird installiert. Die Oberfläche ist gleich kurz nicht erreichbar."
	})
	c, err := sysexec.SystemctlUnit("start", "oraos-update.service")
	if err == nil {
		_, err = svc.Do(ctx, u.S.Run, "system.update", c)
	}
	if err != nil {
		u.fail("Die Installation konnte nicht gestartet werden.", err)
		return
	}
	// Normalerweise startet orad während der Installation neu. Scheitert das
	// Skript vorher, steht das Ergebnis in result.json.
	u.watchResult(ctx)
}

func (u *Updater) watchResult(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			u.fail("Die Installation dauert ungewöhnlich lange. Details stehen im Systemprotokoll.", ctx.Err())
			return
		case <-t.C:
			if _, err := os.Stat(filepath.Join(u.Dir, ResultFile)); err != nil {
				continue
			}
			u.mu.Lock()
			u.loadResult()
			st := u.st
			u.mu.Unlock()
			svc.Publish(u.S.Events, "update", st)
			return
		}
	}
}

func (u *Updater) download(ctx context.Context, url string, limit int64, w io.Writer) ([]byte, error) {
	if !strings.HasPrefix(url, u.DownloadPrefix) {
		return nil, fmt.Errorf("download von %q nicht erlaubt", url)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "oraOS-updater")
	resp, err := u.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download: HTTP %d", resp.StatusCode)
	}
	r := io.LimitReader(resp.Body, limit+1)
	if w == nil {
		b, err := io.ReadAll(r)
		if err == nil && int64(len(b)) > limit {
			err = errors.New("download zu groß")
		}
		return b, err
	}
	n, err := io.Copy(w, r)
	if err == nil && n > limit {
		err = errors.New("download zu groß")
	}
	return nil, err
}

// sumFor sucht die Prüfsumme einer Datei in einer SHA256SUMS-Liste.
func sumFor(sums []byte, name string) (string, error) {
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			if _, err := hex.DecodeString(f[0]); err == nil {
				return strings.ToLower(f[0]), nil
			}
		}
	}
	return "", fmt.Errorf("keine prüfsumme für %s", name)
}

// parseVersion zerlegt "1.2.3" (ohne Vorabversionen).
func parseVersion(v string) []int {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" {
			return nil
		}
		out[i] = n
	}
	return out
}

// newerVersion meldet, ob latest neuer als current ist. Eine unbekannte
// laufende Version (z. B. "dev") gilt nicht als veraltet.
func newerVersion(latest, current string) bool {
	l, c := parseVersion(latest), parseVersion(strings.TrimPrefix(current, "v"))
	if l == nil || c == nil {
		return false
	}
	for i := range 3 {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}
