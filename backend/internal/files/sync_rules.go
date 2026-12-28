package files

import (
	"io/fs"
	"strings"
)

type CopyRule struct {
	Folder string `json:"folder"`
	Copies int    `json:"copies"` // includes the original
}

func (p SyncPlan) validRules() bool {
	if p.FillOnly && (p.Mode != "copy" || !p.OnConnect || p.Spread) {
		return false
	}
	if len(p.Rules) == 0 {
		return true
	}
	if len(p.Rules) > 32 || !p.Catalog || p.Mode != "copy" || p.Spread || p.Rotate {
		return false
	}
	seen := map[string]bool{}
	for _, r := range p.Rules {
		if r.Copies < 2 || r.Copies > len(p.Targets)+1 || len(r.Folder) > 512 || !fs.ValidPath(r.Folder) || strings.ContainsAny(r.Folder, "\\\x00\r\n") || strings.TrimSpace(r.Folder) != r.Folder || seen[r.Folder] {
			return false
		}
		seen[r.Folder] = true
	}
	return true
}

// Targets are ordered. Narrower rules override broader ones. Never delete
// a previous copy when the requested number decreases.
func (p SyncPlan) copiesFor(name string) int {
	if p.Spread {
		return 2
	}
	goal, best := len(p.Targets)+1, -1
	for _, r := range p.Rules {
		prefix := r.Folder + "/"
		if r.Folder == "." {
			prefix = ""
		}
		if len(prefix) > best && strings.HasPrefix(name, prefix) {
			goal, best = r.Copies, len(prefix)
		}
	}
	return goal
}
