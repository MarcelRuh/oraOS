package plans

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"oraos/internal/disks"
	"oraos/internal/mdraid"
	"oraos/internal/store"
	"oraos/internal/sysexec"
)

const ActionRaidCreate = "raid.create"

type RaidCreateParams = mdraid.Params

func (s *Service) raidDisks(ctx context.Context, c mdraid.Config, fps []disks.Fingerprint) ([]*disks.Disk, *Error) {
	if s.RAID == nil {
		return nil, newErr(CodeDiskNotAvailable, 503, "Linux-RAID ist nicht verfügbar.", nil)
	}
	if err := s.RAID.CheckFree(c); err != nil {
		return nil, newErr(CodeDiskNotAvailable, 409, "Name oder Platten sind bereits belegt oder nicht prüfbar.", err)
	}
	inv, e := s.inventory(ctx, false)
	if e != nil {
		return nil, e
	}
	if fps != nil {
		if err := inv.Match(fps); err != nil {
			return nil, diskErr(err)
		}
	}
	if err := inv.RequireAvailable(c.ByIDs); err != nil {
		return nil, diskErr(err)
	}
	if inv.ZFSAvailable {
		if e := s.checkPoolFree(ctx, sysexec.PoolName(c.Name)); e != nil {
			return nil, e
		}
	}
	var out []*disks.Disk
	seen := map[string]bool{}
	for _, id := range c.ByIDs {
		d, ok := inv.Lookup(id)
		if !ok || d.Serial == "" || d.SizeBytes == 0 || d.LayoutID == "" || d.DevPath == "" || seen[d.DevPath] || seen["serial:"+d.Serial] || d.WWN != "" && seen["wwn:"+d.WWN] {
			return nil, newErr(CodeInvalidDisk, 409, "Die ausgewählten Laufwerke konnten nicht eindeutig geprüft werden.", nil)
		}
		if d.HasData {
			return nil, newErr(CodeDataAppeared, 409, "Linux-RAID benötigt leere Laufwerke. Es wurden Daten erkannt.", nil)
		}
		seen[d.DevPath] = true
		seen["serial:"+d.Serial] = true
		seen["wwn:"+d.WWN] = true
		out = append(out, d)
	}
	return out, nil
}

func (s *Service) PreviewRaidCreate(ctx context.Context, a Actor, in RaidCreateParams) (*Preview, error) {
	if !a.Admin {
		return nil, errForbidden()
	}
	c := mdraid.Config{Params: in, ID: uuid.NewString(), FSID: uuid.NewString()}
	cmds, err := c.Commands()
	if err != nil {
		return nil, newErr(CodeInvalidDisk, 400, "Name, RAID-Typ oder Plattenauswahl ungültig.", err)
	}
	ds, e := s.raidDisks(ctx, c, nil)
	if e != nil {
		return nil, e
	}
	locks := []string{"raid:create", poolLock(c.Name)}
	var fps []disks.Fingerprint
	sum := OpSummary{Target: c.Name, Text: fmt.Sprintf("%s „%s“ mit ext4 auf %d Laufwerken erstellen.", strings.ToUpper(c.Level), c.Name, len(ds)), Warnings: []string{"Alle ausgewählten Laufwerke werden neu eingerichtet. Ihre bisherigen Inhalte gehen verloren. Bis zum Abschluss der Synchronisierung ist der Ausfallschutz eingeschränkt."}}
	for _, d := range ds {
		locks = append(locks, diskLock(d.ByID))
		fps = append(fps, d.Fingerprint())
		sum.Disks = append(sum.Disks, summaryDisk(d))
	}
	return s.savePlan(ctx, a, planSpec{action: ActionRaidCreate, confirm: c.Name, locks: locks, params: c, summary: sum, cmds: cmds, fps: fps})
}

func (s *Service) recheckRAID(ctx context.Context, p store.Plan, cmds []sysexec.Cmd, fps []disks.Fingerprint) *Error {
	var c mdraid.Config
	if err := json.Unmarshal(p.Params, &c); err != nil {
		return errInternal(err)
	}
	want, err := c.Commands()
	if err != nil || len(fps) != len(c.ByIDs) || p.ConfirmText != c.Name || !slices.EqualFunc(cmds, want, sysexec.Cmd.Equal) {
		return errInternal(errors.New("RAID-Plan widersprüchlich"))
	}
	for i, fp := range fps {
		if fp.ByID != c.ByIDs[i] {
			return errInternal(errors.New("RAID-Laufwerke stimmen nicht überein"))
		}
	}
	_, e := s.raidDisks(ctx, c, fps)
	return e
}

func (s *Service) raidPermit(p store.Plan, cmds []sysexec.Cmd, fps []disks.Fingerprint) func(context.Context, sysexec.Cmd) error {
	base := s.permitCheck(fps, "")
	return func(ctx context.Context, cmd sysexec.Cmd) error {
		if cmd.Equal(cmds[0]) {
			if err := base(ctx, cmd); err != nil {
				return err
			}
			if e := s.recheckRAID(ctx, p, cmds, fps); e != nil {
				return e
			}
			return nil
		}
		// The new md device now holds the disks. Validate fingerprints AND its
		// exact membership instead of asking the scanner for free physical disks.
		if !cmd.Equal(cmds[2]) {
			return disks.ErrNotAvailable
		}
		var c mdraid.Config
		if err := json.Unmarshal(p.Params, &c); err != nil {
			return err
		}
		inv, err := s.Disks.Identify(ctx)
		if err != nil {
			return err
		}
		if inv.FailClosed || inv.Container != "" {
			return disks.ErrNotAvailable
		}
		if err := inv.Match(fps); err != nil {
			return err
		}
		for _, fp := range fps {
			if d, ok := inv.Lookup(fp.ByID); !ok || d.Role == disks.RoleSystem {
				return disks.ErrNotAvailable
			}
		}
		return s.RAID.BeforeFormat(c)
	}
}

func (s *Service) attachRAID(p store.Plan) *Error {
	var c mdraid.Config
	if err := json.Unmarshal(p.Params, &c); err != nil {
		return errInternal(err)
	}
	if err := c.Attach(); err != nil {
		return newErr(CodeMountpointBusy, 409, "Das RAID wurde formatiert, konnte aber nicht eingebunden werden. Bitte nicht neu formatieren.", err)
	}
	return nil
}
