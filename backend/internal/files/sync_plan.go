package files

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"path"
	"slices"
	"time"

	"golang.org/x/sys/unix"

	"oraos/internal/backupdest"
	"oraos/internal/svc"
)

// SyncPlan uses the same virtual paths as Files, never host paths.
type SyncPlan struct {
	Revision  string   `json:"revision"`
	Source    string   `json:"source"`
	Targets   []string `json:"targets"`
	Mode      string   `json:"mode"`
	Spread    bool     `json:"spread"`
	Daily     bool     `json:"daily"`
	Time      string   `json:"time"`
	OnConnect bool     `json:"onConnect"`
}

func (p SyncPlan) validate() error {
	invalid := svc.Bad("sync_plan", "Bitte Quelle, Ziele, Modus und Uhrzeit prüfen.")
	if _, err := time.Parse("15:04", p.Time); err != nil || len(p.Time) != 5 || len(p.Targets) < 1 || len(p.Targets) > 8 || !validPath(p.Source) || path.Clean(p.Source) != p.Source {
		return invalid
	}
	if p.Mode != "copy" && p.Mode != "mirror" && p.Mode != "both" || p.Spread && (p.Mode != "copy" || len(p.Targets) < 2) || p.Mode == "both" && len(p.Targets) != 1 {
		return invalid
	}
	ext := false
	seen := map[string]bool{p.Source: true}
	for _, to := range p.Targets {
		if seen[to] {
			return invalid
		}
		seen[to] = true
		if backupdest.External(to) {
			ext = true
		} else if !validPath(to) || path.Clean(to) != to {
			return invalid
		}
	}
	if p.OnConnect && !ext {
		return invalid
	}
	return nil
}

type SyncItem struct {
	Action string `json:"action"`
	Path   string `json:"path"`
	From   string `json:"from,omitempty"`
	To     string `json:"to"`
}
type SyncStatus struct {
	Phase       string     `json:"phase"`
	Token       string     `json:"token,omitempty"`
	Message     string     `json:"message,omitempty"`
	Current     string     `json:"current,omitempty"`
	Started     string     `json:"started,omitempty"`
	Finished    string     `json:"finished,omitempty"`
	Done        int        `json:"done"`
	Total       int        `json:"total"`
	Bytes       int64      `json:"bytes"`
	Transferred int64      `json:"transferred"`
	ETA         int64      `json:"eta,omitempty"`
	Copies      int        `json:"copies"`
	Deletes     int        `json:"deletes"`
	Conflicts   int        `json:"conflicts"`
	Items       []SyncItem `json:"items"`
	Truncated   bool       `json:"truncated"`
}

type syncEntry struct {
	fileRef
	kind  string // file, dir, blocked
	hash  string
	ctime unix.Timespec
}
type syncTree map[string]syncEntry

type syncOp struct {
	action, name string
	from, to     int
}
type syncBatch struct {
	ops    []syncOp
	agreed map[string]string
	digest string
}

