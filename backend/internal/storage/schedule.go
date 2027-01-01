package storage

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"oraos/internal/disks"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Intervalle der automatischen Schnappschüsse. Ein neuer entsteht, sobald
// der letzte älter ist als das Intervall abzüglich einer kleinen Toleranz –
// so holt orad nach einem Neustart verpasste Schnappschüsse nach.
var autoKinds = []struct {
	name  string
	every time.Duration
}{
	{"hourly", time.Hour},
	{"daily", 24 * time.Hour},
	{"weekly", 7 * 24 * time.Hour},
	{"monthly", 30 * 24 * time.Hour},
}

const slack = 2 * time.Minute

// Notifier meldet Ereignisse an die eingerichteten Kanäle.
type Notifier interface {
	Notify(ctx context.Context, level, title, msg, source string)
}

// RunScheduler führt den Zeitplan aus, bis ctx endet (Takt: eine Minute).
func (s *Service) RunScheduler(ctx context.Context, n Notifier) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	s.Tick(ctx, n)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Tick(ctx, n)
		}
	}
}

// Tick erledigt alle fälligen Aufgaben einmal.
func (s *Service) Tick(ctx context.Context, n Notifier) {
	now := s.now()
	s.runDue(ctx, now, n)
	s.watchWear(ctx, now, n)
}

func (s *Service) runDue(ctx context.Context, now time.Time, n Notifier) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.autoSnapshots(ctx, now, n)
	if s.boolSetting(ctx, keyScrubEnabled, true) && scrubDue(now, s.unixSetting(ctx, keyLastScrub)) {
		s.scheduledScrub(ctx, now, n)
	}
	if s.boolSetting(ctx, keySmartEnabled, true) && smartDue(now, s.unixSetting(ctx, keyLastSmart)) {
		s.scheduledSmart(ctx, now, n)
	}
}

// scrubDue: erster Sonntag im Monat ab 02:00, höchstens einmal in 20 Tagen.
func scrubDue(now time.Time, last int64) bool {
	if now.Weekday() != time.Sunday || now.Day() > 7 || now.Hour() < 2 {
		return false
	}
	return last == 0 || now.Sub(time.Unix(last, 0)) > 20*24*time.Hour
}

// smartDue: samstags ab 03:00, höchstens einmal in 5 Tagen.
func smartDue(now time.Time, last int64) bool {
	if now.Weekday() != time.Saturday || now.Hour() < 3 {
		return false
	}
	return last == 0 || now.Sub(time.Unix(last, 0)) > 5*24*time.Hour
}

func (s *Service) notify(ctx context.Context, n Notifier, level, title, msg string) {
	if n != nil {
		n.Notify(ctx, level, title, msg, "storage")
	}
}

func (s *Service) autoSnapshots(ctx context.Context, now time.Time, n Notifier) {
	ps, err := s.Store.ListPolicies(ctx)
	if err != nil || !slices.ContainsFunc(ps, func(p store.SnapshotPolicy) bool { return p.Enabled }) {
		return
	}
	raw, err := s.rawSnapshots(ctx)
	if err != nil {
		s.log().Warn("Schnappschüsse nicht lesbar", "err", err)
		return
	}
	known, err := s.rawDatasets(ctx)
	if err != nil {
		return
	}
	exists := map[string]bool{}
	for _, d := range known {
		exists[d.Name] = true
	}
	// je Dataset und Art: Liste (Name, Zeit)
	type snap struct {
		name string
		at   int64
	}
	byKey := map[string][]snap{}
	for _, sn := range raw {
		if !strings.HasPrefix(sn.Label, AutoPrefix) {
			continue
		}
		kind, _, _ := strings.Cut(strings.TrimPrefix(sn.Label, AutoPrefix), "-")
		byKey[sn.Dataset+"|"+kind] = append(byKey[sn.Dataset+"|"+kind], snap{sn.Name, sn.CreatedUnix})
	}
	for _, p := range ps {
		if !p.Enabled || !exists[p.Dataset] {
			continue
		}
		keep := map[string]int{"hourly": p.Hourly, "daily": p.Daily, "weekly": p.Weekly, "monthly": p.Monthly}
		for _, k := range autoKinds {
			list := byKey[p.Dataset+"|"+k.name]
			sort.Slice(list, func(i, j int) bool { return list[i].at > list[j].at })
			if keep[k.name] > 0 && (len(list) == 0 || now.Sub(time.Unix(list[0].at, 0)) >= k.every-slack) {
				label := AutoPrefix + k.name + "-" + now.Format("20060102-1504")
				name := sysexec.SnapshotName(p.Dataset + "@" + label)
				c, err := sysexec.ZfsSnapshot(name)
				if err == nil {
					_, err = svc.Do(ctx, s.Run, "snapshot.auto", c)
				}
				if err != nil {
					s.log().Error("Automatischer Schnappschuss fehlgeschlagen", "dataset", p.Dataset, "err", err)
					s.notify(ctx, n, "warning", "Schnappschuss fehlgeschlagen",
						"Für den Ordner „"+p.Dataset+"“ konnte kein automatischer Schnappschuss angelegt werden.")
				} else {
					list = append([]snap{{string(name), now.Unix()}}, list...)
				}
			}
			// Aufbewahrung: nur die neuesten keep[k] behalten.
			for i := keep[k.name]; i < len(list); i++ {
				c, err := sysexec.ZfsDestroyAutoSnapshot(sysexec.SnapshotName(list[i].name))
				if err == nil {
					_, err = svc.Do(ctx, s.Run, "snapshot.prune", c)
				}
				if err != nil {
					s.log().Warn("Alter Schnappschuss nicht gelöscht", "snapshot", list[i].name, "err", err)
				}
			}
		}
	}
}

func (s *Service) poolNames(ctx context.Context) ([]string, error) {
	raw, err := s.rawDatasets(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range raw {
		if !strings.Contains(d.Name, "/") {
			out = append(out, d.Name)
		}
	}
	return out, nil
}

func (s *Service) scheduledScrub(ctx context.Context, now time.Time, n Notifier) {
	pools, err := s.poolNames(ctx)
	if err != nil {
		// Termin nicht abhaken: Der nächste Takt versucht es erneut.
		s.log().Warn("Geplante Datenprüfung: Pools nicht lesbar", "err", err)
		return
	}
	_ = s.Store.SetSetting(ctx, keyLastScrub, strconv.FormatInt(now.Unix(), 10))
	for _, p := range pools {
		if err := s.StartScrub(ctx, svc.System, p); err != nil {
			s.log().Warn("Geplante Datenprüfung nicht gestartet", "pool", p, "err", err)
			continue
		}
		s.log().Info("Geplante Datenprüfung gestartet", "pool", p)
	}
}

func (s *Service) scheduledSmart(ctx context.Context, now time.Time, n Notifier) {
	if s.Disks == nil {
		return
	}
	inv, err := s.Disks.Identify(ctx)
	if err != nil {
		s.log().Warn("Geplanter Plattentest: Platten nicht lesbar", "err", err)
		return
	}
	_ = s.Store.SetSetting(ctx, keyLastSmart, strconv.FormatInt(now.Unix(), 10))
	for _, d := range inv.Disks {
		if d.ByID == "" || d.Removable || d.Role == disks.RoleSystem {
			continue
		}
		if err := s.SmartTest(ctx, svc.System, d.ByID, "short"); err != nil {
			s.log().Warn("Geplanter Plattentest nicht gestartet", "disk", d.ByID, "err", err)
		}
	}
}
