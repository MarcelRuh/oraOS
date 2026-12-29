package files

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"oraos/internal/backupcrypt"
	"oraos/internal/backupdest"
	"oraos/internal/notify"
	"oraos/internal/plans"
	"oraos/internal/svc"
)

type FolderPlan struct {
	Until        string   `json:"until,omitempty"`
	CheckRestore bool     `json:"checkRestore,omitempty"`
	Revision     string   `json:"revision"`
	Paths        []string `json:"paths"`
	Folder       string   `json:"folder"`
	Enabled      bool     `json:"enabled"`
	Time         string   `json:"time"`
}
type FolderStatus struct {
	BackupRevision string `json:"backupRevision,omitempty"`
	BackupAt       int64  `json:"backupAt,omitempty"`
	BackupFailed   bool   `json:"backupFailed,omitempty"`
	Checked        bool   `json:"checked,omitempty"`
	Day            string `json:"day"`
	Last           string `json:"last"`
	Result         string `json:"result"`
	Error          string `json:"error"`
}
type FolderJobs struct {
	Busy     func() bool
	Files    *Service
	Crypt    *backupcrypt.Service
	Location func(context.Context) *time.Location
	Notify   *notify.Service
	Context  context.Context
	running  atomic.Bool
}

const folderKey = "backup.folders"
const folderStatusKey = "backup.folders.last"

func (j *FolderJobs) Running() bool { return j.running.Load() }
func (j *FolderJobs) get(ctx context.Context, key string, value any) error {
	raw, ok, err := j.Files.Store.Setting(ctx, key)
	if err != nil || !ok {
		return err
	}
	return json.Unmarshal([]byte(raw), value)
}
func (j *FolderJobs) put(ctx context.Context, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return j.Files.Store.SetSetting(ctx, key, string(raw))
}
func (j *FolderJobs) View(ctx context.Context) (FolderPlan, FolderStatus, error) {
	return j.view(ctx, false)
}

func (j *FolderJobs) view(ctx context.Context, scheduled bool) (FolderPlan, FolderStatus, error) {
	plan := FolderPlan{Revision: svc.InitialPlanRevision, Time: "02:30", Paths: []string{}}
	var status FolderStatus
	if err := j.get(ctx, folderKey, &plan); err != nil || scheduled && !plan.Enabled {
		return plan, status, err
	}
	err := j.get(ctx, folderStatusKey, &status)
	return plan, status, err
}
func folderBusy() error { return svc.Conflict("folder_busy", "Es läuft schon ein Ordnerauftrag.") }
func (j *FolderJobs) Save(ctx context.Context, a plans.Actor, p FolderPlan) error {
	if !j.running.CompareAndSwap(false, true) {
		return folderBusy()
	}
	defer j.running.Store(false)
	if _, err := time.Parse("15:04", p.Time); err != nil || len(p.Time) != 5 || !validWindow(p.Time, p.Until) || len(p.Paths) > 32 || p.Enabled && (len(p.Paths) == 0 || p.Folder == "") {
		return svc.Bad("folder_plan", "Bitte Quelle, Ziel und Uhrzeit prüfen.")
	}
	old := FolderPlan{Revision: svc.InitialPlanRevision}
	if err := j.get(ctx, folderKey, &old); err != nil {
		return err
	}
	revision, err := svc.NextPlanRevision(p.Revision, old.Revision)
	if err != nil {
		return err
	}
	p.Revision = revision
	if p.Paths == nil {
		p.Paths = []string{}
	}
	if p.Enabled {
		if !backupdest.External(p.Folder) {
			dst, err := j.Files.HostDir(ctx, p.Folder)
			if err != nil {
				return err
			}
			for _, src := range p.Paths {
				from, err := j.Files.HostDir(ctx, src)
				if err != nil {
					return err
				}
				if within(dst, from) {
					return svc.Bad("overlap", "Das Ziel darf nicht im Quellordner liegen.")
				}
			}
		} else {
			if _, err := backupdest.Check(p.Folder, false); err != nil {
				return err
			}
			for _, src := range p.Paths {
				if _, err := j.Files.HostDir(ctx, src); err != nil {
					return err
				}
			}
		}
	}
	err = j.put(ctx, folderKey, p)
	j.Files.audit(ctx, a, "files.schedule", err, map[string]any{"enabled": p.Enabled, "folder": p.Folder, "paths": p.Paths})
	return err
}

