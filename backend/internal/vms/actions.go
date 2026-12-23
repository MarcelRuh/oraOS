package vms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"oraos/internal/plans"
	"oraos/internal/svc"
	"oraos/internal/sysexec"
)

type Request struct {
	Action     string `json:"action"`
	SnapshotID string `json:"snapshotId,omitempty"`
	Token      string `json:"token,omitempty"`
	Confirm    string `json:"confirm,omitempty"`
}
type Preview struct {
	Token   string `json:"token"`
	Message string `json:"message"`
}
type preview struct {
	VM         VM
	Session    int64
	Action     string
	SnapshotID string
	Until      time.Time
}

func busy() error {
	return svc.Conflict("vm_busy", "Es läuft schon eine VM-Aktion. Versuche es gleich noch einmal.")
}

func allowed(v VM, op string) error {
	stopped := v.State == "stopped" || v.State == "failed"
	switch op {
	case "start", "delete", "snapshot-restore", "snapshot-delete":
		if stopped {
			return nil
		}
	case "eject":
		if stopped && v.ISO != "" {
			return nil
		}
	case "shutdown", "stop":
		if v.State == "running" && v.invocation != "" {
			return nil
		}
	default:
		return svc.Bad("vm_action", "Unbekannte VM-Aktion.")
	}
	return svc.Conflict("vm_state", "Diese Aktion passt nicht zum aktuellen Zustand. Aktualisiere die Liste.")
}

// Die Vorschau gehört zu genau einer Sitzung und einem Gastlauf.
// Beim Neustart von orad verfallen alle Bestätigungen.
func (s *Service) Preview(ctx context.Context, a plans.Actor, id, op string) (Preview, error) {
	return s.PreviewAction(ctx, a, id, Request{Action: op})
}

func (s *Service) PreviewAction(ctx context.Context, a plans.Actor, id string, req Request) (Preview, error) {
	op := req.Action
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Preview{}, err
	}
	v, err := s.current(ctx, id)
	if err != nil {
		return Preview{}, err
	}
	if err := s.checkSaving(id); err != nil {
		return Preview{}, err
	}
	if err := allowed(v, op); err != nil {
		return Preview{}, err
	}
	var message string
	switch op {
	case "stop":
		message = fmt.Sprintf("„%s“ wird sofort ausgeschaltet. Ungespeicherte Daten gehen verloren. Das Dateisystem kann beschädigt werden.", v.Name)
	case "snapshot-delete", "snapshot-restore":
		snap, err := s.snapshot(v, req.SnapshotID)
		if err != nil {
			return Preview{}, err
		}
		if op == "snapshot-delete" {
			message = fmt.Sprintf("Der Snapshot „%s“ von „%s“ wird endgültig gelöscht.", snap.Name, v.Name)
		} else if snap.Disk == 0 {
			return Preview{}, svc.Bad("vm_snapshot", "Dieser Snapshot ist beschädigt und kann nicht wiederhergestellt werden.")
		} else {
			message = fmt.Sprintf("„%s“ wird auf „%s“ zurückgesetzt. Die aktuelle Platte (%d GiB) wird durch die Platte im Snapshot (%d GiB) ersetzt. Änderungen seitdem gehen verloren. CPU, RAM und gegebenenfalls UEFI und TPM werden zurückgesetzt.", v.Name, snap.Name, v.Disk, snap.Disk)
		}
	case "delete":
		message = fmt.Sprintf("„%s“, die virtuelle Platte mit %d GiB und alle lokalen Snapshots werden unwiderruflich gelöscht.", v.Name, v.Disk)
		if filepath.IsAbs(v.ISO) {
			message += " Die eigene ISO in „Dateien“ bleibt erhalten."
		}
	default:
		return Preview{}, svc.Bad("vm_preview", "Für diese Aktion gibt es keine Vorschau.")
	}
	now := time.Now()
	for k, p := range s.previews {
		if !p.Until.After(now) || p.Session == a.SessionID && p.VM.ID == id {
			delete(s.previews, k)
		}
	}
	token := randomID(24)
	s.previews[token] = preview{v, a.SessionID, op, req.SnapshotID, now.Add(5 * time.Minute)}
	return Preview{Token: token, Message: message}, nil
}

