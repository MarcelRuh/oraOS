package files

import (
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"oraos/internal/svc"
)

func (x *syncRun) fromCatalog(c syncSettings, at int64, s *selection) error {
	m, err := x.historical(c, at)
	if err != nil {
		return err
	}
	if m != nil {
		fmt.Fprintln(s.sum, m.digest)
		return x.selectCopies(s, m.stamp, true, func(visit func(inventoryFile) error) error { return m.readRows(x.ctx, visit, s) })
	}
	// Pre-upgrade installations only have a live source catalogue.
	db, err := x.jobs.Folders.Files.Store.SyncHistory(x.ctx)
	if err != nil {
		return err
	}
	var stamp int64
	if db.QueryRowContext(x.ctx, "SELECT stamp FROM inventories WHERE plan=? AND target=''", inventoryKey(c)).Scan(&stamp) != nil {
		return syncStale()
	}
	return x.selectCopies(s, stamp, true, func(visit func(inventoryFile) error) error { return x.catalogFiles(c, "", visit) })
}

func (x *syncRun) fromPortable(digest string, s *selection) error {
	for _, r := range x.roots[2:] {
		if err := x.check(); err != nil {
			return err
		}
		bin, err := r.bin(false)
		if err != nil {
			continue
		}
		m, err := readManifest(x.ctx, bin, catalogName, digest)
		bin.Close()
		if err != nil {
			continue
		}
		s.PortableHash = digest
		err = x.selectCopies(s, 0, false, func(visit func(inventoryFile) error) error { return m.readRows(x.ctx, visit, s) })
		s.Stamp = m.stamp
		return err
	}
	return svc.Conflict("sync_catalog_hash", "Kein Plattenkatalog stimmt mit der Prüfsumme überein. Bericht und angeschlossene Sicherungsplatten prüfen.")
}

// A missing, unreadable or damaged copy never substitutes for the expected
// hash. Try every other pinned root before listing the file as missing.
func (x *syncRun) selectCopies(s *selection, stamp int64, versions bool, each func(func(inventoryFile) error) error) error {
	s.run = x
	s.Verified = true
	s.Stamp = stamp
	missing := s.missing
	err := each(func(f inventoryFile) error {
		if err := x.check(); err != nil {
			return err
		}
		x.weight += int64(len(f.name)) + 320
		if x.weight > x.budget {
			return svc.Conflict("sync_memory", "Zu wenig Arbeitsspeicher für diese Rettung. Bitte laufende Apps prüfen.")
		}
		x.current(f.name)
		if ok, err := x.existing(s, f); ok || err != nil {
			return err
		}
		for i, r := range x.roots[2:] {
			e, err := x.readOne(r, f.name, false)
			if err == nil && e.hash == f.digest && e.size == f.size {
				return s.add(f.name, i+2, e)
			}
			if err == nil {
				s.damaged[f.name] = true
			}
			if x.ctx.Err() != nil {
				return x.ctx.Err()
			}
		}
		missing[f.name] = f
		return nil
	})
	if err != nil {
		return err
	}
	if versions && len(missing) > 0 {
		if err = x.retained(s, missing); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(missing)) {
		fmt.Fprintf(s.sum, "missing %q %s\n", name, missing[name].digest)
		s.rows = append(s.rows, RescueRow{Path: name, Kind: "missing", DamagedCopy: s.damaged[name]})
	}
	for _, name := range slices.Sorted(maps.Keys(s.damaged)) {
		if _, absent := missing[name]; !absent {
			s.rows = append(s.rows, RescueRow{Path: name, Kind: "damaged"})
		}
	}
	s.Missing = len(missing)
	return nil
}

