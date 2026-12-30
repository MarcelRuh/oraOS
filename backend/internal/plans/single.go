package plans

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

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
	Wipe bool   `json:"wipe,omitempty"`
}

// WipeLayout is populated by the server only after explicit consent.
type diskCreatePlan struct {
	single.Config
	WipeLayout string `json:"wipeLayout,omitempty"`
}

func (p diskCreatePlan) commands() ([]sysexec.Cmd, error) {
	format, err := sysexec.Mke2fsSingle(p.ByID, p.UUID)
	if err != nil {
		return nil, err
	}
	if p.WipeLayout == "" {
		return []sysexec.Cmd{format}, nil
	}
	wipe, err := sysexec.WipefsAll(sysexec.ByID(p.ByID))
	if err != nil {
		return nil, err
	}
	return []sysexec.Cmd{wipe, sysexec.UdevSettle(), format}, nil
}

func (s *Service) singleDisk(ctx context.Context, c single.Config, expected []disks.Fingerprint) (*disks.Disk, *Error) {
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
	if d.LayoutID == "" {
		return nil, newErr(CodeScanFailed, 409, "Der Inhalt des Laufwerks konnte nicht sicher geprüft werden. Bitte aktualisieren und erneut prüfen.", nil)
	}
	return d, nil
}

func (s *Service) PreviewDiskCreate(ctx context.Context, a Actor, in DiskCreateParams) (*Preview, error) {
	if !a.Admin {
		return nil, errForbidden()
	}
	c := single.Config{Name: in.Name, ByID: in.ByID, UUID: uuid.NewString(), State: "ready"}
	d, e := s.singleDisk(ctx, c, nil)
	if e != nil {
		return nil, e
	}
	if d.HasData != in.Wipe {
		return nil, newErr(CodeDataAppeared, 409, "Die Auswahl stimmt nicht mit dem Laufwerksinhalt überein. Bitte aktualisieren und das Löschen vorhandener Daten ausdrücklich bestätigen.", nil)
	}
	plan := diskCreatePlan{Config: c}
	summary := OpSummary{
		Target: c.Name, Disks: []SummaryDisk{summaryDisk(d)},
		Text:     fmt.Sprintf("%s als Einzellaufwerk „%s“ mit ext4 formatieren. /DATA bleibt zunächst unverändert.", d.Label(), c.Name),
		Warnings: []string{"Alle Daten auf dieser Platte gehen verloren. Das Einzellaufwerk bietet keinen Schutz bei einem Plattenausfall."},
	}
	if in.Wipe {
		plan.WipeLayout = d.LayoutID
		summary.Wipe = []string{d.Label()}
		summary.Text = fmt.Sprintf("Alle Partitionen und Daten auf %s löschen und die ganze Platte als Einzellaufwerk „%s“ mit ext4 einrichten. /DATA bleibt zunächst unverändert.", d.Label(), c.Name)
	}
	cmds, err := plan.commands()
	if err != nil {
		return nil, errInternal(err)
	}
	return s.savePlan(ctx, a, planSpec{
		action: ActionDiskCreate, confirm: d.Serial, locks: []string{"single:create", diskLock(c.ByID)},
		params: plan, summary: summary, cmds: cmds, fps: []disks.Fingerprint{d.Fingerprint()},
	})
}

func (s *Service) recheckSingle(ctx context.Context, p store.Plan, cmds []sysexec.Cmd, fps []disks.Fingerprint, beforeFormat bool) *Error {
	var plan diskCreatePlan
	if err := json.Unmarshal(p.Params, &plan); err != nil {
		return errInternal(err)
	}
	want, err := plan.commands()
	if err != nil || !slices.EqualFunc(cmds, want, sysexec.Cmd.Equal) || len(fps) != 1 || fps[0].ByID != plan.ByID || fps[0].Serial != p.ConfirmText {
		return errInternal(errors.New("Einzelplattenplan widersprüchlich"))
	}
	d, e := s.singleDisk(ctx, plan.Config, fps)
	if e != nil {
		return e
	}
	if plan.WipeLayout != "" && !beforeFormat {
		if !d.HasData || d.LayoutID != plan.WipeLayout {
			return newErr(CodeDiskChanged, 409, "Die Partitionen oder Dateisysteme haben sich seit der Vorschau geändert. Bitte erneut prüfen.", nil)
		}
	} else if d.HasData {
		// Even after a successful wipefs, never format over remaining or new signatures.
		return newErr(CodeDataAppeared, 409, "Auf der Platte wurden noch oder erneut Daten erkannt. Die Formatierung wurde gestoppt.", nil)
	}
	return nil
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

func (s *Service) ScheduleSingle(ctx context.Context, a Actor, id, confirm string, back bool) error {
	if !a.Admin {
		return errForbidden()
	}
	schedule, action := s.Single.Schedule, "disk.migrate"
	if back {
		schedule, action = s.Single.ScheduleReturn, "disk.return"
	}
	err := schedule(id, confirm, func() error {
		return s.audit(ctx, a, action, "confirmed", "", map[string]string{"byId": id, "source": "/DATA"})
	})
	if err != nil {
		return newErr(CodeDiskNotAvailable, 409, err.Error(), err)
	}
	return nil
}
