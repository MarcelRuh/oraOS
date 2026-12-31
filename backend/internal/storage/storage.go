// Package storage ist der Speicher-Dienst für den Alltag: Ordner (ZFS-
// Dateisysteme), Schnappschüsse, Datenprüfung (Scrub), Plattentests und der
// Zeitplan dafür. Alles Zerstörende (Ordner löschen, zurückrollen, Pools)
// läuft weiterhin nur über Pläne mit Trockenlauf (Regel 2).
package storage

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"oraos/internal/disks"
	"oraos/internal/plans"
	"oraos/internal/smart"
	"oraos/internal/store"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
	"oraos/internal/zfs"
)

// AutoPrefix beginnt jeden automatischen Schnappschuss.
const AutoPrefix = "oraos-auto-"

// Schlüssel in der Einstellungstabelle.
const (
	keyScrubEnabled = "schedule.scrub"
	keySmartEnabled = "schedule.smart"
	keyLastScrub    = "schedule.last_scrub"
	keyLastSmart    = "schedule.last_smart"
)

// DiskSource liest den Plattenbestand neu ein (für Regel 4).
type DiskSource interface {
	Identify(ctx context.Context) (*disks.Inventory, error)
}

// Service ist der Speicher-Dienst.
type Service struct {
	Store  *store.Store
	Run    sysexec.Runner
	Disks  DiskSource
	Log    *slog.Logger
	Events svc.Publisher
	Now    func() time.Time
	// ShareNames liefert je Dataset die Namen der Freigaben (optional).
	ShareNames func(ctx context.Context) map[string][]string
	// SMART ist der gemeinsame Zwischenspeicher der Gesundheitswerte (optional).
	SMART *smart.Service
	// Sysfs ist die Wurzel des Gerätebaums; leer heißt /sys.
	Sysfs string

	mu        sync.Mutex // serialisiert den Zeitplan
	smartOnce sync.Once
	lookMu    sync.Mutex // serialisiert Änderungen der Darstellung
	wearMu    sync.Mutex
	wearNext  time.Time // nächster Blick auf den Verschleiß
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.New(slog.DiscardHandler)
}

// Dataset ist ein Ordner, wie ihn die Oberfläche sieht.
type Dataset struct {
	Name           string   `json:"name"`
	Pool           string   `json:"pool"`
	Mountpoint     string   `json:"mountpoint"`
	UsedBytes      uint64   `json:"usedBytes"`
	AvailableBytes uint64   `json:"availableBytes"`
	QuotaBytes     uint64   `json:"quotaBytes"`
	Kind           string   `json:"kind"`
	CompressRatio  float64  `json:"compressRatio,omitempty"`
	Shares         []string `json:"shares"`
	SnapshotCount  int      `json:"snapshotCount"`
	// Offline ist der eingestellte Pfad, solange der Ordner nicht eingehängt
	// ist (Mountpoint ist dann leer). Dort darf niemand etwas ablegen: Es
	// landete im falschen Speicher und verschwände beim Einhängen.
	Offline string `json:"-"`
}

// Snapshot ist ein Schnappschuss.
type Snapshot struct {
	Name      string `json:"name"`
	Dataset   string `json:"dataset"`
	Label     string `json:"label"`
	CreatedAt string `json:"createdAt"`
	UsedBytes uint64 `json:"usedBytes"`
	Auto      bool   `json:"auto"`
}

func rfc3339(unix int64) string {
	if unix <= 0 {
		return ""
	}
	return time.Unix(unix, 0).UTC().Format(time.RFC3339)
}

func kindOf(d zfs.Dataset) string {
	switch {
	case !strings.Contains(d.Name, "/"):
		return "pool"
	case d.Kind == "app":
		return "app"
	case d.Kind == "folder" || d.Kind == "timemachine":
		return "folder"
	default:
		return "system"
	}
}

// NoZFS meldet, dass es auf diesem System gar kein ZFS gibt (Werkzeuge
// fehlen oder Kernelmodul nicht da, z. B. im LXC). Dann gibt es auch keine
// Ordner und Schnappschüsse – das ist kein Fehler.
func NoZFS(err error) bool {
	return errors.Is(err, sysexec.ErrProgramMissing) || errors.Is(err, sysexec.ErrZFSUnavailable)
}

