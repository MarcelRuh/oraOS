package system

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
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
	PostCheck       *PostCheck `json:"postCheck,omitempty"`
	Current         string     `json:"current"`
	Latest          string     `json:"latest,omitempty"`
	Available       bool       `json:"available"`
	State           string     `json:"state"`
	Message         string     `json:"message,omitempty"`
	CheckedAt       *time.Time `json:"checkedAt,omitempty"`
	Notes           string     `json:"notes,omitempty"`
	FailurePhase    string     `json:"failurePhase,omitempty"`
	CheckError      string     `json:"checkError,omitempty"`
	RetryAt         *time.Time `json:"retryAt,omitempty"`
	RepairAvailable bool       `json:"repairAvailable,omitempty"`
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
	// Busy prüft vor dem Download und unmittelbar vor der Installation,
	// ob der Neustart von orad einen laufenden Auftrag unterbrechen würde.
	Busy func(context.Context) string
	// Dir ist DataDir/updates (Download und Ergebnis des Skripts).
	Dir string
	// API ist die Adresse der Release-Abfrage (Tests: httptest).
	API string
	// DownloadPrefix begrenzt, woher Pakete geladen werden dürfen.
	DownloadPrefix  string
	Client          *http.Client
	verificationKey ed25519.PublicKey

	postPending bool
	mu          sync.Mutex
	st          UpdateStatus
	packages    PackageStatus
	packageWake chan struct{}
	rel         *release
	paused      *checkFailure // vom Server verlangte Pause, auch für automatische Abfragen
}

// NewUpdater legt den Updater an und übernimmt das Ergebnis eines
// vorherigen Updates (orad wurde dabei neu gestartet).
func NewUpdater(s *Service, dir string) *Updater {
	u := &Updater{S: s, Dir: dir, API: DefaultReleaseAPI, DownloadPrefix: releaseDownload, verificationKey: releaseKey(),
		Client: &http.Client{Timeout: 10 * time.Minute}}
	u.st = UpdateStatus{Current: s.Version, State: UpdateIdle}
	u.loadResult()
	u.loadPostCheck()
	u.packageWake = make(chan struct{}, 1)
	u.packages = u.readPackages()
	if u.packages.running() {
		u.packageWake <- struct{}{}
	}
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
	if u.packages.running() {
		return true
	}
	switch u.st.State {
	case UpdateChecking, UpdateDownloading, UpdateInstalling:
		return true
	}
	return false
}

func (st *UpdateStatus) clearFailure() {
	st.FailurePhase, st.CheckError, st.RetryAt, st.RepairAvailable = "", "", nil, false
}

// Nur ein abgebrochener Installationsversuch mit Paket und Prüfdaten ist
// ein Reparaturkandidat. Das Skript prüft Signatur und Prüfsumme erneut.
func (u *Updater) installationFailed(msg string) {
	u.st.State, u.st.Message = UpdateFailed, msg
	u.st.FailurePhase = "install"
	for name, limit := range map[string]int64{PendingDeb: maxDebSize, "pending.sums": maxSumsSize, "pending.sig": ed25519.SignatureSize} {
		fi, err := os.Lstat(filepath.Join(u.Dir, name))
		if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 || fi.Size() > limit || (name == "pending.sig" && fi.Size() != limit) {
			return
		}
	}
	u.st.RepairAvailable = true
}

