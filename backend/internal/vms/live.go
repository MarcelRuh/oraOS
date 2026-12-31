package vms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"oraos/internal/svc"
)

// Sicherung im laufenden Betrieb: QEMU selbst kopiert den Plattenstand eines
// einzigen Augenblicks (blockdev-backup, sync=full). Schreibt der Gast danach
// in einen noch nicht kopierten Bereich, sichert QEMU zuerst den alten Inhalt.
// oraOS liest die Platte einer laufenden VM nie selbst.
//
// Das Ziel öffnet orad und reicht es als Deskriptor über den Monitor weiter.
// Der VM-Dienst braucht dafür keinen Zugriff auf weitere Ordner. Der Platz ist
// vorher vollständig belegt, denn ein volles Ziel würde als Schreibfehler
// beim Gast ankommen.
//
// Der Stand entspricht dem nach einem Stromausfall. Dienste im Gast werden
// nicht angehalten, dafür fehlt ein Gastagent.

const (
	liveMark    = "oraos-backup-" // eigene Aufträge und Laufwerksknoten in QEMU
	livePoll    = 400 * time.Millisecond
	liveSilence = 30 * time.Second // so lange darf der Monitor schweigen
	liveTries   = 3
	tpmLimit    = 4 << 20
	tpmSettle   = 50 * time.Millisecond
)

// monitor ist eine kurze QMP-Verbindung. QEMU bedient immer nur eine, deshalb
// bleibt sie nie während der ganzen Kopie offen.
type monitor struct {
	c   *net.UnixConn
	dec *json.Decoder
}

type monitorError struct {
	Class string `json:"class"`
	Desc  string `json:"desc"`
}

func (e *monitorError) Error() string { return "QMP: " + e.Desc }

