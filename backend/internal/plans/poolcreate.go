package plans

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"oraos/internal/disks"
	"oraos/internal/layout"
	"oraos/internal/store"
	"oraos/internal/sysexec"
	"oraos/internal/zfs"
)

// ActionPoolCreate legt einen ZFS-Pool an.
const ActionPoolCreate = "pool.create"

// maxPoolDisks begrenzt die Auswahl einer Anfrage.
const maxPoolDisks = 128

// PoolCreateParams ist die Anfrage "Pool anlegen". Layout leer = Empfehlung.
type PoolCreateParams struct {
	Name   string   `json:"name"`
	Layout string   `json:"layout,omitempty"`
	Disks  []string `json:"disks"`
}

// SummaryDisk beschreibt eine Platte in der Vorschau.
type SummaryDisk struct {
	ByID      string   `json:"byId"`
	Label     string   `json:"label"`
	Serial    string   `json:"serial"`
	SizeBytes uint64   `json:"sizeBytes"`
	SizeText  string   `json:"sizeText"`
	SSD       bool     `json:"ssd"`
	HasData   bool     `json:"hasData"`
	DataHints []string `json:"dataHints,omitempty"`
}

// PoolCreateSummary ist der Klartext-Teil der Vorschau.
type PoolCreateSummary struct {
	Text       string         `json:"text"`
	Pool       string         `json:"pool"`
	Mountpoint string         `json:"mountpoint"`
	Layout     *layout.Layout `json:"layout"`
	Disks      []SummaryDisk  `json:"disks"`
	// Wipe sind Platten, deren alte Daten vorher gelöscht werden.
	Wipe []SummaryDisk `json:"wipe,omitempty"`
	// Unused sind gewählte Platten, die die Empfehlung frei lässt.
	Unused   []SummaryDisk `json:"unused,omitempty"`
	Warnings []string      `json:"warnings,omitempty"`
	Force    bool          `json:"force"`
	DevMode  bool          `json:"devMode,omitempty"`
}

// LayoutChoice sind die Layout-Möglichkeiten für eine Plattenauswahl.
type LayoutChoice struct {
	Options     []*layout.Layout `json:"options"`
	Recommended *layout.Layout   `json:"recommended"`
}

type poolRequest struct {
	name  sysexec.PoolName
	kind  layout.Kind // "" = Empfehlung
	disks []string
}

func parsePoolParams(p PoolCreateParams) (poolRequest, *Error) {
	name, err := sysexec.ParsePoolName(p.Name)
	if err != nil {
		return poolRequest{}, newErr(CodeInvalidPoolName, http.StatusBadRequest, err.Error(), err)
	}
	var kind layout.Kind
	if p.Layout != "" {
		for _, k := range layout.Kinds {
			if string(k) == p.Layout {
				kind = k
			}
		}
		if kind == "" {
			return poolRequest{}, newErr(CodeInvalidLayout, http.StatusBadRequest,
				fmt.Sprintf("Unbekannte Pool-Art %q.", p.Layout), nil)
		}
	}
	ids, e := parseDiskList(p.Disks)
	if e != nil {
		return poolRequest{}, e
	}
	return poolRequest{name: name, kind: kind, disks: ids}, nil
}

func parseDiskList(in []string) ([]string, *Error) {
	if len(in) == 0 {
		return nil, newErr(CodeNoDisks, http.StatusBadRequest, "Bitte mindestens eine Platte wählen.", nil)
	}
	if len(in) > maxPoolDisks {
		return nil, newErr(CodeNoDisks, http.StatusBadRequest,
			fmt.Sprintf("Höchstens %d Platten auf einmal.", maxPoolDisks), nil)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		id, err := sysexec.ParseByID(s)
		if err != nil {
			return nil, newErr(CodeInvalidDisk, http.StatusBadRequest, err.Error(), err)
		}
		if seen[string(id)] {
			return nil, newErr(CodeInvalidDisk, http.StatusBadRequest, "Eine Platte wurde doppelt gewählt.", nil)
		}
		seen[string(id)] = true
		out = append(out, string(id))
	}
	return out, nil
}

// inventory liest die Platten ein; Lücken in der Systemprüfung sperren alles.
func (s *Service) inventory(ctx context.Context, needZFS bool) (*disks.Inventory, *Error) {
	inv, err := s.Disks.Scan(ctx)
	if err != nil {
		return nil, newErr(CodeScanFailed, http.StatusInternalServerError,
			"Die Platten konnten nicht eingelesen werden.", err)
	}
	if needZFS && !inv.ZFSAvailable {
		return nil, newErr(CodeZFSMissing, http.StatusServiceUnavailable,
			"ZFS ist nicht installiert oder antwortet nicht.", nil)
	}
	if inv.FailClosed {
		msg := "Die Systemplatte konnte nicht sicher erkannt werden. Alle Platten sind gesperrt."
		if len(inv.Warnings) > 0 {
			msg += " " + strings.Join(inv.Warnings, " ")
		}
		return nil, newErr(CodeInventoryIncomplete, http.StatusServiceUnavailable, msg, nil)
	}
	return inv, nil
}

