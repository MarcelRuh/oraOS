package disks

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"oraos/internal/sysexec"
	"oraos/internal/units"
	"oraos/internal/zfs"
)

// Scanner liest den Plattenbestand. Alle Felder außer Run sind für Tests
// austauschbar; NewScanner setzt die echten Funktionen.
type Scanner struct {
	Run       sysexec.Runner
	ReadFile  func(string) ([]byte, error)
	ByIDLinks func() (map[string]string, error)
	Resolve   func(string) (string, error)
	// DevMode erlaubt in der Entwicklungs-VM die WWN statt der
	// Seriennummer (Vorschlag §18, nur mit ORAOS_DEV=1).
	DevMode bool
	// LiveMedium ist der Einhängepunkt des Installationsmediums, wenn
	// oraOS als Live-System läuft (Installer). Ist / dann ein overlay,
	// gilt die Platte hinter LiveMedium als Systemplatte.
	LiveMedium string
	Log        *slog.Logger
	Now        func() time.Time
}

// MountedReason ist der Sperrgrund für ein eingehängtes Dateisystem.
func MountedReason(target string) string { return "Ist eingehängt (" + target + ")." }

// ParseMountedReason liest das Ziel aus einem MountedReason. Der Installer
// erkennt daran, dass „seine“ Platte nur unter seinem Zielordner hängt.
func ParseMountedReason(r string) (string, bool) {
	const pre, suf = "Ist eingehängt (", ")."
	if !strings.HasPrefix(r, pre) || !strings.HasSuffix(r, suf) || len(r) <= len(pre)+len(suf) {
		return "", false
	}
	return r[len(pre) : len(r)-len(suf)], true
}

// LiveMediumReason steht an der Platte, von der der Installer läuft.
const LiveMediumReason = "Installationsmedium von oraOS (Stick/DVD)."

// NewScanner erzeugt einen Scanner mit den echten Systemfunktionen.
func NewScanner(run sysexec.Runner, devMode bool, log *slog.Logger) *Scanner {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Scanner{
		Run:       run,
		ReadFile:  os.ReadFile,
		ByIDLinks: defaultByIDLinks,
		Resolve:   filepath.EvalSymlinks,
		DevMode:   devMode,
		Log:       log,
		Now:       time.Now,
	}
}

// Scan ist die vollständige Inventur einschließlich Signaturprüfung (wipefs)
// der freien Platten.
func (s *Scanner) Scan(ctx context.Context) (*Inventory, error) {
	return s.scan(ctx, true)
}

// Identify ist die schnelle Inventur ohne Signaturprüfung – für die
// Prüfung unmittelbar vor einem verändernden Befehl.
func (s *Scanner) Identify(ctx context.Context) (*Inventory, error) {
	return s.scan(ctx, false)
}

// Pfade, deren Platten als Systemplatte gelten.
var systemTargets = []struct{ target, reason string }{
	{"/", "Hier ist das Betriebssystem installiert."},
	{"/boot", "Enthält den Systemstart (/boot)."},
	{"/boot/firmware", "Enthält den Systemstart (/boot/firmware)."},
	{"/boot/efi", "Enthält den Systemstart (/boot/efi)."},
	{"/usr", "Enthält Systemprogramme (/usr)."},
	{"/var", "Enthält Systemdaten (/var)."},
}

// Gerätenamen, die keine echten Platten sind und nicht angezeigt werden.
var hiddenRe = regexp.MustCompile(`^/dev/(zram|zd|nbd|ram|loop)[0-9]`)

// Kernel-Namen, die oraOS als Datenplatte unterstützt.
var supportedRe = regexp.MustCompile(`^/dev/(sd[a-z]+|vd[a-z]+|xvd[a-z]+|hd[a-z]+|nvme[0-9]+n[0-9]+)$`)

type scanState struct {
	inv         *Inventory
	tops        []*node
	byKName     map[string][]*node  // alle Vorkommen eines Geräts im Baum
	topsOf      map[string][]*node  // kname → oberste Platte(n)
	sysWhy      map[string][]string // kname → Gründe „Systemplatte“
	poolOf      map[string]string   // kname → importierter Pool
	failWhy     []string
	lockReasons []string
	quiet       bool   // im Container: Sperrgründe nur ins Debug-Protokoll
	live        string // Einhängepunkt des Installationsmediums (nur Installer)
	mounts      []mountEntry
	pools       map[string]*zfs.Pool
	resolve     func(string) (string, error)
	log         *slog.Logger
	sysPools    map[string]bool
}