// No deletion propagation in both directions. Only update an existing
// counterpart if its content is still the last agreed version.
func planSync(p SyncPlan, trees []syncTree, free []int64, prior map[string]string) (syncBatch, error) {
	b := syncBatch{}
	if p.Mode == "both" {
		b.agreed = map[string]string{}
	}
	sum := sha256.New()
	names := map[string]bool{}
	files := false
	for i, t := range trees {
		for n, e := range t {
			names[n] = true
			if i == 0 && e.kind == "file" {
				files = true
			}
		}
	}
	if !files && p.Mode == "mirror" {
		return b, svc.Conflict("sync_empty", "Die Quelle enthält keine normalen Dateien. Zum Schutz der Ziele wird nichts gespiegelt.")
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	slices.Sort(sorted)
	blocked := make([]map[string]bool, len(trees))
	for i := range blocked {
		blocked[i] = map[string]bool{}
	}
	add := func(kind, n string, from, to int) { b.ops = append(b.ops, syncOp{kind, n, from, to}) }
	for _, n := range sorted {
		for i, t := range trees {
			if e, ok := t[n]; ok {
				fmt.Fprintf(sum, "%d:%q:%s:%s\n", i, n, e.kind, e.hash)
			}
		}
		src := trees[0][n]
		dest := 0
		if p.Spread && src.kind == "file" {
			// Keep the existing assignment. Never move or remove extra copies.
			for i := 1; i < len(trees); i++ {
				if _, ok := trees[i][n]; ok {
					if dest != 0 {
						dest = -1
						break
					}
					dest = i
				}
			}
			if dest == 0 {
				for i := 1; i < len(trees); i++ {
					if !blocked[i][path.Dir(n)] && (dest == 0 || free[i] > free[dest]) {
						dest = i
					}
				}
			}
			if dest <= 0 {
				add("conflict", n, 0, 1)
				continue
			}
		}
		for i := 1; i < len(trees); i++ {
			if blocked[i][path.Dir(n)] {
				blocked[i][n] = true
				continue
			}
			if dest > 0 && dest != i {
				continue
			}
			dst := trees[i][n]
			switch {
			case src.kind == "blocked" || dst.kind == "blocked" || src.kind != "" && dst.kind != "" && src.kind != dst.kind:
				add("conflict", n, 0, i)
				blocked[i][n] = true
			case src.kind == "":
				if p.Mode == "mirror" {
					add("delete", n, 0, i)
				}
				if p.Mode == "both" {
					if dst.kind == "dir" {
						add("mkdir", n, i, 0)
					} else {
						add("copy", n, i, 0)
						b.agreed[n] = dst.hash
					}
				}
			case src.kind == "dir":
				if dst.kind == "" {
					add("mkdir", n, 0, i)
				}
			case src.hash == dst.hash:
				if b.agreed != nil {
					b.agreed[n] = src.hash
				}
			case p.Mode == "both" && dst.kind != "" && prior[n] != dst.hash:
				if prior[n] == src.hash {
					add("copy", n, i, 0)
					b.agreed[n] = dst.hash
				} else {
					add("conflict", n, 0, i)
				}
			default:
				add("copy", n, 0, i)
				if b.agreed != nil {
					b.agreed[n] = src.hash
				}
			}
		}
	}
	// Do not attempt to remove ancestors of skipped links or special files.
	if p.Mode == "mirror" {
		type location struct {
			index int
			name  string
		}
		keep := map[location]bool{}
		for _, o := range b.ops {
			if o.action != "conflict" {
				continue
			}
			for parent := path.Dir(o.name); parent != "."; parent = path.Dir(parent) {
				keep[location{o.to, parent}] = true
			}
		}
		b.ops = slices.DeleteFunc(b.ops, func(o syncOp) bool {
			return o.action == "delete" && keep[location{o.to, o.name}]
		})
	}
	// Directories first, then copies (largest first), then removals deepest first.
	priority := map[string]int{"conflict": 0, "mkdir": 1, "copy": 2, "delete": 3}
	slices.SortStableFunc(b.ops, func(a, z syncOp) int {
		if a.action != z.action {
			return cmp.Compare(priority[a.action], priority[z.action])
		}
		switch a.action {
		case "copy":
			return cmp.Compare(trees[z.from][z.name].size, trees[a.from][a.name].size)
		case "delete":
			return cmp.Compare(z.name, a.name)
		}
		return 0
	})
	for i, o := range b.ops {
		if o.action == "copy" {
			size := trees[o.from][o.name].size
			if p.Spread && trees[o.to][o.name].kind == "" {
				for j := 1; j < len(trees); j++ {
					if !blocked[j][path.Dir(o.name)] && free[j] > free[o.to] {
						o.to = j
					}
				}
				b.ops[i] = o
			}
			if free[o.to] < size {
				return b, svc.Conflict("sync_full", "Der Platz am Ziel reicht für die Kopie nicht aus. Dateien werden nicht aufgeteilt.")
			}
			free[o.to] -= size
			free[o.to] += trees[o.to][o.name].size
		}
		fmt.Fprintf(sum, "%s:%q:%d:%d\n", o.action, o.name, o.from, o.to)
	}
	b.digest = fmt.Sprintf("%x", sum.Sum(nil))
	return b, nil
}

func (b syncBatch) describe(p SyncPlan, trees []syncTree, st *SyncStatus) {
	labels := append([]string{p.Source}, p.Targets...)
	for _, o := range b.ops {
		switch o.action {
		case "copy":
			st.Copies++
			st.Bytes += trees[o.from][o.name].size
		case "conflict":
			st.Conflicts++
		case "delete":
			st.Deletes++
		}
		if o.action != "conflict" {
			st.Total++
		}
	}

	// Prioritize removals in the bounded preview only. Apply still removes last.
	const limit = 200
	st.Truncated = len(b.ops) > limit
	for _, deletions := range []bool{true, false} {
		if deletions && st.Deletes == 0 {
			continue
		}
		for _, o := range b.ops {
			if (o.action == "delete") != deletions {
				continue
			}
			st.Items = append(st.Items, SyncItem{Action: o.action, Path: o.name, From: labels[o.from], To: labels[o.to]})
			if len(st.Items) == limit {
				return
			}
		}
	}
}