func (s *Service) rawDatasets(ctx context.Context) ([]zfs.Dataset, error) {
	return s.readDatasets(ctx, sysexec.ZfsListAll())
}

func (s *Service) readDatasets(ctx context.Context, cmd sysexec.Cmd) ([]zfs.Dataset, error) {
	res, err := s.Run.Run(ctx, cmd)
	if NoZFS(err) {
		return nil, nil
	}
	if err != nil {
		return nil, svc.Failed("Die Ordnerliste konnte nicht gelesen werden.", err)
	}
	ds, err := zfs.ParseDatasets(res.Stdout)
	if err != nil {
		return nil, svc.Internal("Die Ordnerliste konnte nicht gelesen werden.", err)
	}
	return slices.DeleteFunc(ds, func(d zfs.Dataset) bool { return sysexec.LXCDataset(d.Name) }), nil
}

// LXCInUse schützt auch ausgeschaltete Gäste bei gestopptem Incus.
// Ein reserviertes Dataset darf nur über Incus freigegeben werden.
func (s *Service) LXCInUse(ctx context.Context, pool string) bool {
	if strings.Contains(pool, "/") {
		return false
	}
	res, err := s.Run.Run(ctx, sysexec.ZfsListAll())
	if err != nil {
		// zpool kann weiterhin verfügbar sein, selbst wenn zfs fehlt.
		return true
	}
	list, err := zfs.ParseDatasets(res.Stdout)
	if err != nil {
		return true
	}
	for _, d := range list {
		if d.Pool == pool && sysexec.LXCDataset(d.Name) {
			return true
		}
	}
	return false
}

func (s *Service) snapshotData(ctx context.Context, cmd sysexec.Cmd) ([]byte, error) {
	res, err := s.Run.Run(ctx, cmd)
	if NoZFS(err) {
		return nil, nil
	}
	if err != nil {
		return nil, svc.Failed("Die Schnappschüsse konnten nicht gelesen werden.", err)
	}
	return res.Stdout, nil
}

func (s *Service) rawSnapshots(ctx context.Context) ([]zfs.Snapshot, error) {
	data, err := s.snapshotData(ctx, sysexec.ZfsListSnapshots())
	if err != nil {
		return nil, err
	}
	sn, err := zfs.ParseSnapshots(data)
	if err != nil {
		return nil, svc.Internal("Die Schnappschüsse konnten nicht gelesen werden.", err)
	}
	return slices.DeleteFunc(sn, func(x zfs.Snapshot) bool { return sysexec.LXCDataset(x.Dataset) }), nil
}

// Mounts liefert je Dataset den Pfad, leer solange es nicht eingehängt ist. Anders als Datasets meldet es auch
// fehlendes ZFS als Fehler (siehe NoZFS).
func (s *Service) Mounts(ctx context.Context) (map[string]string, error) {
	res, err := s.Run.Run(ctx, sysexec.ZfsListFiles())
	if err != nil {
		return nil, err
	}
	ds, err := zfs.ParseDatasets(res.Stdout)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(ds))
	for _, d := range ds {
		if sysexec.LXCDataset(d.Name) {
			continue
		}
		p := mountPath(d)
		if !path.IsAbs(p) {
			p = "" // none, legacy: kein Pfad, den man freigeben könnte
		}
		out[d.Name] = p
	}
	return out, nil
}

// FileDatasets liefert aktuelle Pfade, Art und Platz für Dateizugriffe.
// Kein Mount-Cache: Ausgehängte Datasets müssen sofort gesperrt bleiben.
// Für Quoten, Kompression, Freigaben und Schnappschüsse Datasets verwenden.
func (s *Service) FileDatasets(ctx context.Context) ([]Dataset, error) {
	raw, err := s.readDatasets(ctx, sysexec.ZfsListFiles())
	if err != nil {
		return nil, err
	}
	out := make([]Dataset, 0, len(raw))
	for _, d := range raw {
		out = append(out, toDataset(d, 0, nil))
	}
	return out, nil
}