func (st *scanState) failClosed(code, format string, a ...any) {
	if !contains(st.lockReasons, code) {
		st.lockReasons = append(st.lockReasons, code)
	}
	msg := fmt.Sprintf(format, a...)
	st.failWhy = append(st.failWhy, msg)
	if st.quiet {
		st.log.Debug("Plattenprüfung im Container", "grund", msg)
		return
	}
	st.log.Warn("Plattenprüfung unvollständig – alle Platten gesperrt", "grund", msg)
}

func (s *Scanner) scan(ctx context.Context, withData bool) (*Inventory, error) {
	log := s.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	inv := &Inventory{ScannedAt: now().UTC(), Disks: []*Disk{}}
	readFile := s.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	inv.Container = detectContainer(readFile)

	res, err := s.Run.Run(ctx, sysexec.LsblkJSON())
	if err != nil {
		return nil, fmt.Errorf("Platten konnten nicht gelesen werden: %w", err)
	}
	tops, err := parseLsblk(res.Stdout)
	if err != nil {
		return nil, err
	}

	st := &scanState{
		inv:      inv,
		tops:     tops,
		byKName:  map[string][]*node{},
		topsOf:   map[string][]*node{},
		sysWhy:   map[string][]string{},
		poolOf:   map[string]string{},
		resolve:  s.Resolve,
		log:      log,
		sysPools: map[string]bool{},
		quiet:    inv.Container != "",
		live:     s.LiveMedium,
	}
	if st.resolve == nil {
		st.resolve = filepath.EvalSymlinks
	}
	for _, t := range tops {
		top := t
		t.walk(func(n *node) {
			st.byKName[n.KName] = append(st.byKName[n.KName], n)
			if !containsNode(st.topsOf[n.KName], top) {
				st.topsOf[n.KName] = append(st.topsOf[n.KName], top)
			}
		})
	}

	// ZFS-Pools (für Root-auf-ZFS und belegte Platten).
	st.pools = map[string]*zfs.Pool{}
	res, err = s.Run.Run(ctx, sysexec.ZpoolStatusJSON())
	switch {
	case errors.Is(err, sysexec.ErrProgramMissing):
		inv.checkReasons = append(inv.checkReasons, "zfs_missing")
		inv.Warnings = append(inv.Warnings, "ZFS ist nicht installiert.")
	case errors.Is(err, sysexec.ErrZFSUnavailable):
		// Ohne /dev/zfs kann kein Pool eingehängt sein – also auch keine
		// Systemplatte auf ZFS. Kein Grund, alles zu sperren.
		// Im Installer (Live-System) fehlt das Modul absichtlich.
		if inv.Container == "" && s.LiveMedium == "" {
			inv.checkReasons = append(inv.checkReasons, "zfs_module")
			inv.Warnings = append(inv.Warnings, "ZFS ist installiert, aber das ZFS-Kernelmodul ist nicht geladen.")
		}
	case err != nil:
		st.failClosed("zfs_status", "ZFS antwortet nicht: %v", err)
	default:
		pools, perr := zfs.ParseStatus(res.Stdout)
		if perr != nil {
			st.failClosed("zfs_status", "ZFS-Status nicht lesbar: %v", perr)
		} else {
			st.pools = pools
			inv.ZFSAvailable = true
			for _, pool := range pools {
				if pool.State != "ONLINE" || pool.ErrorCount != 0 {
					inv.checkReasons = append(inv.checkReasons, "pool")
					break
				}
			}
		}
	}

	// Eingehängte Dateisysteme.
	res, err = s.Run.Run(ctx, sysexec.FindmntJSON())
	if err == nil {
		st.mounts, err = parseFindmnt(res.Stdout)
	}
	if err != nil {
		st.failClosed("mounts", "Die eingehängten Dateisysteme konnten nicht gelesen werden: %v", err)
	} else {
		st.markSystemMounts()
	}

	// Auslagerungsspeicher.
	if b, err := readFile("/proc/swaps"); err != nil {
		st.failClosed("swap_status", "Der Auslagerungsspeicher (Swap) konnte nicht geprüft werden: %v", err)
	} else if swaps, err := parseSwaps(b); err != nil {
		st.failClosed("swap_status", "Der Auslagerungsspeicher (Swap) konnte nicht geprüft werden: %v", err)
	} else if st.mounts != nil {
		st.markSwaps(swaps)
	}

	// Platten in importierten Pools.
	for name, p := range st.pools {
		for _, leaf := range p.LeafPaths() {
			k, ok := st.kname(leaf)
			if !ok {
				log.Info("Pool-Gerät nicht im Gerätebaum", "pool", name, "pfad", leaf)
				continue
			}
			st.poolOf[k] = name
		}
	}

	links := map[string]string{}
	if s.ByIDLinks != nil {
		l, err := s.ByIDLinks()
		if err != nil {
			inv.checkReasons = append(inv.checkReasons, "disk_ids")
			inv.Warnings = append(inv.Warnings, "/dev/disk/by-id konnte nicht gelesen werden.")
			log.Warn("by-id nicht lesbar", "fehler", err)
		} else {
			links = l
		}
	}

	for _, t := range tops {
		d, ok := st.classify(t, links, s.DevMode)
		if ok {
			inv.Disks = append(inv.Disks, d)
		}
	}
	markDuplicateSerials(inv.Disks)

	switch {
	case inv.Container != "":
		// Im Container sieht oraOS die Platten des Hosts, darf sie aber nie
		// verändern. Die Einzelgründe (Root auf einem Host-Volume, virtueller
		// Swap …) sind hier erwartbar und würden nur verwirren.
		inv.FailClosed = true
		for _, d := range inv.Disks {
			if d.Role != RoleSystem {
				d.Role = RoleBlocked
				d.Reasons = []string{ContainerReason}
			}
		}
	case len(st.failWhy) > 0:
		inv.FailClosed = true
		inv.Warnings = append(inv.Warnings, st.failWhy...)
		inv.checkReasons = append(append(st.lockReasons, "drive_lock"), inv.checkReasons...)
		for _, d := range inv.Disks {
			if d.Role == RoleAvailable {
				d.Role = RoleBlocked
				d.Reasons = append(d.Reasons, "Die Systemplatte ließ sich nicht sicher bestimmen – zur Sicherheit gesperrt.")
			}
		}
	}
	if !inv.FailClosed {
		inv.ZFSDataBytes = st.zfsDataBytes()
	}
	for p := range st.sysPools {
		inv.SystemPools = append(inv.SystemPools, p)
	}
	sort.Strings(inv.SystemPools)

	if withData {
		for _, d := range inv.Disks {
			if d.Role == RoleAvailable {
				s.probeSignatures(ctx, d, st.byKName[d.kname])
			}
		}
	}
	sort.Slice(inv.Disks, func(i, j int) bool { return inv.Disks[i].DevPath < inv.Disks[j].DevPath })
	return inv, nil
}