// Previous versions and mirror deletions still within retention may be
// donors. Neither the local record nor the original backup is consumed.
func (x *syncRun) retained(s *selection, missing map[string]inventoryFile) error {
	db, err := x.jobs.Folders.Files.Store.SyncHistory(x.ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	rows, err := db.QueryContext(x.ctx, "SELECT record FROM trash WHERE expires>? ORDER BY id DESC", now.UTC().Format(time.RFC3339))
	if err != nil {
		return err
	}
	defer rows.Close()
	original := len(x.roots)
	bins := map[int]int{}
	for len(missing) > 0 && rows.Next() {
		if err = x.check(); err != nil {
			return err
		}
		var data string
		if err = rows.Scan(&data); err != nil {
			return err
		}
		var v recycled
		if json.Unmarshal([]byte(data), &v) != nil || v.ID == "" || strings.ContainsAny(v.ID, "/\x00") || v.Action != "version" && v.Action != "trash" {
			continue
		}
		f, ok := missing[v.Path]
		if !ok || v.Size != f.size {
			continue
		}
		for i := 2; i < original; i++ {
			r := x.roots[i]
			if r.key != v.Root {
				continue
			}
			idx, ok := bins[i]
			if !ok {
				bin, err := r.bin(false)
				if err != nil {
					continue
				}
				idx = len(x.roots)
				bins[i] = idx
				x.roots = append(x.roots, &syncRoot{dir: bin, host: path.Join(r.host, TrashDir), key: r.key, network: r.network, external: r.external})
			}
			e, err := x.readOne(x.roots[idx], "sync-"+v.ID, false)
			if err != nil || e.ino != v.Inode || e.size != f.size || e.hash != f.digest {
				continue
			}
			if err = s.add(f.name, idx, e); err != nil {
				return err
			}
			delete(missing, f.name)
			break
		}
	}
	return rows.Err()
}

// Uncatalogued disks: deduplicate by content and reserve every original
// path before allocating names for alternate copies.
func (x *syncRun) fromDisks(strategy string, s *selection) error {
	trees := make([]syncTree, len(x.roots))
	taken := map[string]bool{}
	for i := 2; i < len(x.roots); i++ {
		t, err := x.scan(i)
		if err != nil {
			return err
		}
		trees[i] = t
		for n, e := range t {
			if e.kind != "file" && e.kind != "dir" {
				return svc.Conflict("rescue_special", "Nicht unterstützter Eintrag auf der Sicherungsplatte. Bitte Platte einzeln prüfen.")
			}
			taken[n] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(taken)) {
		if err := x.check(); err != nil {
			return err
		}
		row := RescueRow{Path: name, Kind: "conflict"}
		dir := false
		var sources []int
		for i, t := range trees {
			e := t[name]
			if e.kind == "dir" {
				dir = true
				continue
			}
			if e.kind != "file" || slices.ContainsFunc(sources, func(j int) bool { return trees[j][name].hash == e.hash }) {
				continue
			}
			row.Variants = append(row.Variants, RescueVariant{x.roots[i].mount, e.size, e.hash, e.mtime.Sec})
			sources = append(sources, i)
		}
		if len(sources) == 0 {
			continue
		}
		if dir {
			return svc.Conflict("rescue_kind", "Eine Datei ist auf einer anderen Platte ein Ordner. Diese Platten bitte getrennt retten.")
		}
		if len(sources) > 1 {
			s.Conflicts++
			s.rows = append(s.rows, row)
			b, _ := json.Marshal(row)
			s.sum.Write(b)
		}
		for n, idx := range sources {
			out := name
			if n > 0 {
				if strategy == "first" {
					break
				}
				for k := n; ; k++ {
					base := fmt.Sprintf("%s.oraos-%d", path.Base(name), k)
					if len(base) > 255 {
						base = fmt.Sprintf("oraos-%s-%d", trees[idx][name].hash[:12], k)
					}
					out = path.Join(path.Dir(name), base)
					if !taken[out] {
						break
					}
				}
				taken[out] = true
			}
			if err := s.add(out, idx, trees[idx][name]); err != nil {
				return err
			}
		}
	}
	return nil
}

// Directory records never enter the file counts, digest checks or reports.
func (s *selection) remember(name string, p *filePermissions) error {
	if s.rights == nil {
		s.rights = map[string]*filePermissions{}
	}
	if s.rights[name] != nil {
		return syncStale()
	}
	x := s.run
	x.weight += int64(len(name)+len(p.ACL)+len(p.DefaultACL)) + 192
	if p.Directory {
		if parent := path.Dir(name); parent != "." && (s.rights[parent] == nil || !s.rights[parent].Directory) {
			return syncStale()
		}
		x.weight += 320
	}
	if x.weight > x.budget {
		return svc.Conflict("sync_memory", "Zu wenig Arbeitsspeicher für diese Rettung. Bitte laufende Apps prüfen.")
	}
	s.rights[name] = p
	return nil
}
