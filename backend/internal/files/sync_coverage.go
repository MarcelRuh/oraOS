package files

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"oraos/internal/svc"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Only count disjoint sets of identifiable physical drives. An MD array is
// one copy. Never infer independence from mount names or filesystem UUIDs.
func mediaIDs(devices []uint64) string {
	var ids []string
	for _, dev := range devices {
		count := len(ids)
		for p := range backingDisks(dev) {
			if !filepath.IsAbs(p) {
				continue
			}
			children, err := os.ReadDir(filepath.Join(p, "slaves"))
			if err != nil {
				return ""
			}
			if len(children) > 0 {
				continue
			}
			if strings.Contains(p, "/virtual/") {
				return ""
			}
			id := ""
			for _, rel := range []string{"wwid", "device/wwid", "device/cid", "device/serial", "serial"} {
				b, e := os.ReadFile(filepath.Join(p, rel))
				if e == nil && len(strings.TrimSpace(string(b))) >= 6 {
					id = strings.TrimSpace(string(b))
					break
				}
			}
			if id == "" {
				id = deviceAlias(filepath.Base(p))
			}
			if id == "" {
				return ""
			}
			ids = append(ids, fmt.Sprintf("%x", sha256.Sum256([]byte(id))))
		}
		if len(ids) == count {
			return ""
		}
	}
	slices.Sort(ids)
	return strings.Join(slices.Compact(ids), ",")
}

type FileProtection struct {
	Required    int      `json:"required"`
	Path        string   `json:"path"`
	Bytes       int64    `json:"bytes"`
	Copies      int      `json:"copies"`
	Independent int      `json:"independent"`
	Unknown     bool     `json:"unknown,omitempty"`
	Missing     []string `json:"missing,omitempty"`
	Targets     []string `json:"targets"`
	seen        map[string]bool
}

func (p *FileProtection) add(target, source, devices string) {
	p.Copies++
	p.Targets = append(p.Targets, target)
	if source == "" || devices == "" {
		p.Unknown = true
		return
	}
	if p.seen == nil {
		p.seen = map[string]bool{}
		for _, id := range strings.Split(source, ",") {
			p.seen[id] = true
		}
	}
	for _, id := range strings.Split(devices, ",") {
		if p.seen[id] {
			return
		}
	}
	for _, id := range strings.Split(devices, ",") {
		p.seen[id] = true
	}
	p.Independent++
}

type ProtectionPage struct {
	Analysis   []CatalogGroup   `json:"analysis,omitempty"`
	Loss       *LossSummary     `json:"loss,omitempty"`
	Source     string           `json:"source"`
	Stamp      int64            `json:"stamp"`
	Rows       []FileProtection `json:"rows"`
	More       bool             `json:"more"`
	Unverified bool             `json:"unverified,omitempty"`
}

// Read a bounded page from the latest source scan and compare hashes across
// all active plans for that pinned source (including rotating offline disks).
func (j *SyncJobs) Protection(ctx context.Context, revision, q, after string) (ProtectionPage, error) {
	return j.Coverage(ctx, revision, q, after, "", "", false)
}

func (j *SyncJobs) Coverage(ctx context.Context, revision, q, after, failed, analysis string, riskOnly bool) (ProtectionPage, error) {
	out := ProtectionPage{Rows: []FileProtection{}}
	if len(q) > 512 || len(after) > 4096 {
		return out, svc.Bad("search", "Suchbegriff ist zu lang.")
	}
	j.mu.Lock()
	if err := j.load(ctx); err != nil {
		j.mu.Unlock()
		return out, err
	}
	configs := append([]syncSettings{j.cfg}, j.others...)
	j.mu.Unlock()
	var selected syncSettings
	for _, c := range configs {
		if c.Plan.Revision == revision && c.Plan.Catalog && !c.Plan.Held {
			selected = c
			break
		}
	}
	if len(selected.Keys) < 2 {
		return out, syncStale()
	}
	out.Source = selected.Plan.Source
	db, err := j.Folders.Files.Store.SyncHistory(ctx)
	if err != nil {
		return out, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	key := inventoryKey(selected)
	var source string
	err = tx.QueryRowContext(ctx, "SELECT stamp,devices FROM inventories JOIN inventory_media USING(plan,target) WHERE plan=? AND target=''", key).Scan(&out.Stamp, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if analysis != "" {
		out.Analysis, err = catalogAnalysis(ctx, tx, key, analysis, q, after)
		if len(out.Analysis) > 100 {
			out.More = true
			out.Analysis = out.Analysis[:100]
		}
		return out, err
	}
	if failed != "" {
		return simulateLoss(ctx, tx, out, configs, selected, key, source, failed, after, q, riskOnly)
	}
	rows, err := tx.QueryContext(ctx, "SELECT path,bytes FROM inventory_files WHERE plan=? AND target='' AND path>? AND instr(folded,?)>0 ORDER BY path LIMIT 101", key, after, strings.ToLower(strings.TrimSpace(q)))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	idx := map[string]int{}
	for rows.Next() {
		if len(out.Rows) == 100 {
			out.More = true
			break
		}
		f := FileProtection{Targets: []string{}}
		if err = rows.Scan(&f.Path, &f.Bytes); err != nil {
			return out, err
		}
		f.Required = selected.Plan.copiesFor(f.Path)
		idx[f.Path] = len(out.Rows)
		out.Rows = append(out.Rows, f)
	}
	rows.Close()
	if err = rows.Err(); err != nil || len(out.Rows) == 0 {
		return out, err
	}
	// Use the source page as the outer loop, with indexed lookups on backups.
	args := make([]any, 0, len(out.Rows)+3)
	for _, p := range out.Rows {
		args = append(args, p.Path)
	}
	sqlQ := "SELECT s.path,coalesce(m.devices,'') FROM inventory_files s CROSS JOIN inventory_files b LEFT JOIN inventory_media m ON m.plan=b.plan AND m.target=b.target WHERE s.path IN (" + strings.Repeat("?,", len(out.Rows)-1) + "?) AND s.plan=? AND s.target='' AND b.plan=? AND b.target=? AND b.path=s.path AND b.digest=s.digest AND b.bytes=s.bytes"
	for _, c := range configs {
		if !c.Plan.Catalog || c.Plan.Held || len(c.Keys) < 2 || c.Keys[0] != selected.Keys[0] || c.Plan.Source != selected.Plan.Source {
			continue
		}
		if c.Unverified || c.Interrupted || c.Plan.Replaces != "" {
			out.Unverified = true
			continue
		}
		for _, to := range c.Plan.Targets {
			rows, e := tx.QueryContext(ctx, sqlQ, append(args, key, inventoryKey(c), to)...)
			if e != nil {
				return out, e
			}
			for rows.Next() {
				var name, ids string
				if e = rows.Scan(&name, &ids); e != nil {
					rows.Close()
					return out, e
				}
				out.Rows[idx[name]].add(to, source, ids)
			}
			rows.Close()
			if e = rows.Err(); e != nil {
				return out, e
			}
		}
	}
	// Only recommend the plan's assigned destinations. Spread plans choose
	// the destination from free space during a run.
	if !selected.Plan.Spread && !selected.Interrupted && !selected.Unverified && selected.Plan.Replaces == "" {
		for i := range out.Rows {
			f := &out.Rows[i]
			for _, target := range selected.Plan.Targets[:min(len(selected.Plan.Targets), f.Required-1)] {
				if !slices.Contains(f.Targets, target) {
					f.Missing = append(f.Missing, target)
				}
			}
		}
	}
	return out, nil
}
