package apps

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Update-Prüfung für App-Images: Katalog-Apps laufen auf „latest“ bzw. dem
// Tag, den der Hersteller empfiehlt. oraOS fragt täglich bei der Registry
// nach, ob hinter dem Tag ein neueres Image steckt, und meldet es mit der
// Versionsnummer. Aktualisiert wird per Knopf oder – pro App einstellbar –
// automatisch nach der täglichen Prüfung.

const (
	settingUpdates    = "apps.updates"
	settingAutoUpdate = "apps.autoupdate"
	// EventUpdates meldet ein neues Ergebnis der Update-Prüfung.
	EventUpdates = "apps.updates"
	// UpdateCheckTime ist die Uhrzeit der täglichen Prüfung (Ortszeit).
	UpdateCheckTime = "05:00"
	// updateRetry ist der Abstand für einen neuen Versuch nach einem Fehler.
	updateRetry = time.Hour
	// versionCacheMax begrenzt den Zwischenspeicher der Versionsnummern.
	versionCacheMax = 400
)

// Notifier verschickt Benachrichtigungen (Glocke, E-Mail …).
type Notifier interface {
	Notify(ctx context.Context, level, title, msg, source string)
}

// SystemActor führt automatische Updates aus.
var SystemActor = plans.Actor{UserName: "system", IP: "-", Admin: true}

// UpdateState ist das gespeicherte Ergebnis der Update-Prüfung.
type UpdateState struct {
	// CheckedAt: letzte erfolgreiche Prüfung (Unix-Sekunden).
	CheckedAt int64 `json:"checkedAt"`
	// TriedAt: letzter Versuch (auch ohne Erfolg).
	TriedAt int64                `json:"triedAt"`
	Error   string               `json:"error,omitempty"`
	Apps    map[string]AppUpdate `json:"apps"`
	// Versions merkt sich Versionsnummern je Image-Digest
	// („registry/repo@sha256:…“), damit sie nur einmal nachgeschlagen werden.
	Versions map[string]string `json:"versions,omitempty"`
}

// AppUpdate ist das Ergebnis für eine App.
type AppUpdate struct {
	Available bool `json:"available"`
	// Current und New sind die Versionsnummern des Haupt-Images (leer =
	// unbekannt).
	Current string `json:"current,omitempty"`
	New     string `json:"new,omitempty"`
	// Key kennzeichnet das neue Image (für „nur einmal melden“).
	Key      string `json:"key,omitempty"`
	Notified string `json:"notified,omitempty"`
	Error    string `json:"error,omitempty"`
	// Blocked: Es gibt eine neue Version, aber nicht für dieses Gerät.
	Blocked *Localized `json:"blocked,omitempty"`
}

// UpdatesView geht an die Oberfläche.
type UpdatesView struct {
	CheckedAt int64 `json:"checkedAt"`
	Checking  bool  `json:"checking"`
	// Disabled: "" (tägliche Prüfung aktiv), "dev" oder "off". Von Hand
	// prüfen geht immer.
	Disabled string `json:"disabled,omitempty"`
	NextRun  int64  `json:"nextRun"`
	Error    string `json:"error,omitempty"`
	// Available zählt die Apps mit Update.
	Available int `json:"available"`
}

// updates ist der Zustand im Speicher (zusätzlich zur Datenbank).
type updates struct {
	mu       sync.Mutex
	state    *UpdateState
	auto     map[string]bool
	checking bool
	reg      *Registry
	// platforms: Image mit Digest → Architekturen (siehe digestPlatforms).
	platforms map[string][]string
	// sched liefert die nächste geplante Prüfung (vom UpdateChecker).
	disabled string
	next     func(ctx context.Context) time.Time
}

func (s *Service) registry() *Registry {
	s.upd.mu.Lock()
	defer s.upd.mu.Unlock()
	if s.upd.reg == nil {
		if s.Registry != nil {
			s.upd.reg = s.Registry
		} else {
			s.upd.reg = &Registry{Client: newRegistryClient()}
		}
	}
	return s.upd.reg
}