func containsNode(list []*node, n *node) bool {
	for _, x := range list {
		if x == n {
			return true
		}
	}
	return false
}

// markSys merkt sich einen Grund, warum Gerät k zum System gehört.
func (st *scanState) markSys(k, reason string) {
	if !contains(st.sysWhy[k], reason) {
		st.sysWhy[k] = append(st.sysWhy[k], reason)
	}
}

// kname findet den Kernel-Namen eines Gerätepfads (Link, /dev/mapper/…).
func (st *scanState) kname(p string) (string, bool) {
	if _, ok := st.byKName[p]; ok {
		return p, true
	}
	for _, list := range st.byKName {
		for _, n := range list {
			if n.Path == p {
				return n.KName, true
			}
		}
	}
	r, err := st.resolve(p)
	if err != nil {
		return "", false
	}
	if _, ok := st.byKName[r]; ok {
		return r, true
	}
	return "", false
}

func (st *scanState) markSystemMounts() {
	for _, t := range systemTargets {
		found := false
		for _, m := range st.mounts {
			if m.Target != t.target {
				continue
			}
			found = true
			if t.target == "/" && m.FSType == "overlay" && st.live != "" {
				st.markLiveMedium()
				continue
			}
			if !st.markSource(m, t.reason) {
				if t.target == "/" || strings.HasPrefix(m.Source, "/dev/") || m.FSType == "zfs" {
					st.failClosed("system_disk", "Herkunft von %s nicht bestimmbar (%s, %s)", t.target, m.Source, m.FSType)
				}
			}
		}
		if !found && t.target == "/" {
			st.failClosed("system_disk", "Das Wurzeldateisystem / ist nicht eingehängt")
		}
	}
}

// markLiveMedium markiert im Live-System die Platte, von der gestartet
// wurde. Ohne sie wäre jede Platte ein mögliches Ziel – also fail-closed.
func (st *scanState) markLiveMedium() {
	for _, m := range st.mounts {
		if m.Target == st.live && st.markSource(m, LiveMediumReason) {
			return
		}
	}
	st.failClosed("system_disk", "Das Installationsmedium (%s) wurde nicht gefunden", st.live)
}