// loadResult liest das Ergebnis des Update-Skripts (einmalig nach dem Neustart).
func (u *Updater) loadResult() {
	u.st.clearFailure()
	p := filepath.Join(u.Dir, ResultFile)
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) && u.st.State != UpdateInstalling {
		if _, pendingErr := os.Stat(filepath.Join(u.Dir, PendingDeb)); pendingErr == nil {
			u.installationFailed("Für ein vorbereitetes Update fehlt das Ergebnis. Prüfe Version und Updateprotokoll.")
		}
		return
	}
	var r scriptResult
	if err == nil {
		err = json.Unmarshal(b, &r)
		// The updater writes the success record before restarting orad. The
		// final poll in the old process must leave it for the new service.
		if err != nil || r.State != UpdateDone || u.st.State != UpdateInstalling {
			defer os.Remove(p)
		}
	}
	if err != nil || (r.State != UpdateDone && r.State != UpdateFailed) {
		u.S.log().Error("Update-Ergebnis unlesbar", "err", err, "state", r.State)
		u.installationFailed("Das Installationsergebnis konnte nicht gelesen werden. Prüfe die installierte Version und das Systemprotokoll.")
		u.st.Available, u.st.Notes = false, ""
		return
	}
	switch r.State {
	case UpdateDone:
		if u.st.State != UpdateInstalling && r.Version != "" && strings.TrimPrefix(u.S.Version, "v") == strings.TrimPrefix(r.Version, "v") {
			u.postPending = true
			u.storePostCheck(&PostCheck{Version: u.S.Version})
		}
		u.st.State = UpdateDone
		u.st.Available, u.st.Notes = false, ""
		u.st.Message = "Das Update auf Version " + r.Version + " wurde installiert."
	case UpdateFailed:
		u.installationFailed("Das Update wurde nicht abgeschlossen. Prüfe die installierte Version und das Updateprotokoll.")
		u.S.log().Error("Update fehlgeschlagen", "version", r.Version, "detail", r.Message)
	}
}