func (s *Service) Action(ctx context.Context, a plans.Actor, id string, r Request) error {
	if r.Action == "snapshot-restore" || r.Action == "snapshot-delete" {
		return s.changeSnapshot(ctx, a, id, r)
	}
	return s.action(ctx, a, id, r, false)
}

func (s *Service) action(ctx context.Context, a plans.Actor, id string, r Request, auto bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	v, err := s.current(ctx, id)
	if err != nil {
		return err
	}
	if err := s.checkSaving(id); err != nil {
		return err
	}
	if auto {
		expected, ok := s.pending[id]
		delete(s.pending, id)
		if !ok || !v.Autostart || expected != v.Config || (v.State != "stopped" && v.State != "failed") {
			return nil
		}
	}
	if err := allowed(v, r.Action); err != nil {
		return err
	}
	plan := ""
	if r.Action == "delete" || r.Action == "stop" {
		if err := s.confirm(a, v, r); err != nil {
			return err
		}
		plan = "vm-" + randomID(12)
	}
	s.invalidate(id)
	// Nach Übernahme unabhängig von einem Verbindungsabbruch abschließen.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 35*time.Second)
	defer cancel()
	op := r.Action
	if auto {
		op = "autostart"
	}
	return s.audit(ctx, a, v, op, plan, func() error {
		switch r.Action {
		case "start":
			return s.start(ctx, v)
		case "stop":
			cmd, err := sysexec.VMCommand(id, "stop")
			if err != nil {
				return err
			}
			p := sysexec.Permit{PlanID: plan, Check: svc.Exactly(cmd)}
			_, err = s.run.Run(sysexec.WithPermit(ctx, p), cmd)
			return svc.Failed("Die Maschine konnte nicht ausgeschaltet werden.", err)
		case "shutdown":
			if err := s.qmp(ctx, id, "system_powerdown"); err != nil {
				return svc.Internal("Das Signal zum Herunterfahren konnte nicht gesendet werden.", err)
			}
			return nil
		case "eject":
			return s.eject(v)
		case "delete":
			return s.remove(id)
		}
		return svc.Bad("vm_action", "Unbekannte VM-Aktion.")
	})
}

// Beide Helfer werden unter mu aufgerufen.
func (s *Service) confirm(a plans.Actor, v VM, r Request) error {
	p, ok := s.previews[r.Token]
	if !ok || p.Session != a.SessionID || p.VM != v || p.Action != r.Action || p.SnapshotID != r.SnapshotID || !p.Until.After(time.Now()) || r.Confirm != v.Name {
		return svc.Conflict("vm_preview", "Die Bestätigung stimmt nicht mehr. Prüfe die Aktion erneut.")
	}
	return nil
}

func (s *Service) invalidate(id string) {
	delete(s.pending, id)
	for k, p := range s.previews {
		if p.VM.ID == id {
			delete(s.previews, k)
		}
	}
}

