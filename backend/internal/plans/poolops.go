package plans

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"oraos/internal/disks"
	"oraos/internal/layout"
	"oraos/internal/store"
	"oraos/internal/sysexec"
	"oraos/internal/zfs"
)

// Weitere Plan-Arten für Pools (Regel 2: Trockenlauf → Eintippen → Audit).
const (
	ActionPoolDestroy = "pool.destroy"
	ActionPoolReplace = "pool.replace"
	ActionPoolExpand  = "pool.expand"
)

// Fehlercodes der Pool-Aktionen.
const (
	CodePoolNotFound = "pool_not_found"
	CodePoolInUse    = "pool_in_use"
	CodeSystemPool   = "system_pool"
	CodeDiskTooSmall = "disk_too_small"
	CodeVdevNotFound = "vdev_not_found"
)

// PoolTargetParams nennt nur den Pool (pool.destroy).
type PoolTargetParams struct {
	Pool string `json:"pool"`
}

// PoolReplaceParams: Gerät old (GUID aus zpool status) wird durch die
// Platte new ersetzt.
type PoolReplaceParams struct {
	Pool string `json:"pool"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

// PoolExpandParams: neue Platten für einen bestehenden Pool.
type PoolExpandParams struct {
	Pool  string   `json:"pool"`
	Disks []string `json:"disks"`
}

// OpSummary ist der Klartext-Teil der Vorschau für alle Aktionen außer
// pool.create.
type OpSummary struct {
	Text     string        `json:"text"`
	Pool     string        `json:"pool,omitempty"`
	Target   string        `json:"target,omitempty"`
	Mode     string        `json:"mode,omitempty"`
	Disks    []SummaryDisk `json:"disks,omitempty"`
	Wipe     []string      `json:"wipe,omitempty"`
	Warnings []string      `json:"warnings,omitempty"`
}

// planSpec ist alles, was ein neuer Plan braucht.
type planSpec struct {
	action  string
	confirm string
	locks   []string
	params  any
	summary OpSummary
	cmds    []sysexec.Cmd
	fps     []disks.Fingerprint
	audit   map[string]any
}

// savePlan speichert einen Plan und schreibt den Audit-Eintrag "planned".
func (s *Service) savePlan(ctx context.Context, a Actor, sp planSpec) (*Preview, error) {
	if s.locks.anyLocked(sp.locks) {
		return nil, errBusy()
	}
	if sp.confirm == "" || len(sp.cmds) == 0 {
		return nil, errInternal(errors.New("Plan ohne Bestätigungstext oder Befehle"))
	}
	if sp.fps == nil {
		sp.fps = []disks.Fingerprint{}
	}
	p := store.Plan{
		Action: sp.action, ConfirmText: sp.confirm, Locks: sp.locks,
		SessionID: a.SessionID, UserID: a.UserID,
	}
	var err error
	if p.Params, err = json.Marshal(sp.params); err != nil {
		return nil, errInternal(err)
	}
	if p.Summary, err = json.Marshal(sp.summary); err != nil {
		return nil, errInternal(err)
	}
	if p.Commands, err = json.Marshal(sp.cmds); err != nil {
		return nil, errInternal(err)
	}
	if p.Fingerprints, err = json.Marshal(sp.fps); err != nil {
		return nil, errInternal(err)
	}
	if err := s.Store.CreatePlan(ctx, &p, int64(s.ttl().Seconds())); err != nil {
		return nil, errInternal(err)
	}
	detail := map[string]any{"commands": cmdStrings(sp.cmds), "disks": sp.fps}
	for k, v := range sp.audit {
		detail[k] = v
	}
	if err := s.audit(ctx, a, sp.action, "planned", p.ID, detail); err != nil {
		return nil, errInternal(err)
	}
	pv, err := toPreview(p)
	if err != nil {
		return nil, errInternal(err)
	}
	return pv, nil
}

// poolStatus liest einen importierten Pool aus zpool status.
func (s *Service) poolStatus(ctx context.Context, name sysexec.PoolName) (*zfs.Pool, *Error) {
	res, err := s.Run.Run(ctx, sysexec.ZpoolStatusJSON())
	if err != nil {
		return nil, newErr(CodeZFSMissing, http.StatusServiceUnavailable,
			"Der Zustand der Pools konnte nicht gelesen werden.", err)
	}
	pools, err := zfs.ParseStatus(res.Stdout)
	if err != nil {
		return nil, errInternal(err)
	}
	p, ok := pools[string(name)]
	if !ok {
		return nil, newErr(CodePoolNotFound, http.StatusNotFound,
			fmt.Sprintf("Den Speicher „%s“ gibt es nicht (mehr).", name), nil)
	}
	return p, nil
}

// checkNotSystemPool: Pools, auf denen das System liegt, sind tabu (Regel 1).
func checkNotSystemPool(inv *disks.Inventory, pool string) *Error {
	if slices.Contains(inv.SystemPools, pool) {
		return newErr(CodeSystemPool, http.StatusForbidden,
			"Auf diesem Speicher liegt das Betriebssystem. Er kann hier nicht verändert werden.", nil)
	}
	return nil
}

// inUse fragt die übrigen Dienste (Freigaben, Apps), ob etwas auf dem
// Ziel liegt. Liefert Gründe in Klartext.
func (s *Service) inUse(ctx context.Context, target string) []string {
	if s.InUse == nil {
		return nil
	}
	return s.InUse(ctx, target)
}

func inUseErr(what string, reasons []string) *Error {
	return newErr(CodePoolInUse, http.StatusConflict, fmt.Sprintf(
		"%s wird noch verwendet: %s. Bitte zuerst dort entfernen.", what, strings.Join(reasons, ", ")), nil)
}

// poolMembers sind die Platten im Inventar, die zum Pool gehören.
func poolMembers(inv *disks.Inventory, pool string) []*disks.Disk {
	var out []*disks.Disk
	for _, d := range inv.Disks {
		if d.Pool == pool && d.ByID != "" {
			out = append(out, d)
		}
	}
	return out
}

func fingerprints(ds []*disks.Disk) []disks.Fingerprint {
	out := make([]disks.Fingerprint, len(ds))
	for i, d := range ds {
		out[i] = d.Fingerprint()
	}
	return out
}

// confirmSerial: einzutippen ist die Seriennummer (Regel 2); ohne
// Seriennummer (nur Entwicklungsmodus) die WWN.
func confirmSerial(d *disks.Disk) string {
	if d.Serial != "" {
		return d.Serial
	}
	if d.WWN != "" {
		return d.WWN
	}
	return d.Label()
}

// newDisks prüft neue Platten (Regel 1, 3, 4) und baut die Lösch-Schritte.
func newDisks(inv *disks.Inventory, ids []string) ([]*disks.Disk, []sysexec.Cmd, []string, *Error) {
	if len(ids) == 0 {
		return nil, nil, nil, newErr(CodeNoDisks, http.StatusBadRequest, "Bitte mindestens eine Platte wählen.", nil)
	}
	if len(ids) > maxPoolDisks {
		return nil, nil, nil, newErr(CodeInvalidDisk, http.StatusBadRequest, "Zu viele Platten.", nil)
	}
	seen := map[string]bool{}
	var out []*disks.Disk
	var wipe []sysexec.Cmd
	var wipeNames []string
	for _, id := range ids {
		if _, err := sysexec.ParseByID(id); err != nil {
			return nil, nil, nil, newErr(CodeInvalidDisk, http.StatusBadRequest,
				"Platten werden nur über /dev/disk/by-id/… angegeben.", err)
		}
		if seen[id] {
			return nil, nil, nil, newErr(CodeInvalidDisk, http.StatusBadRequest, "Eine Platte ist doppelt gewählt.", nil)
		}
		seen[id] = true
	}
	if err := inv.RequireAvailable(ids); err != nil {
		return nil, nil, nil, diskErr(err)
	}
	for _, id := range ids {
		d, _ := inv.Lookup(id)
		out = append(out, d)
		if d.HasData {
			c, err := sysexec.WipefsAll(sysexec.ByID(id))
			if err != nil {
				return nil, nil, nil, errInternal(err)
			}
			wipe = append(wipe, c)
			wipeNames = append(wipeNames, d.Label())
		}
	}
	if len(wipe) > 0 {
		wipe = append(wipe, sysexec.UdevSettle())
	}
	return out, wipe, wipeNames, nil
}

// recheckNewDisks: dieselben Platten, frei, keine neuen Daten.
func recheckNewDisks(inv *disks.Inventory, cmds []sysexec.Cmd, fps []disks.Fingerprint, ids []string) *Error {
	if len(fps) > 0 {
		if err := inv.Match(fps); err != nil {
			return diskErr(err)
		}
	}
	if err := inv.RequireAvailable(ids); err != nil {
		return diskErr(err)
	}
	wiped := map[string]bool{}
	for _, c := range cmds {
		if c.Program() == sysexec.Wipefs {
			for _, d := range c.Devices() {
				wiped[string(d)] = true
			}
		}
	}
	for _, id := range ids {
		if d, _ := inv.Lookup(id); d != nil && d.HasData && !wiped[id] {
			return newErr(CodeDataAppeared, http.StatusConflict, fmt.Sprintf(
				"Auf %s sind seit der Vorschau Daten aufgetaucht. Bitte die Vorschau neu erstellen.", d.Label()), nil)
		}
	}
	return nil
}

func wipeWarning(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	return []string{"Auf diesen Platten liegen Daten, die unwiderruflich gelöscht werden: " + strings.Join(names, ", ") + "."}
}

func parsePool(name string) (sysexec.PoolName, *Error) {
	p, err := sysexec.ParsePoolName(name)
	if err != nil {
		return "", newErr(CodeInvalidPoolName, http.StatusBadRequest, "Dieser Speichername ist ungültig.", err)
	}
	return p, nil
}

// ---------------------------------------------------------------------------
// pool.destroy

// PreviewPoolDestroy plant das Löschen eines ganzen Pools.
func (s *Service) PreviewPoolDestroy(ctx context.Context, a Actor, in PoolTargetParams) (*Preview, error) {
	if !a.Admin {
		return nil, errForbidden()
	}
	name, e := parsePool(in.Pool)
	if e != nil {
		return nil, e
	}
	inv, e := s.inventory(ctx, true)
	if e != nil {
		return nil, e
	}
	if e := checkNotSystemPool(inv, string(name)); e != nil {
		return nil, e
	}
	pool, e := s.poolStatus(ctx, name)
	if e != nil {
		return nil, e
	}
	if r := s.inUse(ctx, string(name)); len(r) > 0 {
		return nil, inUseErr("Dieser Speicher", r)
	}
	members := poolMembers(inv, string(name))
	cmd, err := sysexec.ZpoolDestroy(name)
	if err != nil {
		return nil, errInternal(err)
	}
	locks := []string{poolLock(string(name))}
	sum := OpSummary{Pool: string(name)}
	for _, d := range members {
		locks = append(locks, diskLock(d.ByID))
		sum.Disks = append(sum.Disks, summaryDisk(d))
	}
	_ = pool
	var used string
	if u, ok := s.poolUsage(ctx, name); ok {
		used = layout.Size(u)
	}
	sum.Text = fmt.Sprintf("Der Speicher „%s“ wird gelöscht. Alle Ordner, Dateien und Schnappschüsse darauf sind danach unwiderruflich weg.", name)
	if used != "" {
		sum.Text += " Belegt sind derzeit " + used + "."
	}
	sum.Warnings = []string{"Das lässt sich nicht rückgängig machen. Gibt es eine Sicherung?"}
	return s.savePlan(ctx, a, planSpec{
		action: ActionPoolDestroy, confirm: string(name), locks: locks,
		params: PoolTargetParams{Pool: string(name)}, summary: sum,
		cmds: []sysexec.Cmd{cmd}, fps: fingerprints(members),
		audit: map[string]any{"pool": name},
	})
}

// poolUsage liefert den belegten Platz (für den Klartext; Fehler egal).
func (s *Service) poolUsage(ctx context.Context, name sysexec.PoolName) (uint64, bool) {
	res, err := s.Run.Run(ctx, sysexec.ZpoolListJSON())
	if err != nil {
		return 0, false
	}
	pools, err := zfs.ParsePoolList(res.Stdout)
	if err != nil {
		return 0, false
	}
	if p, ok := pools[string(name)]; ok {
		return p.AllocBytes, true
	}
	return 0, false
}

func (s *Service) recheckPoolDestroy(ctx context.Context, p store.Plan, fps []disks.Fingerprint) *Error {
	var params PoolTargetParams
	if err := json.Unmarshal(p.Params, &params); err != nil {
		return errInternal(err)
	}
	name, e := parsePool(params.Pool)
	if e != nil {
		return e
	}
	inv, e := s.inventory(ctx, true)
	if e != nil {
		return e
	}
	if e := checkNotSystemPool(inv, string(name)); e != nil {
		return e
	}
	if len(fps) > 0 {
		if err := inv.Match(fps); err != nil {
			return diskErr(err)
		}
	}
	if _, e := s.poolStatus(ctx, name); e != nil {
		return e
	}
	if r := s.inUse(ctx, string(name)); len(r) > 0 {
		return inUseErr("Dieser Speicher", r)
	}
	return nil
}

// ---------------------------------------------------------------------------
// pool.replace

const (
	// minVdevSize ist die kleinste Platte, die ZFS annimmt (SPA_MINDEVSIZE).
	// Kleinere Angaben bedeuten „unbekannt“: eine defekte Platte meldet oft
	// 0 Bytes, ZFS bei unbekannter Größe nur den Platz seiner Kennungen.
	minVdevSize = 64 << 20
	// replaceReserve deckt ab, was zpool replace auf der neuen Platte neben
	// den Daten belegt: Anfang, Reserve-Partition und Ausrichtung sind
	// zusammen höchstens 80 MiB (bei 4K-Sektoren, sonst rund 10), dazu
	// Partitionstabelle und ZFS-Kennungen. Die Sektorgröße ist hier nicht
	// bekannt, deshalb gilt der größere Wert.
	replaceReserve = 96 << 20
)

// partOf meldet, ob path die Platte dev oder eine Partition davon ist
// (/dev/sda → /dev/sda1, /dev/nvme0n1 → /dev/nvme0n1p1). Ein gleicher
// Anfang reicht nicht: /dev/sdaa1 gehört nicht zu /dev/sda.
func partOf(path, dev string) bool {
	rest, ok := strings.CutPrefix(path, dev)
	if !ok || dev == "" {
		return false
	}
	if rest == "" {
		return true
	}
	if last := dev[len(dev)-1]; last >= '0' && last <= '9' {
		if rest, ok = strings.CutPrefix(rest, "p"); !ok {
			return false
		}
	}
	return isDigits(rest)
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// diskOfLeaf findet die Platte im Inventar zu einem Gerät aus zpool status.
// Ein by-id-Pfad nennt die Platte selbst. Ein Kernel-Pfad gilt nur, solange
// ZFS das Gerät geöffnet hat: Fehlt es, kann /dev/sdb1 längst eine andere
// Platte sein.
func diskOfLeaf(inv *disks.Inventory, v *zfs.Vdev) *disks.Disk {
	if v == nil || v.Path == "" {
		return nil
	}
	if strings.HasPrefix(v.Path, sysexec.ByIDDir) {
		path := v.Path
		if i := strings.LastIndex(path, "-part"); i > 0 && isDigits(path[i+len("-part"):]) {
			path = path[:i]
		}
		d, _ := inv.Lookup(path)
		return d
	}
	if v.State != "ONLINE" && v.State != "DEGRADED" {
		return nil
	}
	for _, d := range inv.Disks {
		if partOf(v.Path, d.DevPath) {
			return d
		}
	}
	return nil
}

// checkReplaceSize lehnt den Tausch ab, wenn nicht feststeht, dass die neue
// Platte groß genug ist. Sonst würde sie gelöscht und zpool replace danach
// scheitern. Die neue Platte muss mindestens so groß wie die alte sein.
// Meldet ZFS eine Mindestgröße, muss auch nach der Partitionierung genug
// Platz bleiben. Das gilt auch bei gleicher Rohgröße (andere Sektorgröße).
func checkReplaceSize(inv *disks.Inventory, old *zfs.Vdev, newDisk *disks.Disk) *Error {
	oldDisk := diskOfLeaf(inv, old)
	if oldDisk != nil && oldDisk != newDisk && oldDisk.SizeBytes >= max(minVdevSize, old.MinDevSize) {
		if newDisk.SizeBytes < oldDisk.SizeBytes {
			return newErr(CodeDiskTooSmall, http.StatusConflict, fmt.Sprintf(
				"Die neue Platte (%s) ist um %d Byte kleiner als die alte (%s).",
				layout.Size(newDisk.SizeBytes), oldDisk.SizeBytes-newDisk.SizeBytes, layout.Size(oldDisk.SizeBytes)), nil)
		}
	} else if old.MinDevSize < minVdevSize {
		return newErr(CodeDiskTooSmall, http.StatusConflict,
			"Die alte Platte ist nicht lesbar und ZFS meldet keine Mindestgröße. Ob die neue Platte groß genug ist, lässt sich nicht sicher prüfen. Der Tausch wurde abgelehnt, es wurde nichts gelöscht.", nil)
	}
	if old.MinDevSize >= minVdevSize && (newDisk.SizeBytes < replaceReserve || newDisk.SizeBytes-replaceReserve < old.MinDevSize) {
		return newErr(CodeDiskTooSmall, http.StatusConflict, fmt.Sprintf(
			"Die neue Platte ist zu klein (%d Byte). oraOS benötigt mindestens %d Byte für ZFS und %d MiB Reserve für die Partitionierung. Es wurde nichts gelöscht.",
			newDisk.SizeBytes, old.MinDevSize, replaceReserve>>20), nil)
	}
	return nil
}

// PreviewPoolReplace plant den Tausch einer Platte.
func (s *Service) PreviewPoolReplace(ctx context.Context, a Actor, in PoolReplaceParams) (*Preview, error) {
	if !a.Admin {
		return nil, errForbidden()
	}
	name, e := parsePool(in.Pool)
	if e != nil {
		return nil, e
	}
	ref, err := sysexec.ParseVdevRef(in.Old)
	if err != nil {
		return nil, newErr(CodeVdevNotFound, http.StatusBadRequest, "Die alte Platte ist ungültig angegeben.", err)
	}
	inv, e := s.inventory(ctx, true)
	if e != nil {
		return nil, e
	}
	if e := checkNotSystemPool(inv, string(name)); e != nil {
		return nil, e
	}
	pool, e := s.poolStatus(ctx, name)
	if e != nil {
		return nil, e
	}
	old := pool.FindByGUID(string(ref))
	if old == nil || len(old.Children) > 0 {
		return nil, newErr(CodeVdevNotFound, http.StatusNotFound,
			"Die alte Platte gehört nicht (mehr) zu diesem Speicher.", nil)
	}
	nd, wipe, wipeNames, e := newDisks(inv, []string{in.New})
	if e != nil {
		return nil, e
	}
	newDisk := nd[0]
	if e := checkReplaceSize(inv, old, newDisk); e != nil {
		return nil, e
	}
	rep, err := sysexec.ZpoolReplace(name, ref, sysexec.ByID(newDisk.ByID))
	if err != nil {
		return nil, errInternal(err)
	}
	cmds := append(wipe, rep)
	oldLabel := old.Name
	if oldDisk := diskOfLeaf(inv, old); oldDisk != nil {
		oldLabel = oldDisk.Label()
	}
	sum := OpSummary{
		Pool: string(name), Target: oldLabel, Disks: []SummaryDisk{summaryDisk(newDisk)},
		Wipe: wipeNames, Warnings: wipeWarning(wipeNames),
		Text: fmt.Sprintf("Im Speicher „%s“ wird %s durch %s ersetzt. Danach werden die Daten auf die neue Platte kopiert (das kann Stunden dauern). Der Speicher bleibt dabei nutzbar.",
			name, oldLabel, newDisk.Label()),
	}
	return s.savePlan(ctx, a, planSpec{
		action: ActionPoolReplace, confirm: confirmSerial(newDisk),
		locks:   []string{poolLock(string(name)), diskLock(newDisk.ByID)},
		params:  PoolReplaceParams{Pool: string(name), Old: string(ref), New: newDisk.ByID},
		summary: sum, cmds: cmds, fps: []disks.Fingerprint{newDisk.Fingerprint()},
		audit: map[string]any{"pool": name, "old": ref, "oldLabel": oldLabel},
	})
}

func (s *Service) recheckPoolReplace(ctx context.Context, p store.Plan, cmds []sysexec.Cmd, fps []disks.Fingerprint) *Error {
	var params PoolReplaceParams
	if err := json.Unmarshal(p.Params, &params); err != nil {
		return errInternal(err)
	}
	name, e := parsePool(params.Pool)
	if e != nil {
		return e
	}
	inv, e := s.inventory(ctx, true)
	if e != nil {
		return e
	}
	if e := checkNotSystemPool(inv, string(name)); e != nil {
		return e
	}
	if e := recheckNewDisks(inv, cmds, fps, []string{params.New}); e != nil {
		return e
	}
	pool, e := s.poolStatus(ctx, name)
	if e != nil {
		return e
	}
	old := pool.FindByGUID(params.Old)
	if old == nil || len(old.Children) > 0 {
		return newErr(CodeVdevNotFound, http.StatusConflict, "Die alte Platte gehört nicht mehr zu diesem Speicher.", nil)
	}
	newDisk, ok := inv.Lookup(params.New)
	if !ok {
		return diskErr(disks.ErrUnknownDisk)
	}
	return checkReplaceSize(inv, old, newDisk)
}

// ---------------------------------------------------------------------------
// pool.expand

// Erweiterungs-Arten.
const (
	expandAttachMirror = "attach-mirror" // Einzelplatte/Spiegel + 1 Platte → (mehr) Spiegel
	expandAddMirror    = "add-mirror"    // Spiegel + 2 Platten → zweites Spiegelpaar
	expandAttachRaidz  = "attach-raidz"  // raidz + 1 Platte → raidz-Erweiterung
	expandAddRaidz     = "add-raidz"     // raidz + N Platten → zweite raidz-Gruppe
)

func raidzKind(v *zfs.Vdev) sysexec.VdevKind {
	switch {
	case strings.HasPrefix(v.Name, "raidz3"):
		return "raidz3"
	case strings.HasPrefix(v.Name, "raidz2"):
		return sysexec.VdevRaidZ2
	}
	return sysexec.VdevRaidZ1
}

// expandPlan wählt die Art der Erweiterung (oder lehnt ab).
func expandPlan(pool *zfs.Pool, n int) (mode string, target *zfs.Vdev, kind sysexec.VdevKind, e *Error) {
	if len(pool.Vdevs) == 0 {
		return "", nil, "", newErr(CodeInvalidLayout, http.StatusConflict, "Der Speicher hat keine Datenplatten.", nil)
	}
	first := pool.Vdevs[0]
	for _, v := range pool.Vdevs[1:] {
		if v.Type != first.Type || len(v.Children) != len(first.Children) {
			return "", nil, "", newErr(CodeInvalidLayout, http.StatusConflict,
				"Dieser Speicher ist ungewöhnlich aufgebaut und kann hier nicht erweitert werden.", nil)
		}
	}
	switch {
	case first.Type == "disk" && len(pool.Vdevs) == 1 && n == 1:
		return expandAttachMirror, first, sysexec.VdevMirror, nil
	case first.Type == "mirror" && n == 1 && len(pool.Vdevs) == 1:
		return expandAttachMirror, first, sysexec.VdevMirror, nil
	case first.Type == "mirror" && n == 2:
		return expandAddMirror, nil, sysexec.VdevMirror, nil
	case first.Type == "raidz" && n == 1 && len(pool.Vdevs) == 1:
		return expandAttachRaidz, first, raidzKind(first), nil
	case first.Type == "raidz" && n == len(first.Children):
		return expandAddRaidz, nil, raidzKind(first), nil
	}
	hint := ""
	switch first.Type {
	case "disk":
		hint = " Möglich ist hier: 1 Platte (wird zum Spiegel)."
	case "mirror":
		hint = " Möglich ist hier: 2 Platten (zusätzliches Paar) oder 1 Platte bei einem einzelnen Spiegel."
	case "raidz":
		hint = fmt.Sprintf(" Möglich ist hier: 1 Platte oder %d Platten.", len(first.Children))
	}
	return "", nil, "", newErr(CodeInvalidLayout, http.StatusConflict,
		"Mit dieser Anzahl Platten kann der Speicher nicht sicher erweitert werden."+hint, nil)
}

// PreviewPoolExpand plant das Erweitern eines Pools.
func (s *Service) PreviewPoolExpand(ctx context.Context, a Actor, in PoolExpandParams) (*Preview, error) {
	if !a.Admin {
		return nil, errForbidden()
	}
	name, e := parsePool(in.Pool)
	if e != nil {
		return nil, e
	}
	inv, e := s.inventory(ctx, true)
	if e != nil {
		return nil, e
	}
	if e := checkNotSystemPool(inv, string(name)); e != nil {
		return nil, e
	}
	pool, e := s.poolStatus(ctx, name)
	if e != nil {
		return nil, e
	}
	nd, wipe, wipeNames, e := newDisks(inv, in.Disks)
	if e != nil {
		return nil, e
	}
	mode, target, kind, e := expandPlan(pool, len(nd))
	if e != nil {
		return nil, e
	}
	// Die neue Platte muss mindestens so groß sein wie die kleinste im Ziel.
	var minSize uint64
	for _, d := range poolMembers(inv, string(name)) {
		if minSize == 0 || d.SizeBytes < minSize {
			minSize = d.SizeBytes
		}
	}
	if target != nil && minSize > 0 && nd[0].SizeBytes < minSize {
		return nil, newErr(CodeDiskTooSmall, http.StatusConflict, fmt.Sprintf(
			"Die neue Platte (%s) ist kleiner als die vorhandenen (%s).",
			layout.Size(nd[0].SizeBytes), layout.Size(minSize)), nil)
	}
	cmds := append([]sysexec.Cmd{}, wipe...)
	ids := make([]string, len(nd))
	sum := OpSummary{Pool: string(name), Mode: mode, Wipe: wipeNames, Warnings: wipeWarning(wipeNames)}
	for i, d := range nd {
		ids[i] = d.ByID
		sum.Disks = append(sum.Disks, summaryDisk(d))
	}
	switch mode {
	case expandAttachMirror, expandAttachRaidz:
		c, err := sysexec.ZpoolAttach(name, sysexec.VdevRef(target.GUID), sysexec.ByID(ids[0]))
		if err != nil {
			return nil, errInternal(err)
		}
		cmds = append(cmds, c)
		if mode == expandAttachMirror {
			sum.Text = fmt.Sprintf("%s wird als Spiegel zum Speicher „%s“ hinzugefügt. Danach liegen alle Daten doppelt vor – der Speicher wird sicherer, aber nicht größer.", nd[0].Label(), name)
		} else {
			sum.Text = fmt.Sprintf("%s wird in den Speicher „%s“ eingegliedert. Er wird größer; das Umverteilen der Daten kann viele Stunden dauern. Der Speicher bleibt dabei nutzbar.", nd[0].Label(), name)
			sum.Warnings = append(sum.Warnings, "Benötigt OpenZFS 2.3 oder neuer.")
		}
	default:
		var bys []sysexec.ByID
		for _, id := range ids {
			bys = append(bys, sysexec.ByID(id))
		}
		c, err := sysexec.ZpoolAdd(name, sysexec.Vdev{Kind: kind, Disks: bys})
		if err != nil {
			return nil, errInternal(err)
		}
		cmds = append(cmds, c)
		sum.Text = fmt.Sprintf("Der Speicher „%s“ wird um %d Platten erweitert (gleicher Aufbau wie bisher). Er wird dadurch größer. Achtung: Diese Platten lassen sich später nicht wieder entfernen.", name, len(nd))
	}
	locks := []string{poolLock(string(name))}
	for _, id := range ids {
		locks = append(locks, diskLock(id))
	}
	return s.savePlan(ctx, a, planSpec{
		action: ActionPoolExpand, confirm: string(name), locks: locks,
		params: PoolExpandParams{Pool: string(name), Disks: ids}, summary: sum,
		cmds: cmds, fps: fingerprints(nd), audit: map[string]any{"pool": name, "mode": mode},
	})
}

func (s *Service) recheckPoolExpand(ctx context.Context, p store.Plan, cmds []sysexec.Cmd, fps []disks.Fingerprint) *Error {
	var params PoolExpandParams
	if err := json.Unmarshal(p.Params, &params); err != nil {
		return errInternal(err)
	}
	name, e := parsePool(params.Pool)
	if e != nil {
		return e
	}
	inv, e := s.inventory(ctx, true)
	if e != nil {
		return e
	}
	if e := checkNotSystemPool(inv, string(name)); e != nil {
		return e
	}
	if e := recheckNewDisks(inv, cmds, fps, params.Disks); e != nil {
		return e
	}
	pool, e := s.poolStatus(ctx, name)
	if e != nil {
		return e
	}
	// Der Aufbau des Pools darf sich seit der Vorschau nicht geändert haben.
	for _, c := range cmds {
		args := c.Args()
		if c.Program() == sysexec.Zpool && len(args) >= 3 && args[0] == "attach" {
			if pool.FindByGUID(args[2]) == nil {
				return newErr(CodeVdevNotFound, http.StatusConflict, "Der Aufbau des Speichers hat sich geändert. Bitte die Vorschau neu erstellen.", nil)
			}
		}
	}
	if _, _, _, e := expandPlan(pool, len(params.Disks)); e != nil {
		return e
	}
	return nil
}