func dialMonitor(ctx context.Context, path string) (*monitor, error) {
	c, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	m := &monitor{c: c.(*net.UnixConn), dec: json.NewDecoder(io.LimitReader(c, 4<<20))}
	var hello map[string]json.RawMessage
	if err = m.dec.Decode(&hello); err == nil && hello["QMP"] == nil {
		err = errors.New("QMP-Begrüßung fehlt")
	}
	if err == nil {
		err = m.do("qmp_capabilities", nil, nil)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return m, nil
}

func (m *monitor) do(cmd string, args, out any, fds ...int) error {
	msg := map[string]any{"execute": cmd}
	if args != nil {
		msg["arguments"] = args
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	var oob []byte
	if len(fds) > 0 {
		oob = unix.UnixRights(fds...)
	}
	if _, _, err := m.c.WriteMsgUnix(b, oob, nil); err != nil {
		return err
	}
	for {
		var in struct {
			Return json.RawMessage `json:"return"`
			Error  *monitorError   `json:"error"`
		}
		if err := m.dec.Decode(&in); err != nil {
			return err
		}
		switch {
		case in.Error != nil:
			return in.Error
		case in.Return == nil: // Ereignis
		case out != nil:
			return json.Unmarshal(in.Return, out)
		default:
			return nil
		}
	}
}

func (m *monitor) Close() { m.c.Close() }

type args map[string]any

// drives nennt die Knoten der eingehängten Dateien. Nur QEMU kennt sie.
func (m *monitor) drives() (map[string]string, error) {
	var list []struct {
		Inserted *struct {
			File string `json:"file"`
			Node string `json:"node-name"`
		} `json:"inserted"`
	}
	if err := m.do("query-block", nil, &list); err != nil {
		return nil, err
	}
	nodes := map[string]string{}
	for _, d := range list {
		if d.Inserted != nil {
			nodes[d.Inserted.File] = d.Inserted.Node
		}
	}
	return nodes, nil
}

type liveState struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

func (m *monitor) jobs() ([]liveState, error) {
	var all, own []liveState
	if err := m.do("query-jobs", nil, &all); err != nil {
		return nil, err
	}
	for _, j := range all {
		if strings.HasPrefix(j.ID, liveMark) {
			own = append(own, j)
		}
	}
	return own, nil
}

// clear räumt eigene Aufträge und Ziele ab, auch die eines früheren, mitten in
// der Sicherung beendeten orad. false: Ein Auftrag läuft noch aus.
func (m *monitor) clear() (bool, error) {
	jobs, err := m.jobs()
	if err != nil {
		return false, err
	}
	for _, j := range jobs {
		cmd := "job-cancel"
		if j.Status == "concluded" {
			cmd = "job-dismiss"
		}
		// Ein Auftrag derselben Gruppe kann schon mit abgebrochen worden sein.
		var refused *monitorError
		if err := m.do(cmd, args{"id": j.ID}, nil); err != nil && !errors.As(err, &refused) {
			return false, err
		}
	}
	if jobs, err = m.jobs(); err != nil || len(jobs) > 0 {
		return false, err
	}
	var nodes []struct {
		Node string `json:"node-name"`
	}
	if err := m.do("query-named-block-nodes", args{"flat": true}, &nodes); err != nil {
		return false, err
	}
	for _, n := range nodes {
		if strings.HasPrefix(n.Node, liveMark) {
			if err := m.do("blockdev-del", args{"node-name": n.Node}, nil); err != nil {
				return false, err
			}
		}
	}
	var sets []struct {
		ID  int `json:"fdset-id"`
		FDs []struct {
			Opaque string `json:"opaque"`
		} `json:"fds"`
	}
	if err := m.do("query-fdsets", nil, &sets); err != nil {
		return false, err
	}
	for _, set := range sets {
		if len(set.FDs) > 0 && set.FDs[0].Opaque == liveMark {
			if err := m.do("remove-fd", args{"fdset-id": set.ID}, nil); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

// releaseLive nimmt QEMU alle Ziele wieder ab. Sonst hielte die VM den Platz
// einer gelöschten Kopie bis zum Ausschalten belegt.
func releaseLive(ctx context.Context, sock string) error {
	ctx, cancel := context.WithTimeout(ctx, liveSilence)
	defer cancel()
	for {
		m, err := dialMonitor(ctx, sock)
		done := false
		if err == nil {
			done, err = m.clear()
			m.Close()
		}
		if done || errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ECONNREFUSED) {
			return nil // aufgeräumt oder QEMU läuft nicht mehr
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(livePoll / 2):
		}
	}
}

type liveFile struct {
	source string   // Pfad aus Sicht von QEMU
	target *os.File // fertig belegt, so groß wie die Quelle
}

// startLive beginnt alle Kopien im selben Augenblick.
func startLive(ctx context.Context, sock string, list []liveFile) error {
	m, err := dialMonitor(ctx, sock)
	if err != nil {
		return err
	}
	defer m.Close()
	nodes, err := m.drives()
	if err != nil {
		return err
	}
	var actions []args
	for i, f := range list {
		node := nodes[f.source]
		if node == "" {
			return fmt.Errorf("QEMU kennt %s nicht", filepath.Base(f.source))
		}
		var set struct {
			ID int `json:"fdset-id"`
		}
		if err := m.do("add-fd", args{"opaque": liveMark}, &set, int(f.target.Fd())); err != nil {
			return err
		}
		name := liveMark + strconv.Itoa(i)
		if err := m.do("blockdev-add", args{
			"driver": "file", "node-name": name, "filename": "/dev/fdset/" + strconv.Itoa(set.ID),
		}, nil); err != nil {
			return err
		}
		actions = append(actions, args{"type": "blockdev-backup", "data": args{
			"job-id": name, "device": node, "target": name, "sync": "full", "auto-dismiss": false,
		}})
	}
	return m.do("transaction", args{"actions": actions, "properties": args{"completion-mode": "grouped"}}, nil)
}

var errLiveGone = errors.New("die Sicherung ist in QEMU nicht mehr vorhanden")

// waitLive wartet, bis alle Kopien vollständig sind. alive prüft bei einem
// schweigenden Monitor, ob die VM noch dieselbe ist.
func waitLive(ctx context.Context, sock string, count int, alive func() error) error {
	heard := time.Now()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(livePoll):
		}
		var jobs []liveState
		m, err := dialMonitor(ctx, sock)
		if err == nil {
			jobs, err = m.jobs()
			m.Close()
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if e := alive(); e != nil {
				return e
			}
			if time.Since(heard) > liveSilence {
				return err
			}
			continue
		}
		heard = time.Now()
		done := 0
		for _, j := range jobs {
			if j.Error != "" {
				return errors.New("QEMU: " + j.Error)
			}
			if j.Status == "concluded" {
				done++
			}
		}
		if len(jobs) != count {
			return errLiveGone
		}
		if done == count {
			return nil
		}
	}
}

// liveCopy legt den Stand einer laufenden VM in einen eigenen Ordner neben den
// VMs. Der Name passt zu cleanupInterrupted, ein Absturz hinterlässt nichts.
func (s *Service) liveCopy(ctx context.Context, v VM) (string, error) {
	dir := filepath.Join(s.dir, v.ID)
	names := []string{"disk.raw"}
	if v.Template == "windows11" {
		names = append(names, "uefi.fd")
	}
	sizes, need := map[string]int64{}, uint64(reserve)
	for _, name := range names {
		fi, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			return "", err
		}
		if !fi.Mode().IsRegular() || fi.Size() == 0 {
			return "", svc.Conflict("vm_disk", "Die virtuelle Platte fehlt oder hat nicht die erwartete Größe.")
		}
		sizes[name] = fi.Size()
		need += uint64(fi.Size())
	}
	sock := s.monitor(v.ID)
	// Reste einer abgebrochenen Sicherung belegen womöglich noch Platz.
	if err := releaseLive(ctx, sock); err != nil {
		return "", liveErr(err)
	}
	root, free, err := s.storage(v.Storage, s.probe().Free, false)
	if err != nil {
		return "", err
	}
	if free < need {
		return "", svc.Conflict("vm_live_space", fmt.Sprintf("Eine laufende VM braucht beim Sichern vorübergehend %d GiB freien VM-Speicher, frei sind %d GiB. Schaffe Platz oder fahre die VM zum Sichern herunter.", (need+gib-1)/gib, free/gib))
	}
	stage, err := os.MkdirTemp(root, ".create-")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		// Auch nach einem Abbruch darf kein Auftrag in der VM zurückbleiben.
		if e := releaseLive(context.WithoutCancel(ctx), sock); e != nil {
			slog.Warn("Live-Sicherung in QEMU nicht aufgeräumt", "id", v.ID, "err", e)
		}
		if !keep {
			os.RemoveAll(stage)
		}
	}()
	var list []liveFile
	for _, name := range names {
		path := filepath.Join(stage, name)
		if err := allocate(path, sizes[name]); err != nil {
			return "", err
		}
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			return "", err
		}
		defer f.Close()
		list = append(list, liveFile{source: filepath.Join(filepath.Dir(sock), name), target: f})
	}
	if v.ISO != "" {
		if err := os.Link(filepath.Join(dir, "boot.iso"), filepath.Join(stage, "boot.iso")); err != nil {
			return "", err
		}
	}
	if err := s.startConsistent(ctx, v, sock, stage, list); err != nil {
		return "", s.liveFailed(ctx, v, err)
	}
	if err := waitLive(ctx, sock, len(list), func() error { return s.sameRun(ctx, v) }); err != nil {
		return "", s.liveFailed(ctx, v, err)
	}
	keep = true
	return stage, nil
}

