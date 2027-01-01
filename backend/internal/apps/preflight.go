package apps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"oraos/internal/plans"
	"oraos/internal/store"
	"oraos/internal/svc"
)

type PreflightResult struct {
	PermissionFolders []PermissionFolder `json:"permissionFolders,omitempty"`
	FreeBytes         *uint64            `json:"freeBytes,omitempty"`
	Warnings          []Localized        `json:"warnings"`
}

// Preflight verwendet denselben Plan wie Install. Ports werden erst beim
// Installieren reserviert und Ordner erst dann angelegt.
func (s *Service) Preflight(ctx context.Context, a plans.Actor, in InstallInput) (PreflightResult, error) {
	m, ov, app, err := s.catalogPlan(ctx, a, in)
	if err != nil {
		return PreflightResult{}, userErr(err)
	}
	result, dir, err := s.checkSpace(ctx, app)
	if err != nil {
		return result, err
	}
	if ov.Emulate {
		result.Warnings = append(result.Warnings, Localized{De: "Einzelne Dienste benötigen Emulation und können mehr CPU und RAM verbrauchen.", En: "Some services require emulation and may use more CPU and RAM."})
	}
	var paths []string
	writable := map[string]bool{}
	if s.PermissionRoots != nil {
		mounts, _ := catalogVolumes(m.Compose)
		for _, v := range mounts {
			if !v.readOnly {
				writable[v.name] = true
			}
		}
		for _, f := range ov.Folders {
			if !f.ReadOnly {
				paths = append(paths, f.Folder)
			}
		}
	}
	for _, v := range m.Volumes {
		if ov.DisabledFolders[FolderKey(v.Name)] {
			continue
		}
		target := filepath.Join(dir, v.Name)
		if sel := app.Settings[FolderKey(v.Name)]; sel != "" {
			target, err = s.pickFolder(ctx, app.ID, app.Pool, sel, false)
			if err != nil {
				return result, userErr(err)
			}
			if !v.Certificate && writable[v.Name] && (!filepath.IsAbs(sel) || sel == target) {
				paths = append(paths, target)
			}
		} else if dir == "" {
			continue
		}
		if _, err := writableParent(target); err != nil {
			return result, svc.Conflict("app_folder", fmt.Sprintf("Ordner „%s“ lässt sich nicht vorbereiten. Bitte Pfad und Schreibrechte prüfen.", v.Name))
		}
	}
	result.PermissionFolders = s.permissionOptions(ctx, app.ID, paths)
	return result, nil
}

// Der Probe-Ordner enthält nur die temporäre Compose-Konfiguration. Der
// tatsächliche Projektordner und das Dataset bleiben unangetastet.
func (s *Service) PreflightCustom(ctx context.Context, a plans.Actor, in CustomInput) (PreflightResult, error) {
	app, env, err := s.customPlan(ctx, a, in)
	if err != nil {
		return PreflightResult{}, err
	}
	var empty PreflightResult
	if _, e := s.Store.AppByID(ctx, app.ID); e == nil {
		return empty, svc.Conflict("name_taken", "Es gibt schon eine App mit diesem Namen.")
	} else if !errors.Is(e, store.ErrNotFound) {
		return empty, e
	}
	result, _, err := s.checkSpace(ctx, app)
	if err != nil {
		return result, err
	}
	tmp, err := os.MkdirTemp("", "oraos-check-")
	if err != nil {
		return result, userErr(err)
	}
	defer os.RemoveAll(tmp)
	probe := &Service{Store: s.Store, Run: s.Run, Storage: s.Storage, Log: s.Log, Dir: filepath.Join(tmp, "apps"), SystemDir: s.SystemDir, LegacySystemDir: s.LegacySystemDir, HostPath: s.HostPath, Timezone: s.Timezone, Hostname: s.Hostname, Addresses: s.Addresses, ShareIDs: s.ShareIDs, Reserved: s.reservedPorts(), Listening: s.Listening, FolderRoots: s.FolderRoots, DeviceExists: s.DeviceExists, Registry: s.Registry, Cat: s.Cat}
	if err := os.Mkdir(probe.Dir, 0700); err != nil {
		return result, userErr(err)
	}
	if _, err = probe.renderCustom(ctx, a, app, []byte(in.Compose), env, filepath.Join(tmp, "data")); err != nil {
		return result, userErr(err)
	}
	result.Warnings = append(result.Warnings, probe.customFolderHints(ctx, app.ID)...)
	images, cfg, err := probe.projectImages(ctx, app.ID)
	if err == nil && s.PermissionRoots != nil {
		result.PermissionFolders = s.permissionOptions(ctx, app.ID, s.permissionBinds(ctx, cfg).writable)
	}
	if err == nil {
		err = s.checkPlatforms(ctx, images, true)
	}
	return result, userErr(err)
}

func (s *Service) checkSpace(ctx context.Context, app store.App) (PreflightResult, string, error) {
	result := PreflightResult{Warnings: []Localized{}}
	dir, _, err := s.existingDataDir(ctx, app)
	if err != nil {
		return result, "", userErr(err)
	}
	base := dir
	if base == "" {
		pool, err := s.Storage.Dataset(ctx, app.Pool)
		if err != nil {
			return result, "", err
		}
		if !filepath.IsAbs(pool.Mountpoint) {
			return result, "", svc.Conflict("pool_offline", "Der gewählte Speicher ist nicht verfügbar.")
		}
		base = s.hostPath(pool.Mountpoint)
	}
	parent, err := writableParent(base)
	if err != nil {
		return result, "", svc.Conflict("app_access", "Kein Schreibzugriff auf den Datenordner. Bitte Speicher und Ordnerrechte prüfen.")
	}
	var st syscall.Statfs_t
	if err = syscall.Statfs(parent, &st); err != nil {
		result.Warnings = append(result.Warnings, Localized{De: "Freier Speicher ist nicht messbar.", En: "Free space could not be measured."})
	} else {
		free := st.Bavail * uint64(st.Bsize)
		result.FreeBytes = &free
		if free == 0 {
			return result, "", svc.Conflict("no_space", "Auf dem gewählten Speicher ist kein Platz mehr.")
		}
		if free < 2<<30 {
			result.Warnings = append(result.Warnings, Localized{De: "Weniger als 2 GiB frei. Die Installation kann mehr Platz benötigen.", En: "Less than 2 GiB free. Installation may require more space."})
		}
	}
	return result, dir, nil
}

// Prüft das nächste vorhandene Verzeichnis ohne Testdateien zu hinterlassen.
func writableParent(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", os.ErrInvalid
	}
	for {
		st, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) && p != "/" {
			p = filepath.Dir(p)
			continue
		}
		if err != nil {
			return "", err
		}
		if !st.IsDir() {
			return "", syscall.ENOTDIR
		}
		return p, syscall.Access(p, 3)
	}
}
