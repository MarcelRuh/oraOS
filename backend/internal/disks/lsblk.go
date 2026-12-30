package disks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// node ist ein Gerät aus `lsblk --json --bytes --paths --tree`.
// Bei LVM/md/LUKS über mehrere Platten erscheint dasselbe Kind-Gerät
// unter jedem Elternteil – genau das brauchen wir für Regel 1.
type node struct {
	Name        string    `json:"name"`
	KName       string    `json:"kname"`
	Path        string    `json:"path"`
	MajMin      string    `json:"maj:min"`
	Type        string    `json:"type"`
	Size        jsonU64   `json:"size"`
	RO          jsonBool  `json:"ro"`
	RM          jsonBool  `json:"rm"`
	Rota        jsonBool  `json:"rota"`
	Hotplug     jsonBool  `json:"hotplug"`
	Tran        string    `json:"tran"`
	Serial      string    `json:"serial"`
	WWN         string    `json:"wwn"`
	Model       string    `json:"model"`
	Vendor      string    `json:"vendor"`
	PTType      string    `json:"pttype"`
	FSType      string    `json:"fstype"`
	Label       string    `json:"label"`
	UUID        string    `json:"uuid"`
	Mountpoints []*string `json:"mountpoints"`
	PKName      string    `json:"pkname"`
	Children    []*node   `json:"children"`
}

type lsblkOutput struct {
	BlockDevices []*node `json:"blockdevices"`
}

// parseLsblk liest die lsblk-Ausgabe streng: unbekannte Struktur → Fehler.
func parseLsblk(b []byte) ([]*node, error) {
	var out lsblkOutput
	if err := json.NewDecoder(bytes.NewReader(b)).Decode(&out); err != nil {
		return nil, fmt.Errorf("lsblk-Ausgabe nicht lesbar: %w", err)
	}
	if out.BlockDevices == nil {
		return nil, errors.New("lsblk-Ausgabe ohne \"blockdevices\"")
	}
	var check func(n *node, depth int) error
	check = func(n *node, depth int) error {
		if n == nil {
			return errors.New("lsblk-Ausgabe enthält ein leeres Gerät")
		}
		if depth > 16 {
			return errors.New("lsblk-Ausgabe zu tief verschachtelt")
		}
		if n.Path == "" || n.KName == "" || n.Type == "" || n.MajMin == "" {
			return fmt.Errorf("lsblk-Ausgabe unvollständig (Gerät %q)", n.Name)
		}
		for _, c := range n.Children {
			if err := check(c, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	for _, n := range out.BlockDevices {
		if err := check(n, 0); err != nil {
			return nil, err
		}
	}
	return out.BlockDevices, nil
}

// mounted meldet, ob das Gerät selbst irgendwo eingehängt ist.
func (n *node) mounted() bool {
	for _, m := range n.Mountpoints {
		if m != nil && *m != "" {
			return true
		}
	}
	return false
}

// walk besucht n und alle Nachfahren.
func (n *node) walk(fn func(*node)) {
	fn(n)
	for _, c := range n.Children {
		c.walk(fn)
	}
}

// jsonU64 akzeptiert Zahl oder Zeichenkette (ältere lsblk-Versionen).
type jsonU64 uint64

func (v *jsonU64) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" || s == "" {
		*v = 0
		return nil
	}
	u, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return fmt.Errorf("keine Zahl: %s", b)
	}
	*v = jsonU64(u)
	return nil
}

// jsonBool akzeptiert true/false, "1"/"0" und null.
type jsonBool bool

func (v *jsonBool) UnmarshalJSON(b []byte) error {
	switch strings.Trim(string(b), `"`) {
	case "true", "1":
		*v = true
	case "false", "0", "null", "":
		*v = false
	default:
		return fmt.Errorf("kein Wahrheitswert: %s", b)
	}
	return nil
}

// mountEntry ist eine Zeile aus `findmnt --json --list`.
type mountEntry struct {
	Target string `json:"target"`
	Source string `json:"source"`
	FSType string `json:"fstype"`
	MajMin string `json:"maj:min"`
}

func parseFindmnt(b []byte) ([]mountEntry, error) {
	var out struct {
		Filesystems []mountEntry `json:"filesystems"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("findmnt-Ausgabe nicht lesbar: %w", err)
	}
	if len(out.Filesystems) == 0 {
		return nil, errors.New("findmnt-Ausgabe ohne Dateisysteme")
	}
	return out.Filesystems, nil
}

// swapEntry ist eine Zeile aus /proc/swaps.
type swapEntry struct {
	File string
	Type string
}

func parseSwaps(b []byte) ([]swapEntry, error) {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "Filename") {
		return nil, errors.New("/proc/swaps nicht lesbar")
	}
	var out []swapEntry
	for _, l := range lines[1:] {
		f := strings.Fields(l)
		if len(f) < 2 {
			return nil, fmt.Errorf("/proc/swaps: Zeile nicht lesbar: %q", l)
		}
		// Leerzeichen im Dateinamen stehen als \040 in /proc/swaps.
		out = append(out, swapEntry{File: strings.ReplaceAll(f[0], `\040`, " "), Type: f[1]})
	}
	return out, nil
}

// wipefsSignature ist ein Eintrag aus `wipefs --no-act --json`.
type wipefsSignature struct {
	Device string `json:"device"`
	Offset string `json:"offset"`
	Type   string `json:"type"`
	UUID   string `json:"uuid"`
	Label  string `json:"label"`
}

func parseWipefs(b []byte) ([]wipefsSignature, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		// wipefs gibt bei einer leeren Platte gar nichts aus.
		return nil, nil
	}
	var out struct {
		Signatures []wipefsSignature `json:"signatures"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("wipefs-Ausgabe nicht lesbar: %w", err)
	}
	if out.Signatures == nil {
		return nil, errors.New("wipefs-Ausgabe ohne Signaturliste")
	}
	return out.Signatures, nil
}