func (s *Service) start(ctx context.Context, v VM) error {
	h := s.probe()
	if err := v.Config.validate(h); err != nil {
		return err
	}
	if err := s.checkPower(); err != nil {
		return err
	}
	guests, err := s.inventory()
	if err != nil {
		return err
	}
	s.states(ctx, guests)
	if err := checkRAM(guests, v.Memory, h.MaxMemory, guestAnon, memoryMiB); err != nil {
		return err
	}
	dir := filepath.Join(s.dir, v.ID)
	disk, err := os.Lstat(filepath.Join(dir, "disk.raw"))
	if err != nil || !disk.Mode().IsRegular() || disk.Size() != int64(v.Disk)*gib {
		return svc.Conflict("vm_disk", "Die virtuelle Platte fehlt oder hat nicht die erwartete Größe.")
	}
	if err := grantDisk(dir, "disk.raw", 0660); err != nil {
		return err
	}
	if v.ISO != "" {
		iso, err := os.Lstat(filepath.Join(dir, "boot.iso"))
		if err != nil || !iso.Mode().IsRegular() {
			return svc.Conflict("vm_iso", "Die ISO-Kopie fehlt. Zum Start von der Platte wirf die ISO aus.")
		}
		if err := grantDisk(dir, "boot.iso", 0640); err != nil {
			return err
		}
	}
	if v.Template == "windows11" {
		for _, name := range []string{"uefi.fd", "tpm.bin"} {
			info, err := os.Lstat(filepath.Join(dir, name))
			if err != nil || !info.Mode().IsRegular() || (name == "uefi.fd" && info.Size() == 0) {
				return svc.Conflict("vm_firmware", "Der UEFI- oder TPM-Speicher fehlt. Stelle ihn aus einer Sicherung dieser VM wieder her.")
			}
			if err := grantDisk(dir, name, 0660); err != nil {
				return err
			}
		}
	}
	devices, err := s.prepareDevices(ctx, v, h)
	if err != nil {
		return err
	}
	if err := save(dir, "hardware", []byte(v.hardware(h.KVM, devices))); err != nil {
		return err
	}
	if err := s.startLimits(ctx, v); err != nil {
		return err
	}
	cmd, err := sysexec.VMCommand(v.ID, "start")
	if err != nil {
		return err
	}
	if _, err := svc.Do(ctx, s.run, "vm.start", cmd); err != nil {
		return svc.Failed("Der VM-Dienst konnte nicht starten.", err)
	}
	// Type=exec bestätigt nur das Programm. QEMU kann z. B. beim Öffnen
	// des Abbilds noch scheitern. Die Antwort des Monitors abwarten.
	wait, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for {
		if err := s.qmp(wait, v.ID, "query-status"); err == nil {
			return nil
		}
		current, err := s.current(wait, v.ID)
		if err == nil && current.State != "running" && current.State != "starting" {
			return svc.Conflict("vm_start", "QEMU wurde beendet. Prüfe das Protokoll des VM-Dienstes.")
		}
		select {
		case <-wait.Done():
			return svc.Unavailable("vm_start", "Der Start ist noch nicht bestätigt. Aktualisiere den Zustand.", wait.Err())
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func socket(id, kind string) string { return "/run/oraos-vm-" + id + "/" + kind }

// Nur feste Monitorbefehle senden. Asynchrone Ereignisse sind keine Antworten.
func (s *Service) qmp(ctx context.Context, id, op string) error {
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", socket(id, "qmp"))
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	dec := json.NewDecoder(io.LimitReader(c, 64<<10))
	var greeting map[string]json.RawMessage
	if err := dec.Decode(&greeting); err != nil {
		return err
	}
	if greeting["QMP"] == nil {
		return errors.New("QMP-Begrüßung fehlt")
	}
	for _, cmd := range []string{"qmp_capabilities", op} {
		if err := json.NewEncoder(c).Encode(map[string]string{"execute": cmd}); err != nil {
			return err
		}
		for {
			var msg map[string]json.RawMessage
			if err := dec.Decode(&msg); err != nil {
				return err
			}
			if msg["error"] != nil {
				return fmt.Errorf("QMP: %s", msg["error"])
			}
			if msg["return"] != nil {
				break
			}
		}
	}
	return nil
}

func (s *Service) Console(ctx context.Context, a plans.Actor, id string) (net.Conn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.current(ctx, id)
	if err != nil {
		return nil, err
	}
	if v.State != "running" {
		return nil, svc.Conflict("vm_state", "Die Maschine läuft nicht.")
	}
	conn, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket(id, "vnc"))
	if err != nil {
		return nil, svc.Unavailable("vm_console", "Die Konsole ist noch nicht erreichbar.", err)
	}
	if err := svc.Audit(ctx, s.store, nil, a, "vm.console", "opened", map[string]string{"id": id}); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}
