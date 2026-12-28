package files

import (
	"context"
	"crypto/rand"
	"path"
	"slices"
	"strings"
	"time"

	"oraos/internal/svc"
)

// The first plan remains readable as the original single-plan format.
// Only one writer is allowed, including for automatic and restored runs.
type syncLibrary struct {
	syncSettings
	Others []syncSettings
}

func (j *SyncJobs) store(ctx context.Context, c syncSettings) error {
	return j.Folders.put(ctx, syncKey, syncLibrary{c, j.others})
}
func scopedKey(k, id string) string {
	if id == "" {
		return k
	}
	return k + "." + id
}
func overlapsPlan(a, b SyncPlan) bool {
	if a.Source == "" || b.Source == "" {
		return false
	}
	for _, pair := range [][2]SyncPlan{{a, b}, {b, a}} {
		if dir := pair[0].ReportFolder; dir != "" {
			for _, root := range append([]string{pair[1].Source}, pair[1].Targets...) {
				if within(dir, root) || within(root, dir) {
					return true
				}
			}
		}
	}
	for i, x := range append([]string{a.Source}, a.Targets...) {
		for k, y := range append([]string{b.Source}, b.Targets...) {
			if i == 0 && k == 0 && a.Mode != "both" && b.Mode != "both" {
				continue
			}
			if x == y || within(x, y) || within(y, x) {
				return true
			}
		}
	}
	return false
}
func (j *SyncJobs) change(ctx context.Context, action, token string) error {
	others := slices.Clone(j.others)
	var next syncSettings
	switch action {
	case "new":
		if len(others) >= 15 || j.cfg.Plan.Source == "" {
			return svc.Bad("sync_count", "Aktuellen Plan zuerst speichern. Höchstens 16 Pläne sind möglich.")
		}
		for _, other := range others {
			if other.Plan.Source == "" {
				return svc.Bad("sync_count", "Bitte zuerst den leeren Plan speichern oder entfernen.")
			}
		}
		others = append(others, j.cfg)
		next = syncSettings{ID: rand.Text(), Plan: SyncPlan{Revision: rand.Text(), Mode: "copy", Targets: []string{}, Time: "03:00", TrashDays: 30}, Last: SyncStatus{Phase: "idle", Items: []SyncItem{}}}
	case "select":
		i := slices.IndexFunc(others, func(o syncSettings) bool { return o.Plan.Revision == token })
		if i < 0 {
			return syncStale()
		}
		next, others[i] = others[i], j.cfg
	case "remove":
		if len(others) == 0 {
			return syncStale()
		}
		next = others[0]
		others = others[1:]
	default:
		return syncStale()
	}
	if err := j.Folders.put(ctx, syncKey, syncLibrary{next, others}); err != nil {
		return err
	}
	if action == "remove" {
		if j.cfg.Plan.Catalog {
			j.clearInventory(ctx, j.cfg)
		}
		key := scopedKey(agreedKey, j.cfg.ID)
		db, err := j.Folders.Files.Store.SyncHistory(ctx)
		if err == nil {
			_, err = db.ExecContext(ctx, "DELETE FROM baselines WHERE plan=?", key)
		}
		if err != nil {
			j.Folders.Files.log().Warn("Lokale Vergleichsdaten konnten nicht entfernt werden", "err", err)
		}
		if _, err = j.Folders.Files.Store.DB().ExecContext(ctx, "DELETE FROM settings WHERE key=?", key); err != nil {
			j.Folders.Files.log().Warn("Vergleichsverweis konnte nicht entfernt werden", "err", err)
		}
	}
	j.cfg, j.others, j.status, j.digest = next, others, next.Last, ""
	return nil
}
func (p SyncPlan) scheduled(t time.Time) bool {
	if !p.Daily {
		return false
	}
	switch p.Frequency {
	case "weekly":
		return int(t.Weekday()+6)%7+1 == p.Day
	case "monthly":
		return t.Day() == min(p.Day, time.Date(t.Year(), t.Month()+1, 0, 12, 0, 0, 0, t.Location()).Day())
	default:
		return true
	}
}
func (b syncBatch) guarded(trees []syncTree) bool {
	n := make([]int, len(trees))
	total := 0
	files := make([]int, len(trees))
	for i, t := range trees {
		for _, e := range t {
			if e.kind == "file" {
				files[i]++
			}
		}
	}
	for _, o := range b.ops {
		switch o.action {
		case "copy":
			if trees[o.to][o.name].kind != "file" {
				// A new suffix on an existing filename, e.g. photo.jpg.locked.
				base := strings.TrimSuffix(o.name, path.Ext(o.name))
				if base == o.name || trees[o.to][base].kind != "file" || trees[o.from][base].kind != "" {
					continue
				}
			}
		case "delete":
		default:
			continue
		}
		n[o.to]++
		total++
		if total >= 100 || n[o.to] >= 10 && n[o.to]*5 >= files[o.to] || n[o.to] >= 3 && n[o.to]*2 >= files[o.to] {
			return true
		}
	}
	return false
}