func diskErr(err error) *Error {
	switch {
	case errors.Is(err, disks.ErrUnknownDisk):
		return newErr(CodeDiskUnknown, http.StatusConflict, err.Error(), err)
	case errors.Is(err, disks.ErrNotAvailable):
		return newErr(CodeDiskNotAvailable, http.StatusConflict, err.Error(), err)
	case errors.Is(err, disks.ErrChanged):
		return newErr(CodeDiskChanged, http.StatusConflict, disks.ErrChanged.Error(), err)
	}
	return errInternal(err)
}

// checkPoolFree: Name nicht vergeben, Einhängepunkt frei.
func (s *Service) checkPoolFree(ctx context.Context, name sysexec.PoolName) *Error {
	res, err := s.Run.Run(ctx, sysexec.ZpoolListJSON())
	if err != nil {
		return newErr(CodeZFSMissing, http.StatusServiceUnavailable,
			"Die vorhandenen Pools konnten nicht gelesen werden.", err)
	}
	pools, err := zfs.ParsePoolList(res.Stdout)
	if err != nil {
		return errInternal(err)
	}
	if _, taken := pools[string(name)]; taken {
		return newErr(CodePoolNameTaken, http.StatusConflict,
			fmt.Sprintf("Es gibt schon einen Pool „%s“.", name), nil)
	}
	mp := sysexec.MountRoot + string(name)
	busy, err := s.mountpointBusy(mp)
	if busy {
		return newErr(CodeMountpointBusy, http.StatusConflict,
			fmt.Sprintf("Der Ordner %s existiert schon und ist nicht leer. Bitte einen anderen Namen wählen.", mp), err)
	}
	return nil
}

func layoutDisks(inv *disks.Inventory, ids []string) []layout.Disk {
	out := make([]layout.Disk, 0, len(ids))
	for _, id := range ids {
		d, _ := inv.Lookup(id)
		out = append(out, layout.Disk{ByID: d.ByID, SizeBytes: d.SizeBytes, SSD: d.SSD()})
	}
	return out
}

func summaryDisk(d *disks.Disk) SummaryDisk {
	return SummaryDisk{
		ByID: d.ByID, Label: d.Label(), Serial: d.Serial, SizeBytes: d.SizeBytes,
		SizeText: layout.Size(d.SizeBytes), SSD: d.SSD(), HasData: d.HasData, DataHints: d.DataHints,
	}
}

func chooseLayout(kind layout.Kind, in []layout.Disk) (*layout.Layout, *Error) {
	var l *layout.Layout
	var err error
	if kind == "" {
		l, err = layout.Recommend(in)
	} else {
		l, err = layout.Build(kind, in)
	}
	if errors.Is(err, layout.ErrInvalid) {
		return nil, newErr(CodeInvalidLayout, http.StatusBadRequest, err.Error(), err)
	}
	if err != nil {
		return nil, errInternal(err)
	}
	return l, nil
}

// PoolLayouts berechnet die Möglichkeiten für eine Auswahl (ohne Plan).
func (s *Service) PoolLayouts(ctx context.Context, a Actor, ids []string) (*LayoutChoice, error) {
	if !a.Admin {
		return nil, errForbidden()
	}
	list, e := parseDiskList(ids)
	if e != nil {
		return nil, e
	}
	inv, e := s.inventory(ctx, false)
	if e != nil {
		return nil, e
	}
	if err := inv.RequireAvailable(list); err != nil {
		return nil, diskErr(err)
	}
	in := layoutDisks(inv, list)
	opts, err := layout.Options(in)
	if err != nil {
		return nil, errInternal(err)
	}
	rec, e := chooseLayout("", in)
	if e != nil {
		return nil, e
	}
	return &LayoutChoice{Options: opts, Recommended: rec}, nil
}