// loadState liefert eine Kopie des gespeicherten Ergebnisses. Aufrufer hält
// s.upd.mu.
func (s *Service) loadStateLocked(ctx context.Context) UpdateState {
	if s.upd.state == nil {
		st := UpdateState{}
		if raw, ok, err := s.Store.Setting(ctx, settingUpdates); err == nil && ok {
			if err := json.Unmarshal([]byte(raw), &st); err != nil {
				s.log().Warn("Update-Status unlesbar", "err", err)
				st = UpdateState{}
			}
		}
		s.upd.state = &st
	}
	cp := *s.upd.state
	cp.Apps = make(map[string]AppUpdate, len(s.upd.state.Apps))
	for k, v := range s.upd.state.Apps {
		cp.Apps[k] = v
	}
	cp.Versions = make(map[string]string, len(s.upd.state.Versions))
	for k, v := range s.upd.state.Versions {
		cp.Versions[k] = v
	}
	return cp
}

func (s *Service) saveStateLocked(ctx context.Context, st UpdateState) {
	if len(st.Versions) > versionCacheMax {
		st.Versions = map[string]string{}
	}
	s.upd.state = &st
	b, _ := json.Marshal(st)
	if err := s.Store.SetSetting(ctx, settingUpdates, string(b)); err != nil {
		s.log().Warn("Update-Status konnte nicht gespeichert werden", "err", err)
	}
}

func (s *Service) autoLocked(ctx context.Context) map[string]bool {
	if s.upd.auto == nil {
		m := map[string]bool{}
		if raw, ok, err := s.Store.Setting(ctx, settingAutoUpdate); err == nil && ok {
			_ = json.Unmarshal([]byte(raw), &m)
		}
		s.upd.auto = m
	}
	return s.upd.auto
}

// appUpdate liefert das Prüfergebnis und die Auto-Update-Einstellung einer App.
func (s *Service) appUpdate(ctx context.Context, id string) (AppUpdate, bool) {
	s.upd.mu.Lock()
	defer s.upd.mu.Unlock()
	if s.upd.state == nil {
		s.loadStateLocked(ctx)
	}
	return s.upd.state.Apps[id], s.autoLocked(ctx)[id]
}

// SetAutoUpdate schaltet die automatische Aktualisierung einer App.
func (s *Service) SetAutoUpdate(ctx context.Context, a plans.Actor, id string, enabled bool) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return err
	}
	if _, err := s.appByID(ctx, id); err != nil {
		return err
	}
	s.upd.mu.Lock()
	m := s.autoLocked(ctx)
	if enabled {
		m[id] = true
	} else {
		delete(m, id)
	}
	b, _ := json.Marshal(m)
	err := s.Store.SetSetting(ctx, settingAutoUpdate, string(b))
	s.upd.mu.Unlock()
	if err != nil {
		return err
	}
	s.audit(ctx, a, "app.autoupdate", "changed", map[string]any{"id": id, "enabled": enabled})
	s.publish(id)
	return nil
}

// forgetUpdates entfernt die Update-Angaben einer gelöschten App.
func (s *Service) forgetUpdates(ctx context.Context, id string) {
	s.upd.mu.Lock()
	defer s.upd.mu.Unlock()
	st := s.loadStateLocked(ctx)
	if _, ok := st.Apps[id]; ok {
		delete(st.Apps, id)
		s.saveStateLocked(ctx, st)
	}
	m := s.autoLocked(ctx)
	if m[id] {
		delete(m, id)
		b, _ := json.Marshal(m)
		_ = s.Store.SetSetting(ctx, settingAutoUpdate, string(b))
	}
}

// UpdatesStatus liefert den Stand der Update-Prüfung.
func (s *Service) UpdatesStatus(ctx context.Context) UpdatesView {
	s.upd.mu.Lock()
	defer s.upd.mu.Unlock()
	st := s.loadStateLocked(ctx)
	v := UpdatesView{CheckedAt: st.CheckedAt, Checking: s.upd.checking, Error: st.Error, Disabled: s.upd.disabled}
	if s.upd.disabled == "" && s.upd.next != nil {
		v.NextRun = s.upd.next(ctx).Unix()
	}
	for _, a := range st.Apps {
		if a.Available {
			v.Available++
		}
	}
	return v
}

