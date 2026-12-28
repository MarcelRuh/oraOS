package files

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"oraos/internal/svc"
)

type CatalogGroup struct {
	Name  string `json:"name"`
	Other string `json:"other,omitempty"`
	Count int64  `json:"count"`
	Bytes int64  `json:"bytes"`
}

// Limit both the number of groups and the examples returned per group.
// A duplicate group never includes backup copies of a source file.
func catalogAnalysis(ctx context.Context, tx *sql.Tx, key, kind, q, after string) ([]CatalogGroup, error) {
	args := []any{key}
	var query string
	switch kind {
	case "space":
		query = `SELECT substr(path,1,instr(path,'/')) AS folder,'',count(*),sum(bytes) FROM inventory_files WHERE plan=? AND target='' AND instr(path,'/')>0 GROUP BY folder ORDER BY sum(bytes) DESC,folder LIMIT 30`
	case "largest":
		query = `SELECT path,'',1,bytes FROM inventory_files WHERE plan=? AND target='' ORDER BY bytes DESC,path LIMIT 30`
	case "duplicates":
		query = `SELECT min(path),max(path),count(*),bytes FROM inventory_files WHERE plan=? AND target='' AND digest<>'' GROUP BY digest,bytes HAVING count(*)>1 ORDER BY bytes*(count(*)-1) DESC,min(path) LIMIT 30`
	case "duplicateFiles":
		// Filter only after grouping. A second copy can be outside the
		// searched folder or have an entirely different filename.
		query = `WITH same AS (
 SELECT digest,bytes,min(path) lo,max(path) hi,count(*) n
 FROM inventory_files WHERE plan=? AND target='' AND digest<>''
 GROUP BY digest,bytes HAVING count(*)>1
)
 SELECT f.path,CASE WHEN f.path=s.lo THEN s.hi ELSE s.lo END,s.n,f.bytes
 FROM inventory_files f JOIN same s USING(digest,bytes)
 WHERE f.plan=? AND f.target='' AND f.path>? AND instr(f.folded,?)>0
 ORDER BY f.path LIMIT 101`
		args = append(args, key, after, strings.ToLower(strings.TrimSpace(q)))
	default:
		return nil, svc.Bad("analysis", "Unbekannte Kataloganalyse.")
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var groups []CatalogGroup
	for rows.Next() {
		var g CatalogGroup
		if err := rows.Scan(&g.Name, &g.Other, &g.Count, &g.Bytes); err != nil {
			return nil, err
		}
		groups = append(groups, g)
	}
	return groups, rows.Err()
}

type LossSummary struct {
	Total   int   `json:"total"`
	Risk    int   `json:"risk"`
	Below   int   `json:"below"`
	Bytes   int64 `json:"bytes"`
	Unknown bool  `json:"unknown"`
}

func overlapMedia(a, b string) bool {
	for _, id := range strings.Split(a, ",") {
		if slices.Contains(strings.Split(b, ","), id) {
			return true
		}
	}
	return false
}

// A failure refers to the whole selected volume. Discard overlapping
// media, including aliases and partitions. Unknown IDs can never prove
// survival. Use a single read snapshot for the totals and the page.
func simulateLoss(ctx context.Context, tx *sql.Tx, out ProtectionPage, configs []syncSettings, sel syncSettings, key, source, failed, after, q string, riskOnly bool) (ProtectionPage, error) {
	both := strings.HasPrefix(failed, "source+")
	if both {
		failed = strings.TrimPrefix(failed, "source+")
		if failed == "" || failed == "source" {
			return out, syncStale()
		}
	}
	lost := source
	if failed != "source" {
		if !slices.Contains(sel.Plan.Targets, failed) {
			return out, syncStale()
		}
		if err := tx.QueryRowContext(ctx, "SELECT devices FROM inventory_media WHERE plan=? AND target=?", key, failed).Scan(&lost); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				lost = ""
			} else {
				return out, err
			}
		}
	}
	summary := &LossSummary{Unknown: lost == "" || source == ""}
	out.Loss = summary
	type medium struct{ target, ids string }
	var media []medium
	var args []any
	var query strings.Builder
	query.WriteString("SELECT s.path,s.bytes")
	for _, c := range configs {
		if !c.Plan.Catalog || c.Plan.Held || len(c.Keys) < 2 || sel.Keys[0] != c.Keys[0] || sel.Plan.Source != c.Plan.Source {
			continue
		}
		if c.Unverified || c.Interrupted || c.Plan.Replaces != "" {
			out.Unverified = true
			continue
		}
		for _, to := range c.Plan.Targets {
			if to == failed {
				continue
			}
			var ids string
			ck := inventoryKey(c)
			err := tx.QueryRowContext(ctx, "SELECT devices FROM inventory_media WHERE plan=? AND target=?", ck, to).Scan(&ids)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return out, err
			}
			if ids == "" || lost == "" {
				summary.Unknown = true
				continue
			}
			if overlapMedia(ids, lost) || both && (source == "" || overlapMedia(ids, source)) {
				continue
			}
			media = append(media, medium{to, ids})
			args = append(args, ck, to)
			query.WriteString(",EXISTS(SELECT 1 FROM inventory_files b WHERE b.plan=? AND b.target=? AND b.path=s.path AND b.bytes=s.bytes AND b.digest=s.digest)")
		}
	}
	query.WriteString(" FROM inventory_files s WHERE s.plan=? AND s.target='' AND instr(s.folded,?)>0 ORDER BY s.path")
	rows, err := tx.QueryContext(ctx, query.String(), append(args, key, strings.ToLower(strings.TrimSpace(q)))...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var name string
	var size int64
	matches := make([]bool, len(media))
	scan := []any{&name, &size}
	for i := range matches {
		scan = append(scan, &matches[i])
	}
	for rows.Next() {
		if err := rows.Scan(scan...); err != nil {
			return out, err
		}
		f := FileProtection{Path: name, Bytes: size, Targets: []string{}, Required: sel.Plan.copiesFor(name)}
		if !both && source != "" && lost != "" && !overlapMedia(source, lost) {
			f.add("source", lost, source)
		}
		for i, m := range media {
			if matches[i] {
				f.add(m.target, lost, m.ids)
			}
		}
		summary.Total++
		if f.Independent >= f.Required {
			continue
		}
		summary.Below++
		if f.Independent == 0 {
			summary.Risk++
			summary.Bytes += size
		}
		if name <= after || (riskOnly && f.Independent > 0) {
			continue
		}
		if len(out.Rows) == 100 {
			out.More = true
			continue
		}
		out.Rows = append(out.Rows, f)
	}
	return out, rows.Err()
}