type FolderAction struct {
	Folder      string `json:"folder"`
	Name        string `json:"name"`
	Destination string `json:"destination"`
}

func (j *FolderJobs) Start(ctx context.Context, a plans.Actor, restore *FolderAction, scheduled bool) error {
	if !j.running.CompareAndSwap(false, true) {
		return folderBusy()
	}
	started := false
	defer func() {
		if !started {
			j.running.Store(false)
		}
	}()
	plan, status, err := j.view(ctx, scheduled)
	if err != nil || scheduled && !plan.Enabled {
		return err
	}
	now := time.Now().In(j.Location(ctx))
	day := now.Format("2006-01-02")
	if scheduled {
		start, allowed := startWindow(now, plan.Time, plan.Until)
		day = start.Format("2006-01-02")
		if !allowed || day <= status.Day || (j.Busy != nil && j.Busy()) {
			return nil
		}
		status.Day = day
	}
	if restore == nil && (len(plan.Paths) == 0 || plan.Folder == "") {
		return svc.Bad("folder_plan", "Bitte zuerst Quelle und Ziel speichern.")
	}
	status.Last = now.Format(time.RFC3339)
	status.Result = ""
	if restore == nil {
		status.Checked = false
	}
	status.Error = "Auftrag unterbrochen"
	if err = j.put(ctx, folderStatusKey, status); err != nil {
		return err
	}
	started = true
	go func() {
		defer j.running.Store(false)
		ctx := j.Context
		action := "files.backup"
		var e error
		if restore == nil {
			status.Result, e = j.writeArchive(ctx, plan)
			if e == nil && plan.CheckRestore {
				_, e = j.restoreInto(ctx, plan.Folder, status.Result, "", true)
				status.Checked = e == nil
			}
		} else {
			action = "files.recover"
			status.Result, e = j.restore(ctx, restore.Folder, restore.Name, restore.Destination)
		}
		ctx = context.WithoutCancel(ctx)
		status.Error = ""
		if e != nil {
			status.Error = "Ordnerauftrag fehlgeschlagen. Prüfe Quelle, Ziel, freien Platz und Sicherungsschlüssel."
			var se *svc.Error
			if errors.As(e, &se) && se.Message != "" {
				status.Error = se.Message
			}
			if restore == nil && plan.CheckRestore && status.Result != "" {
				status.Error = "Archiv erstellt. Die Testwiederherstellung ist fehlgeschlagen. Prüfe das Archiv und den freien Platz auf der Systemplatte."
			}
			j.Files.log().Error("Ordnerauftrag", "err", e)
			if j.Notify != nil {
				j.Notify.Notify(ctx, notify.Warning, "Ordnersicherung", status.Error, "backup")
			}
		} else if restore == nil && j.Notify != nil && j.Context.Err() == nil && status.Result != "" {
			j.Notify.Notify(ctx, notify.Info, "Ordnersicherung fertig", "Das Ordnerarchiv wurde erstellt.", "backup")
		}
		if restore == nil {
			status.BackupRevision = plan.Revision
			status.BackupAt = now.Unix()
			status.BackupFailed = e != nil
		} else if e == nil {
			j.Files.Store.RecordBackup(ctx, "folder", restore.Folder, true)
		}
		j.Files.audit(ctx, a, action, e, map[string]any{"result": status.Result})
		if err := j.put(ctx, folderStatusKey, status); err != nil {
			j.Files.log().Error("Ordnerstatus", "err", err)
		}
	}()
	return nil
}
func (j *FolderJobs) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := j.Start(ctx, plans.Actor{UserName: "system", IP: "-", Admin: true}, nil, true)
			if err != nil && !j.Running() {
				j.Files.log().Error("Ordnerzeitplan", "err", err)
			}
		}
	}
}