// StartUpdateCheck startet eine Prüfung im Hintergrund (von Hand).
func (s *Service) StartUpdateCheck(ctx context.Context, a plans.Actor) error {
	if !a.Admin {
		return svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if err := s.ready(); err != nil {
		return err
	}
	s.upd.mu.Lock()
	if s.upd.checking {
		s.upd.mu.Unlock()
		return nil
	}
	s.upd.checking = true
	s.upd.mu.Unlock()
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		s.setChecking(false)
		return svc.Unavailable("shutting_down", "oraOS fährt gerade herunter.", nil)
	}
	s.wg.Add(1)
	s.mu.Unlock()
	svc.Publish(s.Events, EventUpdates, map[string]any{"checking": true})
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		defer cancel()
		if _, err := s.checkUpdates(ctx); err != nil {
			s.log().Warn("App-Update-Prüfung fehlgeschlagen", "err", err)
		}
	}()
	return nil
}

func (s *Service) setChecking(v bool) {
	s.upd.mu.Lock()
	s.upd.checking = v
	s.upd.mu.Unlock()
}

// CheckUpdates prüft alle Apps (blockierend). Liefert die Apps, für die
// jetzt ein Update bereitsteht.
func (s *Service) CheckUpdates(ctx context.Context) ([]string, error) {
	s.upd.mu.Lock()
	if s.upd.checking {
		s.upd.mu.Unlock()
		return nil, errors.New("Prüfung läuft schon")
	}
	s.upd.checking = true
	s.upd.mu.Unlock()
	return s.checkUpdates(ctx)
}

// checkUpdates erwartet s.upd.checking = true und setzt es zurück.
func (s *Service) checkUpdates(ctx context.Context) ([]string, error) {
	defer func() {
		s.setChecking(false)
		svc.Publish(s.Events, EventUpdates, map[string]any{"checking": false})
		svc.Publish(s.Events, EventChanged, map[string]any{})
	}()
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	s.upd.mu.Lock()
	st := s.loadStateLocked(ctx)
	s.upd.mu.Unlock()

	results := map[string]AppUpdate{}
	checked, failed := 0, 0
	var firstErr string
	for _, app := range all {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if app.State == StateInstalling || app.State == StateRemoving {
			if prev, ok := st.Apps[app.ID]; ok {
				results[app.ID] = prev
			}
			continue
		}
		r, n, bad := s.checkApp(ctx, app.ID, st.Apps[app.ID], st.Versions)
		checked += n
		failed += bad
		if r.Error != "" && firstErr == "" {
			firstErr = r.Error
		}
		results[app.ID] = r
	}

	s.upd.mu.Lock()
	defer s.upd.mu.Unlock()
	cur := s.loadStateLocked(ctx)
	now := s.now().Unix()
	cur.TriedAt = now
	if checked == 0 && failed > 0 {
		// Keine Registry erreichbar: altes Ergebnis behalten.
		cur.Error = "Die Registries der Apps waren nicht erreichbar: " + firstErr
		s.saveStateLocked(ctx, cur)
		return nil, errors.New(cur.Error)
	}
	cur.CheckedAt, cur.Error = now, ""
	if failed > 0 {
		cur.Error = "Nicht alle Apps konnten geprüft werden: " + firstErr
	}
	for k, v := range st.Versions {
		cur.Versions[k] = v
	}
	// Apps, die es nicht mehr gibt, fallen heraus.
	apps := map[string]AppUpdate{}
	var found []string
	for id, r := range results {
		r.Notified = cur.Apps[id].Notified
		if r.Available && r.Key != "" && r.Key != r.Notified {
			found = append(found, id)
			r.Notified = r.Key
		}
		apps[id] = r
	}
	cur.Apps = apps
	s.saveStateLocked(ctx, cur)
	sort.Strings(found)
	return found, nil
}

