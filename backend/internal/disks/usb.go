package disks

import (
	"crypto/sha256"
	"fmt"
	"oraos/internal/sysexec"
	"strings"
)

// USBVolume beschreibt nur vorhandene Dateisysteme. Ein Tausch der
// Platte oder eine neue Formatierung macht die frühere Auswahl ungültig.
type USBVolume struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	FS     string `json:"fs"`
	Bytes  uint64 `json:"bytes"`
	Device string `json:"-"`
	Disk   string `json:"-"`
}

func usbVolumes(d *Disk, t *node, resolve func(string) (string, error)) []USBVolume {
	return volumeCandidates(d, t, resolve, false)
}

func volumeCandidates(d *Disk, t *node, resolve func(string) (string, error), encrypted bool) []USBVolume {
	var out []USBVolume
	candidates := t.Children
	if (len(candidates) == 0 || encrypted && t.FSType == "crypto_LUKS") && t.PTType == "" {
		candidates = []*node{t}
	}
	for _, n := range candidates {
		if n.UUID == "" || bool(n.RO) || n.mounted() || len(n.Children) > 0 && (!encrypted || len(n.Children) != 1 || n.Children[0].Type != "crypt") || n.Size == 0 {
			continue
		}
		fs := n.FSType
		if encrypted != (fs == "crypto_LUKS") {
			continue
		}
		switch fs {
		case "crypto_LUKS":
		case "ntfs":
			fs = "ntfs3"
		case "ext4", "exfat", "xfs", "vfat":
		default:
			continue
		}
		path := d.ByID
		if n != t {
			if n.Type != "part" || !strings.HasPrefix(n.KName, t.KName) {
				continue
			}
			path += "-part" + strings.TrimPrefix(strings.TrimPrefix(n.KName, t.KName), "p")
			if _, err := sysexec.ParsePart(path); err != nil {
				continue
			}
		}
		if dest, err := resolve(path); err != nil || dest != n.KName {
			continue
		}
		sum := sha256.Sum256(fmt.Appendf(nil, "%q/%q/%q/%d/%d/%q/%s", path, d.Serial, d.WWN, d.SizeBytes, n.Size, n.UUID, fs))
		out = append(out, USBVolume{fmt.Sprintf("%x", sum[:]), strings.TrimSpace(d.Model + " · " + d.Serial + " · " + n.Label), fs, uint64(n.Size), path, d.ByID})
	}
	return out
}
