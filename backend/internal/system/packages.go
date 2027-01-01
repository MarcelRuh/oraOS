package system

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

// Ausschließlich der feste Dienst spricht mit APT. Die UI bestätigt einen
// Fingerabdruck, nie Paketnamen, Versionen, Quellen oder Befehlsargumente.
const packageUnit = "oraos-packages.service"
const packageFile = "packages.json"

type PackageChange struct {
	Name    string `json:"name"`
	Current string `json:"current"`
	Version string `json:"version"`
	ZFS     bool   `json:"zfs"`
}

type PackageStatus struct {
	State          string          `json:"state"`
	Packages       []PackageChange `json:"packages"`
	CheckedAt      *time.Time      `json:"checkedAt,omitempty"`
	Plan           string          `json:"plan,omitempty"`
	Held           int             `json:"held,omitempty"`
	RebootRequired bool            `json:"rebootRequired"`
	Progress       *PackageStep    `json:"progress,omitempty"`
	Error          string          `json:"error,omitempty"`
}

func (st PackageStatus) running() bool {
	return st.State == UpdateChecking || st.State == UpdateInstalling
}

func (u *Updater) PackagesRunning() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.packages.running()
}

func (u *Updater) PackageStatus() PackageStatus {
	u.mu.Lock()
	st := u.packages
	u.mu.Unlock()
	// /run wird beim Booten geleert. Ein alter Bericht soll nicht für immer
	// zum Neustart auffordern. Debian kann den Hinweis auch selbst setzen.
	if !u.S.Dev {
		if st.running() {
			st.Progress = u.packageStep(st.Progress)
		}
		_, deb := os.Stat("/run/reboot-required")
		_, pkg := os.Stat("/run/oraos-packages-reboot")
		st.RebootRequired = !st.running() && st.State != UpdateFailed && (deb == nil || pkg == nil)
	}
	return st
}

func (u *Updater) readPackages() PackageStatus {
	empty := PackageStatus{State: UpdateIdle, Packages: []PackageChange{}}
	if u.S.Dev {
		empty.State = "disabled"
		return empty
	}
	b, err := os.ReadFile(filepath.Join(u.Dir, packageFile))
	if errors.Is(err, os.ErrNotExist) {
		return empty
	}
	var st PackageStatus
	if err == nil && json.Unmarshal(b, &st) == nil && st.Packages != nil {
		switch st.State {
		case UpdateChecking, UpdateInstalling, UpdateDone, UpdateFailed, "ready":
			return st
		}
	}
	empty.State, empty.Error = UpdateFailed, "interrupted"
	return empty
}

func (u *Updater) savePackages(st PackageStatus) error {
	if err := os.MkdirAll(u.Dir, 0700); err != nil {
		return err
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeProof(filepath.Join(u.Dir, packageFile), b)
}

func (u *Updater) StartPackages(ctx context.Context, a plans.Actor, action, plan string) (PackageStatus, error) {
	if !a.Admin {
		return PackageStatus{}, svc.Forbidden("forbidden", "Das darf nur ein Administrator.")
	}
	if u.S.Dev {
		return PackageStatus{}, svc.Forbidden("dev_mode", "Im Entwicklungsmodus sind Paketupdates deaktiviert.")
	}
	if action != "check" && action != "install" || action == "check" && plan != "" {
		return PackageStatus{}, svc.Bad("invalid_action", "Ungültige Aktion für Paketupdates.")
	}
	if action == "install" && u.Busy != nil {
		if why := u.Busy(ctx); why != "" {
			return PackageStatus{}, svc.Conflict("update_busy", why)
		}
	}

	u.mu.Lock()
	if u.busy() {
		u.mu.Unlock()
		return PackageStatus{}, svc.Conflict("update_busy", "Eine Update-Prüfung oder Installation läuft bereits.")
	}
	st := PackageStatus{State: UpdateChecking, Packages: []PackageChange{}}
	if action == "install" {
		st = u.packages
		if st.State != "ready" || len(st.Packages) == 0 || len(plan) != 64 || plan != st.Plan {
			u.mu.Unlock()
			return PackageStatus{}, svc.Conflict("package_plan", "Bitte die Paketliste erneut prüfen und bestätigen.")
		}
		st.State = UpdateInstalling
	}
	// Vor dem Start reservieren. Ein Neustart von orad erkennt den laufenden
	// Auftrag anhand der Datei wieder, startet ihn aber niemals ein zweites Mal.
	now := time.Now().UTC()
	st.Progress = &PackageStep{Stage: "refresh", StartedAt: now, UpdatedAt: now}
	previous := u.packages
	u.packages = st
	u.mu.Unlock()
	op := "system.packages." + action
	err := svc.Audit(ctx, u.S.Store, u.S.log(), a, op, "requested", map[string]any{"count": len(st.Packages), "plan": plan})
	if err == nil {
		err = u.savePackages(st)
	}
	if err != nil {
		u.mu.Lock()
		u.packages = previous
		u.mu.Unlock()
		return PackageStatus{}, svc.Internal("Der Paketauftrag konnte nicht gespeichert werden.", err)
	}
	c, err := sysexec.SystemctlUnit("start", packageUnit)
	if err == nil {
		_, err = svc.Do(context.WithoutCancel(ctx), u.S.Run, op, c)
	}
	// Auch bei verlorener Antwort den Dienst bis zum Stillstand beobachten.
	select {
	case u.packageWake <- struct{}{}:
	default:
	}
	svc.Publish(u.S.Events, "packages", struct{}{})
	if err != nil {
		return PackageStatus{}, svc.Internal("Der Paketdienst konnte nicht gestartet werden.", err)
	}
	return st, nil
}

// WatchPackages wartet nur bei einem laufenden Auftrag auf systemd. Das
// Paket selbst kann orad neu starten. Ein Abbruch darf dann weder als
// Erfolg erscheinen noch zu einer zweiten Installation führen.
func (u *Updater) WatchPackages(ctx context.Context, n Notifier) {
	if u.S.Dev {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-u.packageWake:
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			if u.pollPackages(ctx, n) {
				break
			}
		}
	}
}

