// Package external verwaltet ausschließlich eigene Einhängepunkte unter /mnt/oraos.
// Die Verbindungsdaten liegen getrennt vom Ziel und von exportierten Sicherungen.
package external

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"oraos/internal/backupdest"
	"oraos/internal/disks"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

type Input struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Source   string `json:"source"`
	User     string `json:"user"`
	Password string `json:"password"`
}

type Entry struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
	Path   string `json:"path"`
	Online bool   `json:"online"`
}

// USBMount enthält nur die Angaben für den Dateimanager.
type USBMount struct {
	Name, Path string
	MountID    uint64
}

type View struct {
	Entries    []Entry           `json:"entries"`
	USB        []disks.USBVolume `json:"usb"`
	ScanFailed bool              `json:"scanFailed"`
	Disabled   bool              `json:"disabled"`
}

type Service struct {
	Run     sysexec.Runner
	Scanner interface {
		Identify(context.Context) (*disks.Inventory, error)
	}
	MountUSB  func(string, func() error) error
	Disabled  bool
	mu        sync.Mutex
	config    string
	mountRoot string
	mountinfo func() ([]byte, error)
	stat      func(string) (os.FileInfo, error)
}

func New(run sysexec.Runner, scanner *disks.Scanner, lock func(string, func() error) error, dev bool) *Service {
	return &Service{Run: run, Scanner: scanner, MountUSB: lock, Disabled: dev, config: sysexec.ExternalConfig, mountRoot: sysexec.ExternalRoot, stat: os.Stat, mountinfo: func() ([]byte, error) { return os.ReadFile("/proc/self/mountinfo") }}
}

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,30}$`)
var volumeID = regexp.MustCompile(`^[a-f0-9]{64}$`)
var userPattern = regexp.MustCompile(`^[a-zA-Z0-9_.@\\+-]{1,128}$`)

func validate(i Input) (Entry, error) {
	invalid := svc.Bad("external_invalid", "Prüfe Name, Quelle und Anmeldedaten des Speichers.")
	if !namePattern.MatchString(i.Name) || len(i.Source) > 512 || i.Source == "" || strings.ContainsAny(i.Source+i.User+i.Password, "\x00\r\n") {
		return Entry{}, invalid
	}
	if i.Kind == "smb" || i.Kind == "webdav" {
		if !userPattern.MatchString(i.User) || len(i.Password) < 1 || len(i.Password) > 1024 {
			return Entry{}, invalid
		}
	} else if i.User != "" || i.Password != "" {
		return Entry{}, invalid
	}
	sum := sha256.Sum256([]byte(i.Kind + "\x00" + i.Source + "\x00" + i.User))
	id := fmt.Sprintf("%s-%x", i.Name, sum[:6])
	e := Entry{ID: id, Name: i.Name, Kind: i.Kind, Source: i.Source, Path: sysexec.ExternalRoot + id}
	switch i.Kind {
	case "usb":
		if !volumeID.MatchString(i.Source) {
			return Entry{}, invalid
		}
	case "smb", "nfs":
		if _, err := e.command(disks.USBVolume{}); err != nil {
			return Entry{}, invalid
		}
	case "webdav":
		u, err := url.Parse(i.Source)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(i.Source, " \t#?") {
			return Entry{}, invalid
		}
	default:
		return Entry{}, invalid
	}
	return e, nil
}

func (e Entry) command(usb disks.USBVolume) (sysexec.Cmd, error) {
	switch e.Kind {
	case "usb":
		return sysexec.ExternalMount(e.ID, usb.FS, usb.Device)
	case "smb":
		return sysexec.ExternalMount(e.ID, "cifs", e.Source)
	case "nfs":
		return sysexec.ExternalMount(e.ID, "nfs4", e.Source)
	case "webdav":
		return sysexec.CloudService(e.ID, true)
	}
	return sysexec.Cmd{}, errors.New("Unbekannter Speichertyp")
}

func (s *Service) usb(ctx context.Context) ([]disks.USBVolume, error) {
	inv, err := s.Scanner.Identify(ctx)
	if err != nil {
		return nil, err
	}
	out := []disks.USBVolume{}
	for _, d := range inv.Disks {
		if d.Available() {
			out = append(out, d.USB...)
		}
	}
	return out, nil
}

func (s *Service) volume(ctx context.Context, id string) (disks.USBVolume, error) {
	usb, err := s.usb(ctx)
	if err == nil {
		for _, v := range usb {
			if v.ID == id {
				return v, nil
			}
		}
	}
	return disks.USBVolume{}, svc.Conflict("usb_missing", "Dieses USB-Laufwerk ist nicht mehr frei oder wurde ausgetauscht.")
}

func (s *Service) entries() ([]Entry, error) {
	out := []Entry{}
	dirs, err := os.ReadDir(s.config)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		var e Entry
		raw, err := os.ReadFile(filepath.Join(s.config, d.Name(), "entry.json"))
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &e); err != nil {
			return nil, err
		}
		if _, err = sysexec.ExternalUnmount(e.ID); err != nil || e.ID != d.Name() || e.Path != sysexec.ExternalRoot+e.ID {
			return nil, errors.New("Ungültige Speicherverbindung")
		}
		out = append(out, e)
	}
	return out, nil
}

// Die Mount-ID muss auch nach einem Neustart von orad stimmen. Eine
// nachträglich von Hand eingehängte Platte wird niemals ausgehängt.
func (s *Service) mounted(e Entry) (string, error) {
	raw, err := s.mountinfo()
	if err != nil {
		return "", err
	}
	return mountedIn(raw, e, false)
}

func mountedIn(raw []byte, e Entry, rejectNested bool) (string, error) {
	id := ""
	for line := range strings.SplitSeq(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		if rejectNested && strings.HasPrefix(f[4], e.Path+"/") {
			return "", errors.New("Weitere Einhängung auf dem USB-Laufwerk")
		}
		if f[4] != e.Path {
			continue
		}
		if id != "" {
			return "", errors.New("Mehrere Einhängungen am selben Ort")
		}
		id = f[0]
	}
	if id == "" {
		return "", nil
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(boot)) + "/" + id, nil
}

func (s *Service) knownMount(e Entry, id string) bool {
	known, err := os.ReadFile(filepath.Join(s.config, e.ID, "mount"))
	return err == nil && id != "" && string(known) == id
}

func (s *Service) state(e Entry) (bool, error) {
	id, err := s.mounted(e)
	if err != nil || id == "" {
		return false, err
	}
	if !s.knownMount(e, id) {
		return false, svc.Conflict("external_changed", "Dieser Einhängepunkt wird von einer anderen Verbindung verwendet.")
	}
	return true, nil
}

// USBMounts liefert nur selbst eingehängte, noch aktive USB-Laufwerke.
// Kein Gerätescan und keine Zugriffe auf Netzwerkziele beim Blättern.
func (s *Service) USBMounts() []USBMount {
	if s.Disabled {
		return nil
	}
	entries, err := s.entries()
	if err != nil || len(entries) == 0 {
		return nil
	}
	raw, err := s.mountinfo()
	if err != nil {
		return nil
	}
	var out []USBMount
	for _, e := range entries {
		if e.Kind != "usb" {
			continue
		}
		expected, err := validate(Input{Name: e.Name, Kind: e.Kind, Source: e.Source})
		if err != nil || expected.ID != e.ID {
			continue
		}
		id, err := mountedIn(raw, e, true)
		if err != nil || !s.knownMount(e, id) {
			continue
		}
		_, number, _ := strings.Cut(id, "/")
		n, err := strconv.ParseUint(number, 10, 64)
		if err == nil && n != 0 {
			out = append(out, USBMount{Name: e.Name, Path: e.Path, MountID: n})
		}
	}
	return out
}

// Nach einem Absturz von rclone kann Linux den FUSE-Eintrag noch führen.
// Nur ENOTCONN erlaubt das automatische Trennen beim erneuten Verbinden.
func (s *Service) brokenCloud(e Entry) bool {
	if e.Kind != "webdav" {
		return false
	}
	_, err := s.stat(e.Path)
	return errors.Is(err, syscall.ENOTCONN)
}

func (s *Service) List(ctx context.Context) (View, error) {
	v := View{Disabled: s.Disabled, Entries: []Entry{}, USB: []disks.USBVolume{}}
	if s.Disabled {
		return v, nil
	}
	entries, err := s.entries()
	if err != nil {
		return v, err
	}
	for i, e := range entries {
		mounted, _ := s.state(e)
		entries[i].Online = mounted && !s.brokenCloud(e)
	}
	v.Entries = entries
	if usb, err := s.usb(ctx); err == nil {
		v.USB = usb
	} else {
		v.ScanFailed = true
	}
	return v, nil
}

func (s *Service) save(ctx context.Context, i Input, e Entry) error {
	if err := os.MkdirAll(s.config, 0700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(s.config, ".new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	write := func(name, value string) error { return os.WriteFile(filepath.Join(tmp, name), []byte(value), 0600) }
	if e.Kind == "smb" {
		err = write("smb", "username="+i.User+"\npassword="+i.Password+"\n")
	} else if e.Kind == "webdav" {
		result, runErr := s.Run.Run(ctx, sysexec.Obscure(i.Password))
		pass := strings.TrimSpace(string(result.Stdout))
		if runErr != nil || pass == "" || strings.ContainsAny(pass, "\r\n") {
			return svc.Unavailable("cloud_config", "Für WebDAV wird rclone benötigt.", nil)
		}
		err = write("rclone.conf", fmt.Sprintf("[remote]\ntype = webdav\nvendor = other\nurl = %s\nuser = %s\npass = %s\n", i.Source, i.User, pass))
	}
	if err != nil {
		return err
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err = write("entry.json", string(raw)); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.config, e.ID))
}

func (s *Service) prepare(e Entry) error {
	parent := filepath.Dir(filepath.Clean(s.mountRoot))
	if real, err := filepath.EvalSymlinks(parent); err != nil || real != parent {
		return svc.Conflict("external_link", "Der Einhängepunkt darf kein Link sein.")
	}
	for _, path := range []string{filepath.Clean(s.mountRoot), filepath.Join(s.mountRoot, e.ID)} {
		if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		fi, err := os.Lstat(path)
		if err != nil || !fi.IsDir() || fi.Mode().Perm()&0077 != 0 || fi.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			return svc.Conflict("external_path", "Der Einhängepunkt ist nicht sicher.")
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil || real != path {
			return svc.Conflict("external_link", "Der Einhängepunkt darf kein Link sein.")
		}
	}
	entries, err := os.ReadDir(filepath.Join(s.mountRoot, e.ID))
	if err != nil || len(entries) != 0 {
		return svc.Conflict("external_busy", "Der Einhängepunkt ist nicht leer.")
	}
	return nil
}

func (s *Service) connect(ctx context.Context, e Entry) error {
	if online, err := s.state(e); err != nil || online {
		if err != nil || !s.brokenCloud(e) {
			return err
		}
		if err := s.disconnect(ctx, e); err != nil {
			return err
		}
	}
	if err := s.prepare(e); err != nil {
		return err
	}
	var usb disks.USBVolume
	var err error
	if e.Kind == "usb" {
		usb, err = s.volume(ctx, e.Source)
		if err != nil {
			return err
		}
	}
	cmd, err := e.command(usb)
	if err != nil {
		return err
	}
	mount := func() error {
		op := sysexec.WithOp(ctx, "external.connect", func(ctx context.Context, c sysexec.Cmd) error {
			if !c.Equal(cmd) {
				return sysexec.ErrNoPermit
			}
			if id, err := s.mounted(e); err != nil || id != "" {
				return sysexec.ErrNoPermit
			}
			if e.Kind == "usb" {
				current, err := s.volume(ctx, e.Source)
				if err != nil || current != usb {
					return sysexec.ErrNoPermit
				}
			}
			return nil
		})
		_, runErr := s.Run.Run(op, cmd)
		id, err := s.mounted(e)
		if err != nil {
			return err
		}
		if id == "" {
			return svc.Conflict("external_mount", "Verbindung fehlgeschlagen. Prüfe Quelle, Zugangsdaten und verfügbare Treiber.")
		}
		if runErr != nil {
			return svc.Conflict("external_unknown", "Der Zustand der Verbindung ist unklar. Prüfe den Einhängepunkt.")
		}
		if err := os.WriteFile(filepath.Join(s.config, e.ID, "mount"), []byte(id), 0600); err != nil {
			return err
		}
		if e.Kind == "usb" {
			_ = os.Remove(filepath.Join(s.config, e.ID, "ejected"))
		}
		return nil
	}
	if e.Kind == "usb" {
		return s.MountUSB(usb.Disk, mount)
	}
	return mount()
}

func (s *Service) disconnect(ctx context.Context, e Entry) error {
	online, err := s.state(e)
	if err != nil {
		return err
	}
	if online {
		cmd, err := sysexec.ExternalUnmount(e.ID)
		if err != nil {
			return err
		}
		op := sysexec.WithOp(ctx, "external.remove", func(_ context.Context, c sysexec.Cmd) error {
			ok, err := s.state(e)
			if !ok || err != nil || !cmd.Equal(c) {
				return sysexec.ErrNoPermit
			}
			return nil
		})
		if _, err = s.Run.Run(op, cmd); err != nil {
			return svc.Conflict("external_busy", "Trennen nicht möglich. Beende zuerst laufende Zugriffe.")
		}
	}
	if e.Kind == "webdav" {
		stop, err := sysexec.CloudService(e.ID, false)
		if err != nil {
			return err
		}
		if _, err = svc.Do(ctx, s.Run, "external.remove", stop); err != nil {
			return svc.Conflict("cloud_busy", "Der Cloud-Dienst konnte nicht beendet werden.")
		}
	}
	if id, err := s.mounted(e); err != nil || id != "" {
		return svc.Conflict("external_busy", "Der Speicher ist noch verbunden.")
	}
	return nil
}

func (s *Service) remove(ctx context.Context, e Entry) error {
	if err := s.disconnect(ctx, e); err != nil {
		return err
	}
	// Nur den leeren Einhängepunkt entfernen, niemals dessen Inhalt.
	if root, err := filepath.EvalSymlinks(s.mountRoot); err == nil && root == filepath.Clean(s.mountRoot) {
		_ = syscall.Rmdir(filepath.Join(root, e.ID))
	}
	return os.RemoveAll(filepath.Join(s.config, e.ID))
}

func (s *Service) Change(ctx context.Context, action, id string, i Input) error {
	if s.Disabled {
		return svc.Forbidden("external_dev", "Im Testmodus sind externe Laufwerke deaktiviert.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.entries()
	if err != nil {
		return err
	}
	switch action {
	case "connect":
		e, err := validate(i)
		if err != nil {
			return err
		}
		for _, old := range entries {
			if old.Name == e.Name {
				return svc.Conflict("external_exists", "Dieser Name wird bereits verwendet.")
			}
		}
		if e.Kind == "usb" {
			if _, err = s.volume(ctx, i.Source); err != nil {
				return err
			}
		}
		if err = s.save(ctx, i, e); err != nil {
			return err
		}
		if err = s.connect(ctx, e); err != nil {
			// Bei einem unbekannten Zustand die Konfiguration für das Trennen behalten.
			if mid, checkErr := s.mounted(e); checkErr == nil && mid == "" {
				// Insbesondere einen noch startenden WebDAV-Dienst zuerst beenden.
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
				defer cancel()
				_ = s.remove(cleanup, e)
			}
		}
		return err
	case "retry", "remove", "eject":
		for _, e := range entries {
			if e.ID == id {
				if action == "eject" {
					return s.ejectUSB(ctx, e)
				}
				if action == "retry" {
					return s.connect(ctx, e)
				}
				return s.remove(ctx, e)
			}
		}
		return svc.NotFound("external_unknown", "Diese Verbindung gibt es nicht mehr.")
	default:
		return svc.Bad("external_action", "Unbekannte Aktion.")
	}
}

func (s *Service) Reconnect(ctx context.Context, report func(string, error)) {
	if s.Disabled {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.entries()
	if err != nil {
		report("", err)
		return
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		if e.Kind == "usb" && s.stillEjected(ctx, e) {
			continue
		}
		if err := s.connect(ctx, e); err != nil {
			report(e.ID, err)
		}
	}
}

// ReconnectSyncUSB only retries previously configured USB entries at the
// exact saved paths. connect revalidates the volume ID under the disk lock.
// No unconfigured device or network connection is activated.
func (s *Service) ReconnectSyncUSB(ctx context.Context, paths []string) {
	if s.Disabled || len(paths) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.entries()
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Kind != "usb" {
			continue
		}
		for _, p := range paths {
			if p == e.Path {
				if online, err := s.state(e); err == nil && !online && !s.stillEjected(ctx, e) {
					if _, err = s.volume(ctx, e.Source); err == nil {
						_ = s.connect(ctx, e)
					}
				}
			}
		}
	}
}

// A devtmpfs node survives unmount but is recreated on USB reattachment.
// Remember it across service restarts to avoid remounting an ejected drive
// while the user is about to unplug it. An explicit retry always takes priority.
func (s *Service) deviceStamp(node string) (string, error) {
	fi, err := s.stat(node)
	if err != nil {
		return "", err
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	st := fi.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%s/%d/%d", strings.TrimSpace(string(boot)), st.Dev, st.Ino), nil
}

// EjectSyncUSB can only release a configured USB volume with the same
// identity and mount instance as at the beginning of the transfer.
func (s *Service) EjectSyncUSB(ctx context.Context, target string, mount uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	reject := svc.Conflict("sync_eject", "Das USB-Ziel konnte nicht eindeutig zugeordnet werden. Bitte manuell auswerfen.")
	if s.Disabled || mount == 0 {
		return reject
	}
	entries, err := s.entries()
	if err != nil {
		return err
	}
	targets, err := backupdest.List()
	if err != nil {
		return err
	}
	for _, t := range targets {
		if t.ID != target || t.Kind != "disk" {
			continue
		}
		if strings.HasPrefix(t.Name, sysexec.ExternalRoot+"luks-") {
			current, err := t.MountID()
			if err != nil || current != mount {
				return reject
			}
			return s.changeLUKS(ctx, strings.TrimPrefix(t.Name, sysexec.ExternalRoot), "lock", "", mount)
		}
		for _, e := range entries {
			if e.Kind != "usb" || e.Path != t.Name {
				continue
			}
			current, err := t.MountID()
			if err != nil || current != mount {
				return reject
			}
			return s.ejectUSB(ctx, e)
		}
	}
	return reject
}

func (s *Service) ejectUSB(ctx context.Context, e Entry) error {
	if e.Kind != "usb" {
		return svc.Bad("external_action", "Nur USB-Laufwerke lassen sich auswerfen.")
	}
	online, err := s.state(e)
	if err != nil {
		return err
	}
	if !online {
		return svc.Conflict("external_offline", "Das Laufwerk ist bereits getrennt.")
	}
	fi, err := s.stat(e.Path)
	if err != nil {
		return err
	}
	dev := fi.Sys().(*syscall.Stat_t).Dev
	stamp, err := s.deviceStamp(fmt.Sprintf("/dev/block/%d:%d", unix.Major(dev), unix.Minor(dev)))
	if err != nil {
		return svc.Conflict("external_disk", "Das USB-Gerät ist nicht eindeutig erkennbar.")
	}
	marker := filepath.Join(s.config, e.ID, "ejected")
	if err := os.WriteFile(marker, []byte(stamp), 0600); err != nil {
		return err
	}
	if err := s.disconnect(ctx, e); err != nil {
		_ = os.Remove(marker)
		return err
	}
	return nil
}

func (s *Service) stillEjected(ctx context.Context, e Entry) bool {
	saved, err := os.ReadFile(filepath.Join(s.config, e.ID, "ejected"))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}
	v, err := s.volume(ctx, e.Source)
	if err != nil {
		return true
	}
	stamp, err := s.deviceStamp(v.Device)
	return err != nil || stamp == string(saved)
}
