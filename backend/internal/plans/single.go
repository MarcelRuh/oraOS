package plans

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"

	"oraos/internal/disks"
	"oraos/internal/single"
	"oraos/internal/store"
	"oraos/internal/sysexec"
)

const ActionDiskCreate = "disk.create"

type DiskCreateParams struct {
	Name string `json:"name"`
	ByID string `json:"byId"`
}

func (s *Service) blankDisk(ctx context.Context, c single.Config, expected []disks.Fingerprint) (*disks.Disk, *Error) {
	if !c.Valid() || c.State != "ready" {
		return nil, newErr(CodeInvalidDisk, 400, "Name (1–48 Zeichen) oder Gerätekennung ungültig.", nil)
	}
	if err := s.Single.Available(); err != nil {
		return nil, newErr(CodeDiskNotAvailable, 409, err.Error(), err)
	}
	inv, e := s.inventory(ctx, false)
	if e != nil {
		return nil, e
	}
	if expected != nil {
		if err := inv.Match(expected); err != nil {
			return nil, diskErr(err)
		}
	}
	if err := inv.RequireAvailable([]string{c.ByID}); err != nil {
		return nil, diskErr(err)
	}
	d, ok := inv.Lookup(c.ByID)
	if !ok || d.Serial == "" || d.SizeBytes == 0 {
		return nil, newErr(CodeInvalidDisk, 409, "Seriennummer oder Größe fehlt.", nil)
	}
	if d.HasData {
		return nil, newErr(CodeDataAppeared, 409, "Nur eine leere Platte ohne Partitionen oder Daten ist zulässig.", nil)
	}
	return d, nil
}

func (s *Service) PreviewDiskCreate(ctx context.Context, a Actor, in DiskCreateParams) (*Preview, error) {
	if !a.Admin {
		return nil, errForbidden()
	}
	c := single.Config{Name: in.Name, ByID: in.ByID, UUID: uuid.NewString(), State: "ready"}
	d, e := s.blankDisk(ctx, c, nil)
	if e != nil {
		return nil, e
	}
	cmd, err := sysexec.Mke2fsSingle(c.ByID, c.UUID)
	if err != nil {
		return nil, errInternal(err)
	}
	return s.savePlan(ctx, a, planSpec{
		action: ActionDiskCreate, confirm: d.Serial, locks: []string{"single:create", diskLock(c.ByID)},
		params: c, summary: OpSummary{Target: c.Name, Text: fmt.Sprintf("%s als Einzellaufwerk „%s“ mit ext4 formatieren. /DATA bleibt zunächst unverändert.", d.Label(), c.Name), Disks: []SummaryDisk{summaryDisk(d)}, Warnings: []string{"Alle Daten auf dieser Platte gehen verloren. Das Einzellaufwerk bietet keinen Schutz bei einem Plattenausfall."}},
		cmds: []sysexec.Cmd{cmd}, fps: []disks.Fingerprint{d.Fingerprint()},
	})
}

func (s *Service) recheckSingle(ctx context.Context, p store.Plan, cmds []sysexec.Cmd, fps []disks.Fingerprint) *Error {
	var c single.Config
	if err := json.Unmarshal(p.Params, &c); err != nil {
		return errInternal(err)
	}
	want, err := sysexec.Mke2fsSingle(c.ByID, c.UUID)
	if err != nil || len(cmds) != 1 || !cmds[0].Equal(want) || len(fps) != 1 || fps[0].ByID != c.ByID || fps[0].Serial != p.ConfirmText {
		return errInternal(errors.New("Einzelplattenplan widersprüchlich"))
	}
	_, e := s.blankDisk(ctx, c, fps)
	return e
}

func (s *Service) attachSingle(p store.Plan) *Error {
	var c single.Config
	if err := json.Unmarshal(p.Params, &c); err != nil {
		return errInternal(err)
	}
	if err := s.Single.Attach(c); err != nil {
		return newErr(CodeMountpointBusy, http.StatusConflict, "Die Platte wurde formatiert, konnte aber nicht eingebunden werden. Bitte nicht neu formatieren.", err)
	}
	return nil
}

func (s *Service) ScheduleSingle(ctx context.Context, a Actor, id, confirm string) error {
	if !a.Admin {
		return errForbidden()
	}
	err := s.Single.Schedule(id, confirm, func() error {
		return s.audit(ctx, a, "disk.migrate", "confirmed", "", map[string]string{"byId": id, "source": "/DATA"})
	})
	if err != nil {
		return newErr(CodeDiskNotAvailable, 409, err.Error(), err)
	}
	return nil
}