// markSource markiert die Geräte hinter einem Einhängepunkt als System.
func (st *scanState) markSource(m mountEntry, reason string) bool {
	if m.FSType == "zfs" {
		pool, _, _ := strings.Cut(m.Source, "/")
		pool, _, _ = strings.Cut(pool, "@")
		p, ok := st.pools[pool]
		if !ok {
			return false
		}
		leaves := p.LeafPaths()
		if len(leaves) == 0 {
			return false
		}
		for _, leaf := range leaves {
			k, ok := st.kname(leaf)
			if !ok {
				return false
			}
			st.markSys(k, reason)
		}
		st.sysPools[pool] = true
		return true
	}
	marked := false
	if maj, _, ok := strings.Cut(m.MajMin, ":"); ok && maj != "0" {
		for k, list := range st.byKName {
			if list[0].MajMin == m.MajMin {
				st.markSys(k, reason)
				marked = true
			}
		}
	}
	if marked {
		return true
	}
	src := m.Source
	if i := strings.Index(src, "["); i > 0 {
		src = src[:i] // btrfs-Subvolume, Bind-Mounts: /dev/sda2[/@]
	}
	if !strings.HasPrefix(src, "/dev/") {
		return false
	}
	if k, ok := st.kname(src); ok {
		st.markSys(k, reason)
		return true
	}
	return false
}

func (st *scanState) markSwaps(swaps []swapEntry) {
	const reason = "Wird als Auslagerungsspeicher (Swap) genutzt."
	for _, sw := range swaps {
		switch sw.Type {
		case "partition":
			k, ok := st.kname(sw.File)
			if !ok {
				st.failClosed("swap_status", "Swap-Gerät %s nicht im Gerätebaum", sw.File)
				continue
			}
			st.markSys(k, reason)
		case "file":
			m, ok := longestMount(st.mounts, sw.File)
			if !ok || !st.markSource(m, reason) {
				if ok && !strings.HasPrefix(m.Source, "/dev/") && m.FSType != "zfs" {
					continue // Swap-Datei auf tmpfs o. Ä.
				}
				st.failClosed("swap_status", "Herkunft der Swap-Datei %s nicht bestimmbar", sw.File)
			}
		case "virtual":
			// lxcfs zeigt im Container den Swap des Hosts als „virtual“ –
			// dahinter steht kein Gerät in diesem System.
			continue
		default:
			st.failClosed("swap_status", "Unbekannte Swap-Art %q (%s)", sw.Type, sw.File)
		}
	}
}

// longestMount findet den Einhängepunkt, unter dem p liegt.
func longestMount(mounts []mountEntry, p string) (mountEntry, bool) {
	var best mountEntry
	found := false
	for _, m := range mounts {
		t := m.Target
		if t == p || t == "/" || strings.HasPrefix(p, strings.TrimSuffix(t, "/")+"/") {
			if !found || len(t) >= len(best.Target) {
				best, found = m, true
			}
		}
	}
	return best, found
}

var trailingDigits = regexp.MustCompile(`[0-9]+$`)