func (u *Updater) pollPackages(ctx context.Context, n Notifier) bool {
	cmd, err := sysexec.SystemctlIsActive(packageUnit)
	if err != nil {
		return false
	}
	res, _ := u.S.Run.Run(ctx, cmd)
	switch strings.TrimSpace(string(res.Stdout)) {
	case "inactive", "failed", "unknown":
	default:
		return false // auch bei einem vorübergehenden D-Bus-Fehler gesperrt lassen
	}
	st := u.readPackages()
	if st.running() {
		st.Progress = u.packageStep(st.Progress)
	}
	// Erst nach dem Ende des Dienstes und vor der Freigabe des nächsten Auftrags.
	_ = os.Remove(filepath.Join(u.Dir, packageProgressFile))
	if st.running() || st.State == UpdateIdle {
		st = PackageStatus{
			State: UpdateFailed, Error: "interrupted", Packages: []PackageChange{},
			Progress: st.Progress,
		}
		if err := u.savePackages(st); err != nil {
			u.S.log().Error("Paketstatus nicht speicherbar", "err", err)
		}
	}
	u.mu.Lock()
	installing := u.packages.State == UpdateInstalling
	u.packages = st
	u.mu.Unlock()
	svc.Publish(u.S.Events, "packages", struct{}{})
	if installing {
		_ = svc.Audit(ctx, u.S.Store, u.S.log(), SystemActor, "system.packages.install", st.State, map[string]string{"error": st.Error})
	}
	if n == nil {
		return true
	}
	if st.State == "ready" && len(st.Packages) > 0 {
		const key = "packages.notified"
		if prev, _, err := u.S.Store.Setting(ctx, key); err == nil && prev != st.Plan {
			zfs := 0
			for _, p := range st.Packages {
				if p.ZFS {
					zfs++
				}
			}
			n.Notify(ctx, "info", "Paketupdates verfügbar", fmt.Sprintf("Unter System → Updates stehen %d Pakete bereit, davon %d für ZFS.", len(st.Packages), zfs), "update")
			_ = u.S.Store.SetSetting(ctx, key, st.Plan)
		}
	} else if installing && st.State == UpdateFailed {
		n.Notify(ctx, "warning", "Paketupdate nicht abgeschlossen", "Prüfe unter System → Updates den Paketstatus vor einem Neustart.", "update")
	}
	return true
}

// Dieselben Termine und Abschaltmöglichkeiten wie für oraOS. Auch bei
// AutoInstall werden Debian-Pakete ausschließlich zur Prüfung vorgemerkt.
func (a *AutoUpdater) checkPackagesDue(ctx context.Context) {
	if a.Disabled != "" || a.U.S.Dev || ctx.Err() != nil {
		return
	}
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	st, err := a.settings(ctx)
	if err != nil || st.Mode == AutoOff {
		return
	}
	slot := PrevSlot(a.now(), st.Day, st.Time, a.loc(ctx)).Unix()
	if slot < st.Since {
		return
	}
	// Nach einem fehlgeschlagenen Eingriff erst manuell prüfen lassen.
	switch a.U.PackageStatus().Error {
	case "install", "module", "interrupted":
		return
	}
	const key = "packages.slot"
	raw, _, err := a.U.S.Store.Setting(ctx, key)
	last, _ := strconv.ParseInt(raw, 10, 64)
	if err != nil || last >= slot {
		return
	}
	if _, err = a.U.StartPackages(ctx, SystemActor, "check", ""); err == nil {
		_ = a.U.S.Store.SetSetting(ctx, key, strconv.FormatInt(slot, 10))
	}
}
