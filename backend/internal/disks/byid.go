package disks

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"oraos/internal/sysexec"
)

// defaultByIDLinks liest /dev/disk/by-id und löst jeden Link auf.
// Ein fehlender Ordner (Container, Testumgebung) ergibt eine leere Liste.
func defaultByIDLinks() (map[string]string, error) {
	ents, err := os.ReadDir(sysexec.ByIDDir)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(ents))
	for _, e := range ents {
		p := sysexec.ByIDDir + e.Name()
		t, err := filepath.EvalSymlinks(p)
		if err != nil {
			continue
		}
		out[p] = t
	}
	return out, nil
}

// udevSerial bildet die Seriennummer so ab, wie udev sie in by-id-Namen
// schreibt: Leerzeichen-Folgen → "_", unzulässige Zeichen → "_".
func udevSerial(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte('_')
			}
			space = true
			continue
		}
		space = false
		switch {
		case r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
		case strings.ContainsRune("#+-.:=@_", r):
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// Bevorzugte Namensanfänge (Gruppe 1, müssen die Seriennummer enthalten).
var serialPrefixes = []string{"ata-", "nvme-", "virtio-", "scsi-", "usb-"}

// chooseByID wählt den stabilsten by-id-Namen für eine Platte (Regel 3):
//  1. ata-/nvme-/virtio-/scsi-/usb-Name, der die Seriennummer enthält
//  2. wwn-Name
//  3. nvme-eui-Name
//
// Partitionen und Namen, die ParseByID ablehnt, kommen nie in Frage.
// Bei Gleichstand gewinnt der kürzeste, dann der alphabetisch erste Name.
func chooseByID(links map[string]string, kname, path, serial string) (sysexec.ByID, bool) {
	ser := udevSerial(serial)
	type cand struct {
		id   sysexec.ByID
		rank int
	}
	var cands []cand
	for link, target := range links {
		if target != kname && target != path {
			continue
		}
		id, err := sysexec.ParseByID(link)
		if err != nil {
			continue
		}
		name := id.Name()
		rank := -1
		switch {
		case strings.HasPrefix(name, "nvme-eui.") || strings.HasPrefix(name, "nvme-nvme."):
			rank = 20
		case strings.HasPrefix(name, "wwn-"):
			rank = 10
		default:
			for i, p := range serialPrefixes {
				if strings.HasPrefix(name, p) && ser != "" && strings.Contains(name, ser) {
					rank = i
					break
				}
			}
		}
		if rank >= 0 {
			cands = append(cands, cand{id, rank})
		}
	}
	if len(cands) == 0 {
		return "", false
	}
	sort.Slice(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if len(a.id) != len(b.id) {
			return len(a.id) < len(b.id)
		}
		return a.id < b.id
	})
	return cands[0].id, true
}

// hasWWNLink meldet, ob für das Gerät ein wwn-Link existiert und liefert ihn.
func wwnLink(links map[string]string, kname, path string) (sysexec.ByID, bool) {
	var best sysexec.ByID
	for link, target := range links {
		if target != kname && target != path {
			continue
		}
		id, err := sysexec.ParseByID(link)
		if err != nil || !strings.HasPrefix(id.Name(), "wwn-") {
			continue
		}
		if best == "" || len(id) < len(best) || (len(id) == len(best) && id < best) {
			best = id
		}
	}
	return best, best != ""
}