// classify bewertet eine oberste Platte. ok=false: nicht anzeigen.
func (st *scanState) classify(t *node, links map[string]string, devMode bool) (*Disk, bool) {
	if t.Type != "disk" || hiddenRe.MatchString(t.KName) {
		return nil, false
	}
	d := &Disk{
		DevPath:    t.Path,
		Serial:     strings.TrimSpace(t.Serial),
		WWN:        strings.TrimSpace(t.WWN),
		Model:      strings.TrimSpace(t.Model),
		Vendor:     strings.TrimSpace(t.Vendor),
		SizeBytes:  uint64(t.Size),
		Rotational: bool(t.Rota),
		Transport:  t.Tran,
		Removable:  bool(t.RM),
		Role:       RoleAvailable,
		kname:      t.KName,
	}

	// Identität (Regel 3).
	if d.Serial != "" {
		if id, ok := chooseByID(links, t.KName, t.Path, d.Serial); ok {
			d.ByID = string(id)
		}
	} else if devMode && d.WWN != "" {
		if id, ok := wwnLink(links, t.KName, t.Path); ok {
			d.ByID = string(id)
			d.DevIdentity = true
		}
	}

	// Daten auf der Platte (Regel 5) – aus dem Gerätebaum.
	st.dataHintsFromTree(d, t)

	// Systemplatte (Regel 1) und Belegung.
	var sysReasons, useReasons []string
	t.walk(func(n *node) {
		for _, why := range st.sysWhy[n.KName] {
			if !contains(sysReasons, why) {
				sysReasons = append(sysReasons, why)
			}
		}
		if pool, ok := st.poolOf[n.KName]; ok {
			if st.sysPools[pool] {
				return
			}
			d.Pool = pool
			why := "Gehört zum Pool " + units.Quote(pool) + "."
			if !contains(useReasons, why) {
				useReasons = append(useReasons, why)
			}
		}
		if n != t && n.Type != "part" {
			why := "Wird von " + holderName(n.Type) + " genutzt."
			if !contains(useReasons, why) {
				useReasons = append(useReasons, why)
			}
		}
		if n.mounted() {
			for _, m := range n.Mountpoints {
				if m == nil || *m == "" {
					continue
				}
				why := MountedReason(*m)
				if *m == "[SWAP]" {
					why = "Wird als Auslagerungsspeicher (Swap) genutzt."
				}
				if !contains(useReasons, why) {
					useReasons = append(useReasons, why)
				}
			}
		}
	})

	switch {
	case len(sysReasons) > 0:
		d.Role = RoleSystem
		d.Reasons = append([]string{"Systemplatte – für Daten-Pools gesperrt."}, sysReasons...)
	case len(useReasons) > 0:
		d.Role = RoleInUse
		d.Reasons = useReasons
	default:
		var blocked []string
		if !supportedRe.MatchString(t.KName) {
			blocked = append(blocked, "Dieser Gerätetyp wird nicht unterstützt.")
		}
		if bool(t.RO) {
			blocked = append(blocked, "Die Platte ist schreibgeschützt.")
		}
		if d.SizeBytes == 0 {
			blocked = append(blocked, "Die Platte meldet keine Größe (leerer Kartenleser?).")
		}
		if d.Serial == "" && !d.DevIdentity {
			blocked = append(blocked, "Die Platte meldet keine Seriennummer und ist nicht eindeutig erkennbar.")
		} else if d.ByID == "" {
			blocked = append(blocked, "Kein eindeutiger Name unter /dev/disk/by-id gefunden.")
		}
		if len(blocked) > 0 {
			d.Role = RoleBlocked
			d.Reasons = blocked
		}
	}
	if d.Available() && d.Transport == "usb" && d.ByID != "" && d.Serial != "" && !bool(t.RO) {
		d.USB = usbVolumes(d, t, st.resolve)
	}
	if (d.Available() || d.Role == RoleInUse) && d.Transport == "usb" && d.ByID != "" && d.Serial != "" && !bool(t.RO) {
		d.Encrypted = volumeCandidates(d, t, st.resolve, true)
	}
	return d, true
}