// StartCheck sucht im Hintergrund nach einer neuen Version.
func (u *Updater) StartCheck(a plans.Actor) (UpdateStatus, error) {
	if !a.Admin {
		return UpdateStatus{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	u.mu.Lock()
	if u.packages.running() {
		u.mu.Unlock()
		return UpdateStatus{}, svc.Conflict("update_busy", "Debian-Pakete werden gerade geprüft oder installiert.")
	}
	if u.busy() {
		st := u.st
		u.mu.Unlock()
		return st, nil
	}
	u.st.clearFailure()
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
	_, err := u.check(ctx, nil)
	return err
}

// check fragt die neueste Version ab. Mit prev (automatische Suche) bleibt
// ein Fehlschlag still: nur ein Log-Eintrag, der vorherige Stand bleibt.
func (u *Updater) check(ctx context.Context, prev *UpdateStatus) (string, error) {
	rel, err := u.fetchRelease(ctx)
	now := u.checkTime()
	if err != nil {
		if prev != nil {
			u.S.log().Info("automatische Update-Suche fehlgeschlagen", "err", err)
			u.set(func(st *UpdateStatus) {
				st.State, st.Message = prev.State, prev.Message
				st.FailurePhase, st.CheckError = prev.FailurePhase, prev.CheckError
				st.RetryAt, st.RepairAvailable = prev.RetryAt, prev.RepairAvailable
			})
			return "", err
		}
		u.S.log().Warn("Update-Suche fehlgeschlagen", "err", err)
		u.set(func(st *UpdateStatus) {
			st.State, st.Message = UpdateFailed, checkMessage(err)
			st.FailurePhase, st.CheckError = "check", err.kind
			st.RetryAt, st.RepairAvailable = err.retryAt, false
		})
		return "", err
	}
	latest := strings.TrimPrefix(rel.Tag, "v")
	newer := newerVersion(latest, u.S.Version)
	deb, sums, sig := rel.packages()
	avail := newer && deb != nil && sums != nil && sig != nil
	var notes string
	if avail {
		notes = releaseNotes(rel.Body, latest)
	}
	u.set(func(st *UpdateStatus) {
		u.rel = rel
		st.clearFailure()
		st.State = UpdateIdle
		st.Latest = latest
		st.Available = avail
		st.CheckedAt = &now
		st.Notes = notes
		switch {
		case avail:
			st.Message = "Version " + latest + " ist verfügbar."
		case newer:
			st.CheckError = "unavailable"
			st.Message = "Für Version " + latest + " fehlt ein eindeutiges Paket mit Signatur für " + runtime.GOARCH + "."
		case prev != nil && prev.State == UpdateDone:
			// Die Meldung „Update installiert“ bleibt sichtbar.
			st.State, st.Message = prev.State, prev.Message
		default:
			st.Message = "oraOS ist auf dem neuesten Stand."
		}
	})
	// Beim Veröffentlichen des Ereignisses kann schon die nächste Suche
	// beginnen. Nur die Version aus dieser Antwort zurückgeben.
	if avail {
		return latest, nil
	}
	if newer && prev != nil {
		return "", &checkFailure{kind: "unavailable", cause: errors.New("kein eindeutiges Paket mit Signatur")}
	}
	return "", nil
}

// Notifier meldet eine neue Version (notify.Service erfüllt das).
type Notifier interface {
	Notify(ctx context.Context, level, title, msg, source string)
}

// notifiedFile merkt sich, welche Version schon gemeldet wurde – auch über
// Neustarts hinweg, damit dieselbe Meldung nicht täglich erscheint.
const notifiedFile = "notified-version"

// errUpdaterBusy: es wird gerade von Hand gesucht oder installiert.
var errUpdaterBusy = errors.New("updater beschäftigt")

// autoCheck sucht still nach Updates und liefert die neue Version (oder "").
// Fehlschläge bleiben still: nur ein Log-Eintrag, der vorherige Stand bleibt.
func (u *Updater) autoCheck(ctx context.Context) (string, error) {
	u.mu.Lock()
	if u.busy() {
		u.mu.Unlock()
		return "", errUpdaterBusy
	}
	prev := u.st
	u.st.clearFailure()
	u.st.State, u.st.Message = UpdateChecking, ""
	u.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return u.check(cctx, &prev)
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

// Änderungen eines Releases: höchstens maxNotes Zeilen mit je maxNoteLen Zeichen.
const (
	maxNotes   = 5
	maxNoteLen = 200
)

var (
	notesHeading = regexp.MustCompile(`^#{1,6}\s+Neu in v?(\S+)$`)
	notesEnd     = regexp.MustCompile(`^#{1,6}\s+(Neu in|Getestet|Für Entwickler|Variante 1|Installation)(\s|:|$)`)
	mdLink       = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	mdMarks      = strings.NewReplacer("**", "", "`", "")
)

// releaseNotes macht aus dem Text eines Releases die Änderungen für die
// Oberfläche: reiner Text, je Zeile ein Punkt mit „• “. Neue Releases bestehen
// nur aus einer kurzen Liste. Bis v0.32.3 standen die Änderungen unter „Neu in
// vX.Y.Z“ vor der Installationsanleitung; davon bleibt der einleitende Absatz
// (oder, wenn er fehlt, die ersten Punkte). Einfacher Text bleibt erhalten,
// eine Anleitung ohne Änderungen ergibt "".
func releaseNotes(body, version string) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	news, first := -1, -1 // Überschrift „Neu in …“, erste Überschrift/Code
	for i, l := range lines {
		l = strings.TrimSpace(l)
		if first < 0 && (strings.HasPrefix(l, "#") || strings.HasPrefix(l, "```")) {
			first = i
		}
		if m := notesHeading.FindStringSubmatch(l); m != nil && m[1] == version {
			news = i
			break
		}
	}
	switch {
	case news >= 0:
		lines = lines[news+1:]
	case first >= 0:
		lines = lines[:first]
	}

	var lead, items []string
	leadDone, open := false, false // open: Folgezeilen gehören zum letzten Punkt
	for _, l := range lines {
		text := strings.TrimSpace(l)
		if notesEnd.MatchString(text) || strings.HasPrefix(text, "oraOS macht aus einem PC") {
			break // nächste Version, Testbericht oder Anleitung
		}
		item, isItem := bullet(text)
		nested := strings.HasPrefix(l, "  ") || strings.HasPrefix(l, "\t")
		switch {
		case text == "" || text[0] == '>' || text[0] == '#':
			leadDone, open = leadDone || len(lead) > 0, false
		case isItem:
			if open = !nested; open {
				items = append(items, item)
			}
		case open:
			// Überlange Fortsetzungen nicht immer wieder zusammenkopieren.
			if len(items[len(items)-1]) <= 4*maxNoteLen {
				items[len(items)-1] += " " + text
			}
		case news >= 0 && !leadDone && len(items) == 0:
			lead = append(lead, text)
		case first < 0:
			lead = append(lead, text)
		}
	}

	prefix := "• "
	switch {
	case news >= 0 && len(lead) > 0:
		items = []string{strings.Join(lead, " ")}
	case len(items) == 0:
		items, prefix = lead, ""
	}
	var out []string
	for _, it := range items {
		if len(out) == maxNotes {
			break
		}
		if it = plainNote(it); it != "" {
			out = append(out, prefix+it)
		}
	}
	return strings.Join(out, "\n")
}

// bullet liefert den Text eines Listenpunkts.
func bullet(s string) (string, bool) {
	for _, p := range []string{"- ", "* ", "• "} {
		if t, ok := strings.CutPrefix(s, p); ok {
			return t, true
		}
	}
	return "", false
}

// plainNote entfernt Markdown und kürzt lange Texte an einer Wortgrenze.
func plainNote(s string) string {
	s = mdMarks.Replace(mdLink.ReplaceAllString(s, "$1"))
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= maxNoteLen {
		return s
	}
	cut := string(r[:maxNoteLen-2])
	if i := strings.LastIndexByte(cut, ' '); i > 0 {
		cut = cut[:i]
	}
	return cut + " …"
}

// StartInstall lädt das Paket, prüft die Prüfsumme und startet die
// Installation (eigene systemd-Unit, orad wird dabei neu gestartet).
func (u *Updater) StartInstall(ctx context.Context, a plans.Actor) (UpdateStatus, error) {
	return u.startInstall(ctx, a, "")
}

// Der Zeitplan darf nur die gerade geprüfte Version selbst starten.
// Manuelle Anfragen erhalten wie bisher den laufenden Stand.
func (u *Updater) startInstall(ctx context.Context, a plans.Actor, expected string) (UpdateStatus, error) {
	if !a.Admin {
		return UpdateStatus{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if u.S.Dev {
		return UpdateStatus{}, svc.Forbidden("dev_mode", "Im Entwicklungsmodus werden keine Updates installiert.")
	}
	// Der Zeitplan prüft bereits vor dem Aufruf. Die Abfrage kann
	// auf die Datenbank zugreifen, deshalb außerhalb von u.mu.
	var blocked string
	if expected == "" && u.Busy != nil {
		blocked = u.Busy(ctx)
	}
	u.mu.Lock()
	if expected != "" && (u.busy() || u.st.Latest != expected || !u.st.Available) {
		u.mu.Unlock()
		return UpdateStatus{}, errUpdaterBusy
	}
	if u.packages.running() {
		u.mu.Unlock()
		return UpdateStatus{}, svc.Conflict("update_busy", "Debian-Pakete werden gerade geprüft oder installiert.")
	}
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
	if blocked != "" {
		u.mu.Unlock()
		return UpdateStatus{}, svc.Conflict("update_busy", blocked+" Versuche das Update danach erneut.")
	}
	u.st.clearFailure()
	u.st.State, u.st.Message = UpdateDownloading, "Das Update wird geladen …"
	st := u.st
	u.mu.Unlock()
	_ = svc.Audit(ctx, u.S.Store, u.S.log(), a, "system.update", "started", map[string]any{"version": strings.TrimPrefix(rel.Tag, "v")})
	go u.install(rel)
	return st, nil
}

func (u *Updater) fail(msg string, err error) {
	u.S.log().Error("Update fehlgeschlagen", "err", err)
	u.set(func(st *UpdateStatus) {
		st.clearFailure()
		st.FailurePhase = "download"
		if st.State == UpdateInstalling {
			st.FailurePhase = "install"
		}
		st.State, st.Message = UpdateFailed, msg
	})
}

// packages liefert nur eindeutige Dateien. Die CPU des Builds ist bei
// plattformübergreifenden Builds nicht die CPU des Zielsystems.
func (rel *release) packages() (deb, sums, sig *releaseAsset) {
	name := "oraos_" + strings.TrimPrefix(rel.Tag, "v") + "_" + runtime.GOARCH + ".deb"
	for i := range rel.Assets {
		a := &rel.Assets[i]
		var target **releaseAsset
		switch a.Name {
		case name:
			target = &deb
		case "SHA256SUMS":
			target = &sums
		case "SHA256SUMS.sig":
			target = &sig
		default:
			continue
		}
		if *target != nil {
			return nil, nil, nil
		}
		*target = a
	}
	return
}

func (u *Updater) install(rel *release) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	deb, sums, sig := rel.packages()
	if deb == nil || sums == nil || sig == nil {
		u.fail("Zu dieser Version gibt es kein eindeutiges Paket mit Signatur.", errors.New("asset fehlt oder doppelt"))
		return
	}
	debName := deb.Name
	if err := os.MkdirAll(u.Dir, 0o700); err != nil {
		u.fail("Das Update konnte nicht gespeichert werden.", err)
		return
	}
	sumsBody, err := u.download(ctx, sums.URL, maxSumsSize, nil)
	if err != nil {
		u.fail("Das Update konnte nicht geladen werden. Bitte später noch einmal versuchen.", err)
		return
	}
	signature, err := u.download(ctx, sig.URL, ed25519.SignatureSize, nil)
	if err != nil {
		u.fail("Die Signatur des Updates konnte nicht geladen werden.", err)
		return
	}
	if len(u.verificationKey) != ed25519.PublicKeySize || !ed25519.Verify(u.verificationKey, sumsBody, signature) {
		u.fail("Die Signatur des Updates ist ungültig. Es wurde nichts installiert.", errors.New("Signaturprüfung fehlgeschlagen"))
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
	if err == nil {
		err = f.Sync()
	}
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
	// Auch während eines längeren Downloads können neue Sicherungen
	// beginnen. In diesem Fall kein Paket für den Installer bereitstellen.
	if u.Busy != nil {
		if why := u.Busy(ctx); why != "" {
			_ = os.Remove(part)
			u.fail("Das Update wurde nicht installiert. "+why+" Versuche es danach erneut.", errors.New(why))
			return
		}
	}
	// Bei einem abgebrochenen apt-Lauf lässt sich das Paket lokal erneut
	// verifizieren. Die Prüfdaten vor dem Paket bereitstellen.
	for name, body := range map[string][]byte{"pending.sums": sumsBody, "pending.sig": signature} {
		dst := filepath.Join(u.Dir, name)
		if err := writeProof(dst, body); err != nil {
			_ = os.Remove(part)
			u.fail("Die Prüfdaten konnten nicht gespeichert werden.", err)
			return
		}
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

func writeProof(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".proof-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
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
	var hash string
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 2 && strings.TrimPrefix(f[1], "*") == name {
			if _, err := hex.DecodeString(f[0]); err != nil || len(f[0]) != 64 || len(f) != 2 || hash != "" {
				return "", fmt.Errorf("ungültige oder mehrdeutige Prüfsumme für %s", name)
			}
			hash = strings.ToLower(f[0])
		}
	}
	if sc.Err() != nil || hash == "" {
		return "", fmt.Errorf("keine Prüfsumme für %s", name)
	}
	return hash, nil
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