// Datasets listet alle Ordner aller Pools.
func (s *Service) Datasets(ctx context.Context) ([]Dataset, error) {
	raw, err := s.rawDatasets(ctx)
	if err != nil {
		return nil, err
	}
	data, err := s.snapshotData(ctx, sysexec.ZfsListSnapshotNames())
	if err != nil {
		return nil, err
	}
	count, err := zfs.SnapshotCounts(data)
	if err != nil {
		return nil, svc.Internal("Die Schnappschüsse konnten nicht gelesen werden.", err)
	}
	var shares map[string][]string
	if s.ShareNames != nil {
		shares = s.ShareNames(ctx)
	}
	out := make([]Dataset, 0, len(raw))
	for _, d := range raw {
		out = append(out, toDataset(d, count[d.Name], shares[d.Name]))
	}
	return out, nil
}

// mountPath ist der Pfad eines eingehängten Datasets, sonst leer: Der
// eingestellte Pfad führte dann auf die Systemplatte.
func mountPath(d zfs.Dataset) string {
	if d.Unmounted {
		return ""
	}
	return d.Mountpoint
}

func toDataset(d zfs.Dataset, snaps int, shares []string) Dataset {
	if shares == nil {
		shares = []string{}
	}
	out := Dataset{
		Name: d.Name, Pool: d.Pool, Mountpoint: mountPath(d), UsedBytes: d.UsedBytes,
		AvailableBytes: d.AvailBytes, QuotaBytes: d.QuotaBytes, Kind: kindOf(d),
		CompressRatio: d.CompressRatio, Shares: shares, SnapshotCount: snaps,
	}
	if d.Unmounted {
		out.Offline = d.Mountpoint
	}
	return out
}

// Dataset liefert einen einzelnen Ordner.
func (s *Service) Dataset(ctx context.Context, name string) (Dataset, error) {
	all, err := s.Datasets(ctx)
	if err != nil {
		return Dataset{}, err
	}
	for _, d := range all {
		if d.Name == name {
			return d, nil
		}
	}
	return Dataset{}, svc.NotFound("dataset_not_found", "Diesen Ordner gibt es nicht.")
}

func (s *Service) poolExists(ctx context.Context, pool string) (bool, error) {
	raw, err := s.rawDatasets(ctx)
	if err != nil {
		return false, err
	}
	for _, d := range raw {
		if d.Name == pool {
			return true, nil
		}
	}
	return false, nil
}

// CreateDataset legt einen Ordner <pool>/<name> an.
func (s *Service) CreateDataset(ctx context.Context, a plans.Actor, pool, name string, quota uint64) (Dataset, error) {
	return s.CreateDatasetKind(ctx, a, pool+"/"+name, quota, "folder")
}