// startConsistent achtet darauf, dass der TPM-Speicher zum Plattenstand passt.
// Er gehört nicht QEMU und lässt sich deshalb nicht im selben Schritt sichern:
// Hat er sich um den Beginn herum geändert, beginnt die Kopie neu.
func (s *Service) startConsistent(ctx context.Context, v VM, sock, stage string, list []liveFile) error {
	if v.Template != "windows11" {
		return startLive(ctx, sock, list)
	}
	path := filepath.Join(s.dir, v.ID, "tpm.bin")
	for range liveTries {
		before, err := readTPM(path)
		if err != nil {
			return err
		}
		if err := startLive(ctx, sock, list); err != nil {
			return err
		}
		// Der zweite Blick erkennt einen Schreibvorgang, der gerade erst lief.
		same := true
		for range 2 {
			after, err := readTPM(path)
			if err != nil {
				return err
			}
			same = same && before.time.Equal(after.time) && bytes.Equal(before.data, after.data)
			time.Sleep(tpmSettle)
		}
		if same {
			return save(stage, "tpm.bin", before.data)
		}
		if err := releaseLive(ctx, sock); err != nil {
			return err
		}
	}
	return svc.Conflict("vm_live_tpm", "Der TPM-Speicher der VM ändert sich gerade laufend. Versuche es später noch einmal oder fahre die VM zum Sichern herunter.")
}

type tpmState struct {
	data []byte
	time time.Time
}

func readTPM(path string) (tpmState, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return tpmState{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return tpmState{}, err
	}
	b, err := io.ReadAll(io.LimitReader(f, tpmLimit+1))
	if err == nil && len(b) > tpmLimit {
		err = errors.New("TPM-Speicher hat eine unerwartete Größe")
	}
	return tpmState{b, fi.ModTime()}, err
}

func (s *Service) sameRun(ctx context.Context, v VM) error {
	now, err := s.current(ctx, v.ID)
	if err != nil {
		return err
	}
	if now.State != "running" || now.invocation != v.invocation {
		return svc.Conflict("vm_changed", "Die VM wurde während der Sicherung beendet. Die unvollständige Sicherung wurde verworfen.")
	}
	return nil
}

func (s *Service) liveFailed(ctx context.Context, v VM, err error) error {
	if ctx.Err() == nil {
		if e := s.sameRun(ctx, v); e != nil {
			return e
		}
	}
	return liveErr(err)
}

func liveErr(err error) error {
	var known *svc.Error
	if errors.As(err, &known) || errors.Is(err, context.Canceled) {
		return err
	}
	return svc.Unavailable("vm_live", "QEMU konnte die laufende VM nicht sichern. Die VM läuft weiter. Versuche es später noch einmal oder fahre sie zum Sichern herunter.", err)
}

// releaseAllLive räumt nach einem Neustart von orad auf: Eine angefangene Kopie
// ist dann schon gelöscht, belegt über QEMU aber weiter Platz.
func (s *Service) releaseAllLive(ctx context.Context) {
	if !s.create.TryLock() {
		return
	}
	defer s.create.Unlock()
	list, err := s.inventory()
	if err != nil {
		return
	}
	for _, v := range list {
		if _, err := os.Lstat(s.monitor(v.ID)); err != nil {
			continue
		}
		if err := releaseLive(ctx, s.monitor(v.ID)); err != nil {
			slog.Warn("Alte Live-Sicherung nicht aufgeräumt", "id", v.ID, "err", err)
		}
	}
}