// composeImages liest die Images eines Projekts aus „compose config“ und
// nennt den Haupt-Dienst (gleichnamig zur App, „app“ oder der erste).
func composeImages(raw []byte, id string) (images map[string]string, main string, err error) {
	var doc struct {
		Services map[string]struct {
			Image string `json:"image"`
		} `json:"services"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, "", err
	}
	images = map[string]string{}
	names := make([]string, 0, len(doc.Services))
	for n, sv := range doc.Services {
		if sv.Image != "" {
			images[n] = sv.Image
			names = append(names, n)
		}
	}
	sort.Strings(names)
	switch {
	case images[id] != "":
		main = id
	case images["app"] != "":
		main = "app"
	case len(names) > 0:
		main = names[0]
	}
	return images, main, nil
}

type localImage struct {
	// Architecture ist leer, wenn Docker sie nicht nennt.
	Architecture string   `json:"Architecture"`
	RepoDigests  []string `json:"RepoDigests"`
	Config       struct {
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
}

func (s *Service) inspectImage(ctx context.Context, ref string) (localImage, error) {
	var li localImage
	c, err := sysexec.ImageInspect(ref)
	if err != nil {
		return li, err
	}
	res, err := svc.Do(ctx, s.Run, "app.image", c)
	if err != nil {
		return li, err
	}
	err = json.Unmarshal(res.Stdout, &li)
	return li, err
}

// checkApp prüft die Images einer App. Liefert das Ergebnis, die Zahl der
// geprüften und der gescheiterten Images.
func (s *Service) checkApp(ctx context.Context, id string, prev AppUpdate, versions map[string]string) (AppUpdate, int, int) {
	keep := AppUpdate{Current: prev.Current}
	raw, err := s.composeConfig(ctx, id)
	if err != nil {
		return keep, 0, 0 // Dateien fehlen oder fehlerhaft – die App zeigt das selbst
	}
	images, main, err := composeImages(raw, id)
	if err != nil {
		return keep, 0, 0
	}
	platform := map[string]string{}
	if list, err := serviceImages(raw); err == nil {
		for _, i := range list {
			platform[i.Service] = i.Platform
		}
	}
	// Nach einer Rücksetzung zeigt das lokale Tag noch auf das neue Image.
	// Bei fest gestarteten Containern deshalb den Digest des Containers prüfen.
	pinned := map[string]string{}
	if entries, err := s.projectEntries(ctx, id); err == nil {
		for _, e := range entries {
			if matchesRepo(images[e.Service], e.Image) {
				pinned[e.Service] = e.Image
			}
		}
	}
	var r AppUpdate
	reg := s.registry()
	refs := map[string]bool{}
	var keys []string
	checked, failed, blocked := 0, 0, Localized{}
	for _, svcName := range append([]string{main}, sortedKeys(images)...) {
		ref := images[svcName]
		if ref == "" || refs[ref] {
			continue
		}
		refs[ref] = true
		ir, ok := parseImageRef(ref)
		if !ok {
			continue // fest per Digest oder unbekannt
		}
		localRef := ref
		if pin := pinned[svcName]; pin != "" {
			localRef = pin
		}
		li, err := s.inspectImage(ctx, localRef)
		if err != nil {
			continue // noch nicht geladen
		}
		var local []string
		for _, rd := range li.RepoDigests {
			if k, d, ok := repoDigest(rd); ok && k == ir.key() {
				local = append(local, d)
			}
		}
		if len(local) == 0 {
			continue // selbst gebaut – nichts zu vergleichen
		}
		isMain := svcName == main
		if isMain {
			r.Current = labelVersion(li.Config.Labels)
			if r.Current == "" {
				r.Current = s.cachedVersion(ctx, reg, ir, local[0], versions, true)
			}
		}
		remote, err := reg.Digest(ctx, ir)
		if err != nil {
			failed++
			if r.Error == "" {
				r.Error = errText(err)
			}
			continue
		}
		checked++
		if slices.Contains(local, remote) {
			continue
		}
		// Ein Update, das hier nicht läuft, bietet oraOS gar nicht erst an.
		if has, err := s.digestPlatforms(ctx, ir, remote); err != nil {
			s.log().Debug("Architektur nicht prüfbar", "image", ref, "err", err)
		} else if msg := s.fits(serviceImage{svcName, ref, platform[svcName]}, has); msg.De != "" {
			blocked = msg
			continue
		}
		r.Available = true
		keys = append(keys, ir.key()+":"+ir.Tag+"@"+remote)
		if isMain {
			r.New = s.cachedVersion(ctx, reg, ir, remote, versions, false)
		}
	}
	if blocked.De != "" {
		// Die Dienste einer App gehören zusammen: kein halbes Update.
		s.log().Warn("App-Update passt nicht zu diesem Gerät", "app", id, "grund", blocked.De)
		r.Available, r.New, r.Blocked, keys = false, "", &blocked, nil
	}
	if r.Available && r.New == r.Current {
		r.New = ""
	}
	sort.Strings(keys)
	r.Key = strings.Join(keys, ",")
	return r, checked, failed
}

// cachedVersion liefert die Versionsnummer zu einem Digest aus dem
// Zwischenspeicher oder fragt die Registry. hubOnly: nur über die
// Docker-Hub-API (zählt dort nicht als Pull).
func (s *Service) cachedVersion(ctx context.Context, reg *Registry, ir imageRef, digest string, versions map[string]string, hubOnly bool) string {
	key := ir.key() + "@" + digest
	if v, ok := versions[key]; ok {
		return v
	}
	var v string
	var err error
	switch {
	case hubOnly && !ir.hub():
		return ""
	case hubOnly:
		v, err = reg.hubVersion(ctx, ir, digest)
	default:
		v, err = reg.Version(ctx, ir, digest)
	}
	if err != nil {
		s.log().Debug("Versionsnummer nicht gefunden", "image", ir.key(), "err", err)
		return ""
	}
	versions[key] = v
	return v
}

func errText(err error) string {
	var re *errRegistry
	if errors.As(err, &re) {
		return re.msg
	}
	var ne interface{ Timeout() bool }
	if errors.As(err, &ne) && ne.Timeout() {
		return "Zeitüberschreitung bei der Registry."
	}
	msg := err.Error()
	if strings.Contains(msg, "nicht öffentlich") || strings.Contains(msg, "no such host") || strings.Contains(msg, "connection refused") || strings.Contains(msg, "network is unreachable") {
		return "Keine Verbindung zur Registry."
	}
	return "Die Registry ist nicht erreichbar."
}

// afterUpdate wird nach einem erfolgreichen Update aufgerufen: alte Images
// aufräumen und die App neu prüfen (ohne Meldung).
func (s *Service) afterUpdate(ctx context.Context, id string) {
	if _, err := svc.Do(ctx, s.Run, "app.prune", sysexec.ImagePrune()); err != nil {
		s.log().Warn("Alte Images konnten nicht entfernt werden", "err", err)
	}
	s.refreshVersion(ctx, id)
}

// refreshVersion prüft eine einzelne App neu (ohne Meldung): Versionsnummer
// des laufenden Images und ob es schon etwas Neueres gibt. So steht die
// echte Version auch bei „latest“ gleich nach der Installation in der
// Oberfläche – nicht erst nach der nächsten täglichen Prüfung.
func (s *Service) refreshVersion(ctx context.Context, id string) {
	s.upd.mu.Lock()
	st := s.loadStateLocked(ctx)
	prev := st.Apps[id]
	s.upd.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	r, checked, _ := s.checkApp(cctx, id, prev, st.Versions)
	if checked == 0 {
		// Offline: wenigstens die alte Meldung entfernen. Die Nummer aus
		// dem Image-Label gilt auch ohne Registry.
		cur := r.Current
		r = AppUpdate{Current: prev.Current}
		if prev.New != "" {
			r.Current = prev.New
		}
		if cur != "" {
			r.Current = cur
		}
	}
	if _, err := s.Store.AppByID(ctx, id); err != nil {
		return // inzwischen gelöscht
	}
	s.upd.mu.Lock()
	defer s.upd.mu.Unlock()
	cur := s.loadStateLocked(ctx)
	r.Notified = prev.Notified
	if r.Available && r.Key != "" {
		r.Notified = r.Key // gerade erst installiert – nicht gleich melden
	}
	cur.Apps[id] = r
	for k, v := range st.Versions {
		cur.Versions[k] = v
	}
	s.saveStateLocked(ctx, cur)
}

// refreshLater ermittelt die Version einer App im Hintergrund (nach
// Installation, Änderung oder Wiederherstellung) und meldet sie der
// Oberfläche.
func (s *Service) refreshLater(id string) {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		s.refreshVersion(ctx, id)
		s.publish(id)
	}()
}

// refreshMissing ermittelt die Version aller Apps, die noch nie geprüft
// wurden (z. B. installiert vor dieser oraOS-Version).
func (s *Service) refreshMissing(ctx context.Context) {
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return
	}
	s.upd.mu.Lock()
	st := s.loadStateLocked(ctx)
	s.upd.mu.Unlock()
	for _, app := range all {
		if ctx.Err() != nil {
			return
		}
		if _, ok := st.Apps[app.ID]; ok || s.isBusy(app.ID) {
			continue
		}
		if app.State == StateInstalling || app.State == StateRemoving || app.State == StateUpdating {
			continue
		}
		s.refreshVersion(ctx, app.ID)
		s.publish(app.ID)
	}
}

// AutoUpdateIDs liefert die Apps mit eingeschalteter automatischer
// Aktualisierung, für die ein Update bereitsteht (Image oder Katalog).
func (s *Service) autoUpdateIDs(ctx context.Context) []string {
	all, err := s.Store.ListApps(ctx)
	if err != nil {
		return nil
	}
	var cat *Catalog
	if c, err := s.catalog(); err == nil {
		cat = c
	}
	s.upd.mu.Lock()
	auto := s.autoLocked(ctx)
	st := s.loadStateLocked(ctx)
	s.upd.mu.Unlock()
	var ids []string
	for _, a := range all {
		if !auto[a.ID] {
			continue
		}
		avail := st.Apps[a.ID].Available
		if !a.Custom && cat != nil {
			if m, ok := cat.Get(a.CatalogID); ok && m.Version != a.Version && a.Version != "" {
				avail = true
			}
		}
		if avail {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

// UpdateChecker prüft täglich um UpdateCheckTime auf App-Updates, meldet
// neue Versionen und aktualisiert Apps mit automatischer Aktualisierung.
type UpdateChecker struct {
	S      *Service
	Notify Notifier
	// Disabled: "dev" oder "off" schaltet die tägliche Prüfung ab (von Hand
	// prüfen geht weiter).
	Disabled string
	// Busy nennt einen Grund, warum gerade nicht aktualisiert werden soll
	// (z. B. eine laufende Sicherung), sonst "".
	Busy     func(ctx context.Context) string
	Location func(ctx context.Context) *time.Location
	Now      func() time.Time

	runMu sync.Mutex
}

func (u *UpdateChecker) now() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now()
}

func (u *UpdateChecker) loc(ctx context.Context) *time.Location {
	if u.Location != nil {
		if l := u.Location(ctx); l != nil {
			return l
		}
	}
	if u.S.Timezone != nil {
		if l, err := time.LoadLocation(u.S.Timezone(ctx)); err == nil {
			return l
		}
	}
	return time.UTC
}

// slot liefert die letzte fällige Prüfzeit (heute oder gestern 05:00).
func (u *UpdateChecker) slot(ctx context.Context) time.Time {
	now := u.now().In(u.loc(ctx))
	h, m := 5, 0
	if t, err := time.Parse("15:04", UpdateCheckTime); err == nil {
		h, m = t.Hour(), t.Minute()
	}
	s := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	if now.Before(s) {
		s = s.AddDate(0, 0, -1)
	}
	return s
}

// Attach meldet den Zeitplan beim Service an (für UpdatesStatus).
func (u *UpdateChecker) Attach() {
	u.S.upd.mu.Lock()
	defer u.S.upd.mu.Unlock()
	u.S.upd.disabled = u.Disabled
	u.S.upd.next = func(ctx context.Context) time.Time { return u.slot(ctx).AddDate(0, 0, 1) }
}

// Run prüft nach first und danach jede Minute, ob eine Prüfung fällig ist.
// Apps ohne bekannte Version werden nach first einmal nachgeschlagen (auch
// im Entwicklungsmodus, nicht bei „off“).
func (u *UpdateChecker) Run(ctx context.Context, first time.Duration) {
	if u.Disabled == "off" {
		return
	}
	t := time.NewTimer(first)
	defer t.Stop()
	filled := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if u.Disabled == "" {
			u.Tick(ctx)
		}
		if !filled && u.S.ready() == nil {
			filled = true
			u.runMu.Lock()
			u.S.refreshMissing(ctx)
			u.runMu.Unlock()
		}
		if u.Disabled != "" {
			return
		}
		t.Reset(time.Minute)
	}
}

// Tick startet die fällige Prüfung.
func (u *UpdateChecker) Tick(ctx context.Context) {
	u.runMu.Lock()
	defer u.runMu.Unlock()
	if u.S.ready() != nil {
		return
	}
	s := u.S
	s.upd.mu.Lock()
	st := s.loadStateLocked(ctx)
	s.upd.mu.Unlock()
	now := u.now()
	if st.CheckedAt >= u.slot(ctx).Unix() || now.Unix()-st.TriedAt < int64(updateRetry/time.Second) {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	found, err := s.CheckUpdates(cctx)
	if err != nil {
		return
	}
	auto := s.autoUpdateIDs(ctx)
	u.notifyFound(ctx, found, auto)
	u.runAuto(ctx, auto)
}

func (u *UpdateChecker) notifyFound(ctx context.Context, found, auto []string) {
	if u.Notify == nil || len(found) == 0 {
		return
	}
	s := u.S
	for _, id := range found {
		name := id
		if a, err := s.Store.AppByID(ctx, id); err == nil {
			name = a.Name
		}
		r, _ := s.appUpdate(ctx, id)
		msg := "Für " + name + " gibt es eine neue Version."
		if r.New != "" {
			msg = "Für " + name + " ist Version " + r.New + " verfügbar."
		}
		if slices.Contains(auto, id) {
			msg += " Sie wird automatisch installiert."
		} else {
			msg += " Unter Apps → Updates lässt sie sich installieren."
		}
		u.Notify.Notify(context.WithoutCancel(ctx), "info", "App-Update verfügbar", msg, "apps")
	}
}

// runAuto startet die Updates der Apps mit automatischer Aktualisierung
// nacheinander (jeweils erst, wenn das vorige fertig ist).
func (u *UpdateChecker) runAuto(ctx context.Context, ids []string) {
	s := u.S
	for _, id := range ids {
		if u.Busy != nil {
			if why := u.Busy(ctx); why != "" {
				s.log().Info("Automatisches App-Update verschoben", "app", id, "grund", why)
				return
			}
		}
		if s.isBusy(id) {
			continue
		}
		// Während frühere Updates liefen, kann diese App aus einer
		// Schutzsicherung wiederhergestellt und die Automatik beendet worden sein.
		if _, enabled := s.appUpdate(ctx, id); !enabled {
			continue
		}
		job, err := s.Action(ctx, SystemActor, id, "update")
		if err != nil {
			s.log().Warn("Automatisches App-Update nicht gestartet", "app", id, "err", err)
			if u.Notify != nil {
				u.Notify.Notify(context.WithoutCancel(ctx), "warning", "Automatisches App-Update fehlgeschlagen",
					"Das Update von "+id+" konnte nicht gestartet werden: "+message(err, "unbekannter Fehler."), "apps")
			}
			continue
		}
		u.wait(ctx, id, job.ID)
		if j, err := s.Store.JobByID(ctx, job.ID); err == nil && j.State == store.JobFailed && u.Notify != nil {
			u.Notify.Notify(context.WithoutCancel(ctx), "warning", "Automatisches App-Update fehlgeschlagen", "Das automatische Update von "+id+" hat nicht geklappt. "+j.Error, "apps")
		} else if a, err := s.Store.AppByID(ctx, id); err == nil && a.State == StateError && u.Notify != nil {
			u.Notify.Notify(context.WithoutCancel(ctx), "warning", "Automatisches App-Update fehlgeschlagen",
				"Das automatische Update von "+a.Name+" hat nicht geklappt. Details stehen bei der App.", "apps")
		}
	}
}

// wait wartet, bis die App nicht mehr beschäftigt ist (höchstens 1 Stunde).
func (u *UpdateChecker) wait(ctx context.Context, id, _ string) {
	deadline := time.Now().Add(time.Hour)
	for time.Now().Before(deadline) {
		if !u.S.isBusy(id) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