func holderName(typ string) string {
	switch {
	case typ == "lvm":
		return "LVM"
	case typ == "crypt":
		return "einer Verschlüsselung (LUKS)"
	case strings.HasPrefix(typ, "raid") || typ == "md":
		return "einem Software-RAID (mdadm)"
	case typ == "dm" || typ == "mpath":
		return "dem Device-Mapper"
	default:
		return "einem anderen Gerät (" + typ + ")"
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (d *Disk) addHint(h string) {
	d.HasData = true
	if !contains(d.DataHints, h) {
		d.DataHints = append(d.DataHints, h)
	}
}

var fsNames = map[string]string{
	"ntfs":              "NTFS (Windows)",
	"vfat":              "FAT32",
	"exfat":             "exFAT",
	"ext2":              "ext2",
	"ext3":              "ext3",
	"ext4":              "ext4",
	"btrfs":             "Btrfs",
	"xfs":               "XFS",
	"swap":              "Auslagerungsspeicher (Swap)",
	"crypto_LUKS":       "verschlüsselt (LUKS)",
	"LVM2_member":       "LVM",
	"linux_raid_member": "RAID-Mitglied (mdadm)",
	"zfs_member":        "ZFS",
	"hfsplus":           "HFS+ (Mac)",
	"apfs":              "APFS (Mac)",
	"iso9660":           "CD/DVD-Abbild",
}

func fsName(t string) string {
	if n, ok := fsNames[t]; ok {
		return n
	}
	return t
}

func poolHint(label string) string {
	return "Gehörte zum Pool " + units.Quote(label) + " – kann importiert werden."
}

func (st *scanState) dataHintsFromTree(d *Disk, t *node) {
	switch t.PTType {
	case "":
	case "gpt":
		d.addHint("Partitionstabelle (GPT)")
	case "dos":
		d.addHint("Partitionstabelle (MBR)")
	default:
		d.addHint("Partitionstabelle (" + t.PTType + ")")
	}
	if t.FSType != "" {
		if t.FSType == "zfs_member" && t.Label != "" {
			d.addHint(poolHint(t.Label))
		} else {
			d.addHint(fsHint("Ganze Platte", t))
		}
	}
	for _, c := range t.Children {
		if c.Type != "part" {
			continue
		}
		num := trailingDigits.FindString(strings.TrimPrefix(c.KName, t.KName))
		prefix := "Partition " + num
		if num == "" {
			prefix = "Partition"
		}
		if c.FSType == "zfs_member" && c.Label != "" {
			if _, imported := st.pools[c.Label]; !imported {
				d.addHint(prefix + ": " + poolHint(c.Label))
				continue
			}
		}
		d.addHint(fsHint(prefix, c))
	}
}

func fsHint(prefix string, n *node) string {
	parts := []string{}
	if n.FSType != "" {
		parts = append(parts, fsName(n.FSType))
	}
	if n.Size > 0 {
		parts = append(parts, units.Bytes(uint64(n.Size)))
	}
	if n.Label != "" {
		parts = append(parts, "Bezeichnung "+units.Quote(n.Label))
	}
	if n.FSType == "" {
		parts = append(parts, "unbekannter Inhalt")
	}
	return prefix + ": " + strings.Join(parts, ", ")
}

// probeSignatures ergänzt die Datenhinweise per wipefs (nur lesend).
func (s *Scanner) probeSignatures(ctx context.Context, d *Disk, tree []*node) {
	id, err := sysexec.ParseByID(d.ByID)
	if err != nil {
		return
	}
	c, err := sysexec.WipefsScan(id)
	if err != nil {
		return
	}
	res, err := s.Run.Run(ctx, c)
	var sigs []wipefsSignature
	if err == nil {
		sigs, err = parseWipefs(res.Stdout)
	}
	if err != nil {
		d.addHint("Inhalt konnte nicht geprüft werden – wird vorsichtshalber als „enthält Daten“ behandelt.")
		return
	}
	// DataHints alone cannot distinguish filesystems with identical labels
	// and sizes but different UUIDs. Include the partitions as well.
	h := sha256.New()
	enc := json.NewEncoder(h)
	if enc.Encode(tree) == nil && enc.Encode(sigs) == nil {
		d.LayoutID = fmt.Sprintf("%x", h.Sum(nil))
	}
	for _, sg := range sigs {
		switch {
		case sg.Type == "zfs_member" && sg.Label != "":
			d.addHint(poolHint(sg.Label))
		case sg.Type == "gpt" || sg.Type == "PMBR" || sg.Type == "dos":
			if len(d.DataHints) == 0 {
				d.addHint("Partitionstabelle (" + strings.ToUpper(sg.Type) + ")")
			}
			d.HasData = true
		default:
			h := "Kennung " + units.Quote(fsName(sg.Type)) + " gefunden"
			if sg.Label != "" {
				h += ", Bezeichnung " + units.Quote(sg.Label)
			}
			d.addHint(h)
		}
	}
}

// markDuplicateSerials sperrt Platten mit gleicher Seriennummer
// (z. B. Mehrfachpfade oder USB-Gehäuse mit Fantasie-Nummern), weil
// Regel 4 sie nicht auseinanderhalten könnte.
func markDuplicateSerials(list []*Disk) {
	seen := map[string][]*Disk{}
	for _, d := range list {
		if d.Serial != "" {
			seen[d.Serial] = append(seen[d.Serial], d)
		}
	}
	for _, group := range seen {
		if len(group) < 2 {
			continue
		}
		for _, d := range group {
			if d.Role == RoleAvailable {
				d.Role = RoleBlocked
				d.Reasons = append(d.Reasons, "Eine andere Platte meldet dieselbe Seriennummer – nicht eindeutig.")
			}
		}
	}
}

// containerFile schreibt systemd beim Start in einem Container (Inhalt:
// Container-Art, z. B. "lxc", "docker", "systemd-nspawn").
const containerFile = "/run/systemd/container"

// detectContainer meldet die Container-Art oder "" (kein Container bzw.
// nicht feststellbar).
func detectContainer(readFile func(string) ([]byte, error)) string {
	b, err := readFile(containerFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
