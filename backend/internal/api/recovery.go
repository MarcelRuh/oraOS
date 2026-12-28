package api

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"oraos/internal/sysexec"
)

type recoveryCandidate struct {
	Name  string `json:"name"`
	ID    string `json:"id"`
	State string `json:"state"`
}

// Expose only labels, health and numeric IDs. Never import or mount a pool.
func recoveryPools(raw string) []recoveryCandidate {
	out := []recoveryCandidate{}
	var p recoveryCandidate
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if f[0] == "pool:" {
			p = recoveryCandidate{}
		}
		if len(f) != 2 || len(f[1]) > 255 {
			continue
		}
		switch f[0] {
		case "pool:":
			p.Name = f[1]
		case "id:":
			if id, e := strconv.ParseUint(f[1], 10, 64); e == nil && id > 0 {
				p.ID = f[1]
			}
		case "state:":
			if p.Name != "" && p.ID != "" && len(out) < 128 {
				p.State = f[1]
				out = append(out, p)
			}
			p = recoveryCandidate{}
		}
	}
	return out
}
func (s *Server) handleRecovery(w http.ResponseWriter, r *http.Request) {
	out := struct {
		Available  bool                `json:"available"`
		Candidates []recoveryCandidate `json:"candidates"`
	}{Candidates: []recoveryCandidate{}}
	if s.Run != nil {
		res, err := s.Run.Run(r.Context(), sysexec.ZpoolDiscover())
		if err == nil {
			out.Available = true
			out.Candidates = recoveryPools(string(res.Stdout))
		}
	}
	s.reply(w, r, out, nil)
}

type poolComparison struct {
	Name  string `json:"name"`
	ID    string `json:"id"`
	Match string `json:"match"`
}

func comparePools(saved, active map[string]string) []poolComparison {
	out := make([]poolComparison, 0, len(saved))
	for name, id := range saved {
		state := "unknown"
		if active != nil {
			state = "offline"
			if current, ok := active[name]; ok {
				state = "different"
				if current == id {
					state = "same"
				}
			} else {
				for _, current := range active {
					if current == id {
						state = "renamed"
						break
					}
				}
			}
		}
		out = append(out, poolComparison{name, id, state})
	}
	slices.SortFunc(out, func(a, b poolComparison) int { return strings.Compare(a.Name, b.Name) })
	return out
}