// CreateDatasetKind legt ein verwaltetes Dataset an (folder, app, timemachine).
// Existiert es schon, wird es unverändert zurückgegeben.
func (s *Service) CreateDatasetKind(ctx context.Context, a plans.Actor, full string, quota uint64, kind string) (Dataset, error) {
	ds, err := sysexec.ParseDatasetName(full)
	if err != nil || ds.IsPool() {
		return Dataset{}, svc.Bad("invalid_name", "Der Name ist ungültig. Erlaubt sind Kleinbuchstaben, Ziffern, - und _.")
	}
	ok, err := s.poolExists(ctx, string(ds.Pool()))
	if err != nil {
		return Dataset{}, err
	}
	if !ok {
		return Dataset{}, svc.NotFound("pool_not_found", "Diesen Speicherbereich gibt es nicht.")
	}
	if cur, err := s.Dataset(ctx, full); err == nil {
		if kind == "folder" {
			return Dataset{}, svc.Conflict("dataset_exists", "Einen Ordner mit diesem Namen gibt es schon.")
		}
		return cur, nil
	}
	c, err := sysexec.ZfsCreate(ds, quota, kind)
	if err != nil {
		return Dataset{}, svc.Bad("invalid_name", "Der Ordner kann so nicht angelegt werden.")
	}
	if _, err := svc.Do(ctx, s.Run, "dataset.create", c); err != nil {
		_ = svc.Audit(ctx, s.Store, s.log(), a, "dataset.create", "failed", map[string]any{"dataset": full, "error": err.Error()})
		return Dataset{}, svc.Failed("Der Ordner konnte nicht angelegt werden.", err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "dataset.create", "done", map[string]any{"dataset": full, "quota": quota, "kind": kind})
	svc.Publish(s.Events, "pool.changed", map[string]string{"pool": string(ds.Pool())})
	return s.Dataset(ctx, full)
}

// SetQuota setzt die Größenbegrenzung (0 = keine).
func (s *Service) SetQuota(ctx context.Context, a plans.Actor, name string, quota uint64) (Dataset, error) {
	cur, err := s.Dataset(ctx, name)
	if err != nil {
		return Dataset{}, err
	}
	if cur.Kind == "pool" || cur.Kind == "system" {
		return Dataset{}, svc.Forbidden("dataset_locked", "Für diesen Bereich lässt sich keine Begrenzung setzen.")
	}
	if quota > 0 && quota < cur.UsedBytes {
		return Dataset{}, svc.Bad("quota_too_small", "Die Begrenzung ist kleiner als der schon belegte Platz.")
	}
	c, err := sysexec.ZfsSetQuota(sysexec.DatasetName(name), quota)
	if err != nil {
		return Dataset{}, svc.Bad("invalid_quota", "Diese Begrenzung ist ungültig.")
	}
	if _, err := svc.Do(ctx, s.Run, "dataset.quota", c); err != nil {
		return Dataset{}, svc.Failed("Die Begrenzung konnte nicht gesetzt werden.", err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "dataset.quota", "done", map[string]any{"dataset": name, "quota": quota})
	return s.Dataset(ctx, name)
}

// Snapshots listet die Schnappschüsse (optional nur eines Ordners), neueste zuerst.
func (s *Service) Snapshots(ctx context.Context, dataset string) ([]Snapshot, error) {
	raw, err := s.rawSnapshots(ctx)
	if err != nil {
		return nil, err
	}
	out := []Snapshot{}
	for _, sn := range raw {
		if dataset != "" && sn.Dataset != dataset {
			continue
		}
		out = append(out, Snapshot{Name: sn.Name, Dataset: sn.Dataset, Label: sn.Label,
			CreatedAt: rfc3339(sn.CreatedUnix), UsedBytes: sn.UsedBytes,
			Auto: strings.HasPrefix(sn.Label, AutoPrefix)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

// CreateSnapshot legt einen Schnappschuss von Hand an.
func (s *Service) CreateSnapshot(ctx context.Context, a plans.Actor, dataset, label string) (Snapshot, error) {
	if label == "" {
		label = "manuell-" + s.now().Format("20060102-150405")
	}
	if strings.HasPrefix(label, AutoPrefix) || !sysexec.ValidSnapshotLabel(label) {
		return Snapshot{}, svc.Bad("invalid_label", "Der Name ist ungültig. Erlaubt sind Kleinbuchstaben, Ziffern und -.")
	}
	cur, err := s.Dataset(ctx, dataset)
	if err != nil {
		return Snapshot{}, err
	}
	c, err := sysexec.ZfsSnapshot(sysexec.SnapshotName(cur.Name + "@" + label))
	if err != nil {
		return Snapshot{}, svc.Bad("invalid_label", "Der Name ist ungültig.")
	}
	if _, err := svc.Do(ctx, s.Run, "snapshot.create", c); err != nil {
		var ee *sysexec.ExitError
		if asExit(err, &ee) && strings.Contains(ee.Stderr, "exists") {
			return Snapshot{}, svc.Conflict("snapshot_exists", "Einen Schnappschuss mit diesem Namen gibt es schon.")
		}
		return Snapshot{}, svc.Failed("Der Schnappschuss konnte nicht angelegt werden.", err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "snapshot.create", "done", map[string]any{"snapshot": cur.Name + "@" + label})
	list, err := s.Snapshots(ctx, cur.Name)
	if err != nil {
		return Snapshot{}, err
	}
	for _, sn := range list {
		if sn.Label == label {
			return sn, nil
		}
	}
	return Snapshot{Name: cur.Name + "@" + label, Dataset: cur.Name, Label: label,
		CreatedAt: s.now().UTC().Format(time.RFC3339)}, nil
}

// Policies listet die Regeln für automatische Schnappschüsse.
func (s *Service) Policies(ctx context.Context) ([]store.SnapshotPolicy, error) {
	ps, err := s.Store.ListPolicies(ctx)
	if err != nil {
		return nil, svc.Internal("", err)
	}
	if ps == nil {
		ps = []store.SnapshotPolicy{}
	}
	return ps, nil
}

// SetPolicy speichert eine Regel.
func (s *Service) SetPolicy(ctx context.Context, a plans.Actor, p store.SnapshotPolicy) (store.SnapshotPolicy, error) {
	if p.Hourly < 0 || p.Hourly > 168 || p.Daily < 0 || p.Daily > 90 || p.Weekly < 0 || p.Weekly > 52 ||
		p.Monthly < 0 || p.Monthly > 60 {
		return p, svc.Bad("invalid_policy", "Die Anzahl der aufzubewahrenden Schnappschüsse ist zu groß.")
	}
	cur, err := s.Dataset(ctx, p.Dataset)
	if err != nil {
		return p, err
	}
	if cur.Kind == "system" {
		return p, svc.Forbidden("dataset_locked", "Für diesen Bereich lassen sich keine Schnappschüsse planen.")
	}
	if err := s.Store.SetPolicy(ctx, p); err != nil {
		return p, svc.Internal("", err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "snapshot.policy", "done", p)
	return p, nil
}

// Schedules sind die Zeitpläne für Datenprüfung und Plattentest.
type Schedules struct {
	ScrubEnabled bool   `json:"scrubEnabled"`
	SmartEnabled bool   `json:"smartEnabled"`
	LastScrubAt  string `json:"lastScrubAt,omitempty"`
	LastSmartAt  string `json:"lastSmartAt,omitempty"`
}

func (s *Service) boolSetting(ctx context.Context, key string, def bool) bool {
	v, ok, err := s.Store.Setting(ctx, key)
	if err != nil || !ok {
		return def
	}
	return v == "1"
}

func (s *Service) unixSetting(ctx context.Context, key string) int64 {
	v, ok, err := s.Store.Setting(ctx, key)
	if err != nil || !ok {
		return 0
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

func b2s(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// Schedules liefert die Zeitpläne.
func (s *Service) Schedules(ctx context.Context) Schedules {
	return Schedules{
		ScrubEnabled: s.boolSetting(ctx, keyScrubEnabled, true),
		SmartEnabled: s.boolSetting(ctx, keySmartEnabled, true),
		LastScrubAt:  rfc3339(s.unixSetting(ctx, keyLastScrub)),
		LastSmartAt:  rfc3339(s.unixSetting(ctx, keyLastSmart)),
	}
}

// SetSchedules schaltet die Zeitpläne ein oder aus.
func (s *Service) SetSchedules(ctx context.Context, a plans.Actor, scrub, smart bool) (Schedules, error) {
	if err := s.Store.SetSetting(ctx, keyScrubEnabled, b2s(scrub)); err != nil {
		return Schedules{}, svc.Internal("", err)
	}
	if err := s.Store.SetSetting(ctx, keySmartEnabled, b2s(smart)); err != nil {
		return Schedules{}, svc.Internal("", err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "schedule.set", "done", map[string]bool{"scrub": scrub, "smart": smart})
	return s.Schedules(ctx), nil
}

// StartScrub startet die Datenprüfung eines Pools.
func (s *Service) StartScrub(ctx context.Context, a plans.Actor, pool string) error {
	p, err := sysexec.ParsePoolName(pool)
	if err != nil {
		return svc.NotFound("pool_not_found", "Diesen Speicherbereich gibt es nicht.")
	}
	ok, err := s.poolExists(ctx, pool)
	if err != nil {
		return err
	}
	if !ok {
		return svc.NotFound("pool_not_found", "Diesen Speicherbereich gibt es nicht.")
	}
	c, err := sysexec.ZpoolScrub(p)
	if err != nil {
		return svc.Bad("invalid_pool", "Ungültiger Speicherbereich.")
	}
	if _, err := svc.Do(ctx, s.Run, "pool.scrub", c); err != nil {
		var ee *sysexec.ExitError
		if asExit(err, &ee) && strings.Contains(ee.Stderr, "currently scrubbing") {
			return svc.Conflict("scrub_running", "Die Datenprüfung läuft bereits.")
		}
		return svc.Failed("Die Datenprüfung konnte nicht gestartet werden.", err)
	}
	_ = s.Store.SetSetting(ctx, keyLastScrub, strconv.FormatInt(s.now().Unix(), 10))
	_ = svc.Audit(ctx, s.Store, s.log(), a, "pool.scrub", "started", map[string]string{"pool": pool})
	svc.Publish(s.Events, "pool.changed", map[string]string{"pool": pool})
	return nil
}

// StopScrub hält die Datenprüfung an.
func (s *Service) StopScrub(ctx context.Context, a plans.Actor, pool string) error {
	p, err := sysexec.ParsePoolName(pool)
	if err != nil {
		return svc.NotFound("pool_not_found", "Diesen Speicherbereich gibt es nicht.")
	}
	c, err := sysexec.ZpoolScrubStop(p)
	if err != nil {
		return svc.Bad("invalid_pool", "Ungültiger Speicherbereich.")
	}
	if _, err := svc.Do(ctx, s.Run, "pool.scrub", c); err != nil {
		var ee *sysexec.ExitError
		if asExit(err, &ee) && strings.Contains(ee.Stderr, "no active scrub") {
			return svc.Conflict("scrub_not_running", "Es läuft gerade keine Datenprüfung.")
		}
		return svc.Failed("Die Datenprüfung konnte nicht angehalten werden.", err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "pool.scrub", "stopped", map[string]string{"pool": pool})
	svc.Publish(s.Events, "pool.changed", map[string]string{"pool": pool})
	return nil
}

// SmartTest startet einen Plattentest (short oder long). Vorher wird die
// Platte neu eingelesen und Seriennummer und Größe verglichen (Regel 4).
func (s *Service) SmartTest(ctx context.Context, a plans.Actor, byID, kind string) error {
	if kind != "short" && kind != "long" {
		return svc.Bad("invalid_kind", "Unbekannte Testart.")
	}
	if !strings.HasPrefix(byID, sysexec.ByIDDir) {
		byID = sysexec.ByIDDir + byID
	}
	id, err := sysexec.ParseByID(byID)
	if err != nil {
		return svc.NotFound("disk_not_found", "Diese Platte ist nicht bekannt.")
	}
	inv, err := s.Disks.Identify(ctx)
	if err != nil {
		return svc.Failed("Die Platten konnten nicht gelesen werden.", err)
	}
	d, ok := inv.Lookup(string(id))
	if !ok {
		return svc.NotFound("disk_not_found", "Diese Platte ist nicht bekannt.")
	}
	fp := d.Fingerprint()
	c, err := sysexec.SmartctlTest(id, kind)
	if err != nil {
		return svc.Bad("invalid_kind", "Unbekannte Testart.")
	}
	check := func(ctx context.Context, got sysexec.Cmd) error {
		if err := svc.Exactly(c)(ctx, got); err != nil {
			return err
		}
		inv, err := s.Disks.Identify(ctx)
		if err != nil {
			return err
		}
		return inv.Match([]disks.Fingerprint{fp})
	}
	if _, err := s.Run.Run(sysexec.WithOp(ctx, "disk.smart_test", check), c); err != nil {
		return svc.Failed("Der Plattentest konnte nicht gestartet werden.", err)
	}
	_ = svc.Audit(ctx, s.Store, s.log(), a, "disk.smart_test", "started",
		map[string]string{"disk": byID, "serial": d.Serial, "kind": kind})
	return nil
}

func asExit(err error, target **sysexec.ExitError) bool { return errors.As(err, target) }