// PreviewPoolCreate ist der Trockenlauf für "Pool anlegen" (Regel 2,
// Schritt 1): Er prüft alles, berechnet die exakten Befehle und speichert
// sie als Plan. Es wird nichts verändert.
func (s *Service) PreviewPoolCreate(ctx context.Context, a Actor, params PoolCreateParams) (*Preview, error) {
	if !a.Admin {
		return nil, errForbidden()
	}
	req, e := parsePoolParams(params)
	if e != nil {
		return nil, e
	}
	inv, e := s.inventory(ctx, true)
	if e != nil {
		return nil, e
	}
	if err := inv.RequireAvailable(req.disks); err != nil {
		return nil, diskErr(err)
	}
	if e := s.checkPoolFree(ctx, req.name); e != nil {
		return nil, e
	}
	l, e := chooseLayout(req.kind, layoutDisks(inv, req.disks))
	if e != nil {
		return nil, e
	}

	used := l.Disks()
	// Im Plan nur die tatsächlich genutzten Platten speichern. Die
	// Empfehlung kann einen Teil der ursprünglichen Auswahl freilassen.
	stored := PoolCreateParams{Name: string(req.name), Layout: string(l.Kind)}
	locks := []string{poolLock(string(req.name))}
	for _, id := range used {
		stored.Disks = append(stored.Disks, string(id))
		locks = append(locks, diskLock(string(id)))
	}
	if s.locks.anyLocked(locks) {
		return nil, errBusy()
	}

	sum := PoolCreateSummary{
		Pool: string(req.name), Mountpoint: sysexec.MountRoot + string(req.name),
		Layout: l, DevMode: s.DevMode,
	}
	var cmds []sysexec.Cmd
	var fps []disks.Fingerprint
	var wipeNames []string
	for _, id := range used {
		d, _ := inv.Lookup(string(id))
		sd := summaryDisk(d)
		sum.Disks = append(sum.Disks, sd)
		fps = append(fps, d.Fingerprint())
		if d.HasData {
			c, err := sysexec.WipefsAll(id)
			if err != nil {
				return nil, errInternal(err)
			}
			cmds = append(cmds, c)
			sum.Wipe = append(sum.Wipe, sd)
			wipeNames = append(wipeNames, d.Label())
		}
	}
	for _, id := range l.Unused {
		if d, ok := inv.Lookup(id); ok {
			sum.Unused = append(sum.Unused, summaryDisk(d))
		}
	}
	if len(cmds) > 0 {
		// Der Kernel muss die gelöschten Partitionen vergessen haben, bevor
		// zpool create die Platten öffnet.
		cmds = append(cmds, sysexec.UdevSettle())
	}
	sum.Force = len(sum.Wipe) > 0 || l.MixedSizes
	create, err := sysexec.ZpoolCreate(req.name, l.Vdevs, sysexec.CreateOptions{
		Ashift: 12, Autotrim: l.Autotrim, Force: sum.Force,
	})
	if err != nil {
		return nil, errInternal(err)
	}
	cmds = append(cmds, create)

	sum.Warnings = append(sum.Warnings, l.Warnings...)
	if len(wipeNames) > 0 {
		sum.Warnings = append(sum.Warnings,
			"Auf diesen Platten liegen Daten, die unwiderruflich gelöscht werden: "+strings.Join(wipeNames, ", ")+".")
	}
	if s.DevMode {
		sum.Warnings = append(sum.Warnings,
			"Entwicklungsmodus: Platten ohne Seriennummer werden über ihre WWN erkannt.")
	}
	sum.Text = poolText(sum)

	p := store.Plan{
		Action: ActionPoolCreate, ConfirmText: string(req.name), Locks: locks,
		SessionID: a.SessionID, UserID: a.UserID,
	}
	if p.Params, err = json.Marshal(stored); err != nil {
		return nil, errInternal(err)
	}
	if p.Summary, err = json.Marshal(sum); err != nil {
		return nil, errInternal(err)
	}
	if p.Commands, err = json.Marshal(cmds); err != nil {
		return nil, errInternal(err)
	}
	if p.Fingerprints, err = json.Marshal(fps); err != nil {
		return nil, errInternal(err)
	}
	if err := s.Store.CreatePlan(ctx, &p, int64(s.ttl().Seconds())); err != nil {
		return nil, errInternal(err)
	}
	if err := s.audit(ctx, a, ActionPoolCreate, "planned", p.ID, map[string]any{
		"pool": req.name, "layout": l.Kind, "disks": fps, "commands": cmdStrings(cmds),
	}); err != nil {
		return nil, errInternal(err)
	}
	pv, err := toPreview(p)
	if err != nil {
		return nil, errInternal(err)
	}
	return pv, nil
}

func poolText(sum PoolCreateSummary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Neuer Speicher „%s“ als %s aus %d Platte", sum.Pool, sum.Layout.Title, len(sum.Disks))
	if len(sum.Disks) != 1 {
		b.WriteString("n")
	}
	fmt.Fprintf(&b, ". Nutzbar: %s. %s Ordner: %s.", sum.Layout.UsableText, sum.Layout.ToleranceText, sum.Mountpoint)
	if len(sum.Wipe) > 0 {
		fmt.Fprintf(&b, " Vorher werden alle Daten auf %d Platte", len(sum.Wipe))
		if len(sum.Wipe) != 1 {
			b.WriteString("n")
		}
		b.WriteString(" gelöscht.")
	}
	return b.String()
}

// recheckPoolCreate prüft unter der Sperre erneut (Regel 2 + 4): dieselben
// Platten, keine Systemplatte, frei, keine neuen Daten, Name noch frei.
func (s *Service) recheckPoolCreate(ctx context.Context, p store.Plan, cmds []sysexec.Cmd, fps []disks.Fingerprint) *Error {
	var params PoolCreateParams
	if err := json.Unmarshal(p.Params, &params); err != nil {
		return errInternal(err)
	}
	req, e := parsePoolParams(params)
	if e != nil {
		return e
	}
	inv, e := s.inventory(ctx, true)
	if e != nil {
		return e
	}
	if err := inv.Match(fps); err != nil {
		return diskErr(err)
	}
	ids := make([]string, len(fps))
	for i, fp := range fps {
		ids[i] = fp.ByID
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
	return s.checkPoolFree(ctx, req.name)
}
