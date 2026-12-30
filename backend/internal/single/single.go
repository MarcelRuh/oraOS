// Package single manages one ext4 disk independently of the ZFS pools.
// Its configuration lives on the OS disk, outside both /DATA and backups.
package single

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"oraos/internal/sysexec"
)

const (
	ConfigDir = "/var/lib/oraos-disk"
	root      = sysexec.SingleRoot
	Files     = root + "/Files"
	private   = root + "/.oraos"
	data      = sysexec.SingleData
	system    = "/DATA"
)

type Manager struct {
	Dir string
	mu  sync.Mutex
}

type Config struct {
	Name  string `json:"name"`
	ByID  string `json:"byId"`
	UUID  string `json:"uuid"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	Boot  string `json:"boot,omitempty"`
	// Keep state active while scheduled so even older versions bind the SSD.
	ReturnBoot string `json:"returnBoot,omitempty"`
	Returned   bool   `json:"returned,omitempty"`
}
type Capacity struct {
	Total     uint64 `json:"totalBytes"`
	Available uint64 `json:"availableBytes"`
}
type Disk struct {
	Capacity
	Name          string `json:"name"`
	ByID          string `json:"byId"`
	Path          string `json:"path"`
	Online        bool   `json:"online"`
	State         string `json:"state"`
	Error         string `json:"error,omitempty"`
	ReturnPending bool   `json:"returnPending,omitempty"`
	Returned      bool   `json:"returned,omitempty"`
}
type View struct {
	System Capacity `json:"system"`
	Disks  []Disk   `json:"disks"`
}

func (c Config) Valid() bool {
	if _, err := sysexec.ParseByID(c.ByID); err != nil || !sysexec.ValidUUID(c.UUID) {
		return false
	}
	if c.Name == "" || c.Name == "." || c.Name == ".." || strings.TrimSpace(c.Name) != c.Name || utf8.RuneCountInString(c.Name) > 48 || strings.ContainsAny(c.Name, "/\\") {
		return false
	}
	for _, r := range c.Name {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	if c.ReturnBoot != "" && (c.State != "active" || !sysexec.ValidUUID(c.ReturnBoot)) || c.Returned && c.State != "ready" {
		return false
	}
	switch c.State {
	case "pending":
		return sysexec.ValidUUID(c.Boot)
	case "ready", "active", "failed":
		return c.Boot == ""
	}
	return false
}

func (m *Manager) path() string { return filepath.Join(m.Dir, "single.json") }
func (m *Manager) read() (Config, error) {
	var c Config
	b, err := os.ReadFile(m.path())
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(b, &c); err != nil || !c.Valid() {
		return Config{}, errors.New("ungültige Konfiguration des Einzellaufwerks")
	}
	return c, nil
}

// Persist both the file and the rename before switching the bind mount.
func (m *Manager) save(c Config) error {
	if !c.Valid() {
		return errors.New("ungültiges Laufwerk")
	}
	if err := os.MkdirAll(m.Dir, 0700); err != nil {
		return err
	}
	d, err := os.Open(m.Dir)
	if err != nil {
		return err
	}
	defer d.Close()
	f, err := os.CreateTemp(m.Dir, ".disk-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(c)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), m.path())
	}
	if err == nil {
		err = d.Sync()
	}
	return err
}

func capacity(p string) (Capacity, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(p, &st); err != nil {
		return Capacity{}, err
	}
	return Capacity{st.Blocks * uint64(st.Bsize), st.Bavail * uint64(st.Bsize)}, nil
}

func realDir(p string) bool { f, err := os.Lstat(p); return err == nil && f.IsDir() }
func same(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

func (c Config) device() (uint64, bool) {
	var st unix.Stat_t
	if unix.Stat(c.ByID, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK || !same(c.ByID, "/dev/disk/by-uuid/"+c.UUID) {
		return 0, false
	}
	return st.Rdev, true
}

func (c Config) mounted() bool {
	dev, ok := c.device()
	var st unix.Stat_t
	return ok && unix.Lstat(root, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR && st.Dev == dev
}
func (c Config) online() bool {
	return c.mounted() && realDir(Files) && (c.State != "active" || realDir(system) && realDir(private) && realDir(data) && same(system, data))
}

func (m *Manager) Status() (View, error) {
	v := View{Disks: []Disk{}}
	var err error
	if v.System, err = capacity("/"); err != nil {
		return v, err
	}
	if m == nil {
		return v, nil
	}
	c, err := m.read()
	if errors.Is(err, os.ErrNotExist) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	d := Disk{
		Name: c.Name, ByID: c.ByID, Path: Files, State: c.State, Error: c.Error, Online: c.online(),
		ReturnPending: c.ReturnBoot != "", Returned: c.Returned,
	}
	if d.Online {
		d.Capacity, err = capacity(root)
	}
	v.Disks = append(v.Disks, d)
	return v, err
}

func (m *Manager) Available() error {
	if m == nil {
		return errors.New("Laufwerksverwaltung in dieser Umgebung deaktiviert")
	}
	if _, err := os.Lstat(m.path()); !errors.Is(err, os.ErrNotExist) {
		return errors.New("Ein Einzellaufwerk ist bereits eingerichtet oder die Konfiguration ist nicht lesbar.")
	}
	if err := emptyMountpoint(root); err != nil {
		return err
	}
	return nil
}

func (m *Manager) Attach(c Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.Available(); err != nil {
		return err
	}
	if err := m.save(c); err != nil {
		return err
	}
	return c.mount(12 * time.Second)
}

func bootID() (string, error) {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(b))
	if !sysexec.ValidUUID(id) {
		return "", errors.New("fehlende Startkennung")
	}
	return id, nil
}

func (m *Manager) Schedule(id, confirm string, audit func() error) error {
	return m.schedule(id, confirm, false, audit)
}

func (m *Manager) ScheduleReturn(id, confirm string, audit func() error) error {
	return m.schedule(id, confirm, true, audit)
}

func (m *Manager) schedule(id, confirm string, back bool, audit func() error) error {
	if m == nil {
		return errors.New("Keine Einzelfestplatte verfügbar.")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.read()
	if err != nil || c.ByID != id || c.Name != confirm {
		return errors.New("Laufwerk oder Bestätigung stimmt nicht überein.")
	}
	if back {
		if c.State != "active" || c.ReturnBoot != "" {
			return errors.New("Nur ein aktives Laufwerk ohne vorgemerkten Rückumzug kann zurückgezogen werden.")
		}
	} else if c.State != "ready" && c.State != "failed" {
		return errors.New("Der Umzug wurde bereits vorgemerkt oder abgeschlossen.")
	}
	if !c.online() {
		return errors.New("Das Laufwerk ist nicht eingehängt.")
	}
	boot, err := bootID()
	if err != nil {
		return errors.New("Der aktuelle Systemstart ist nicht erkennbar.")
	}
	if back {
		// The root bind is expected, but no nested mount may be skipped.
		if err = freeTree(private); err != nil {
			return err
		}
		if err = checkTree(system, true); err != nil {
			return err
		}
		c.ReturnBoot = boot
	} else {
		if err = checkSource(); err != nil {
			return err
		}
		c.State, c.Boot = "pending", boot
	}
	c.Error, c.Returned = "", false
	if err = audit(); err != nil {
		return errors.New("Der Umzug konnte nicht protokolliert werden.")
	}
	if err = m.save(c); err != nil {
		return errors.New("Umzug konnte nicht gespeichert werden.")
	}
	return nil
}
