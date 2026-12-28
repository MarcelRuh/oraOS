package files

import (
	"bufio"
	"io"
	"os"
	"strings"

	"oraos/internal/backupdest"
	"oraos/internal/svc"
)

// Only inspect the local endpoint or the original TCP destination in
// conntrack. Do not retain client addresses or query any media server.
func mediaConnections(r io.Reader, nat bool) bool {
	scan := bufio.NewScanner(io.LimitReader(r, 4<<20))
	for scan.Scan() {
		f := strings.Fields(scan.Text())
		if nat {
			active := false
			for _, v := range f {
				if v == "ESTABLISHED" {
					active = true
				}
				if strings.HasPrefix(v, "dport=") {
					if active && (v == "dport=8096" || v == "dport=8920" || v == "dport=32400") {
						return true
					}
					break
				}
			}
		} else if len(f) >= 4 && f[3] == "01" {
			_, port, _ := strings.Cut(f[1], ":")
			switch port {
			case "1FA0", "22D8", "7E90":
				return true
			}
		}
	}
	return false
}
func mediaConnected() bool {
	for _, file := range []string{"tcp", "tcp6", "nf_conntrack"} {
		f, err := os.Open("/proc/net/" + file)
		if err != nil {
			continue
		}
		active := mediaConnections(f, file == "nf_conntrack")
		f.Close()
		if active {
			return true
		}
	}
	return false
}

func usbMount(id string) (uint64, error) {
	targets, err := backupdest.List()
	if err != nil {
		return 0, err
	}
	for _, t := range targets {
		if t.Kind == "disk" && t.ID == id {
			m, e := t.MountID()
			if e == nil && m != 0 {
				return m, nil
			}
		}
	}
	return 0, svc.Conflict("sync_eject", "Das USB-Ziel lässt sich nicht eindeutig erkennen.")
}
func (x *syncRun) eject() error {
	if err := x.check(); err != nil {
		return err
	}
	if x.jobs.Eject == nil || x.jobs.Eject(x.ctx, x.plan.Targets[0], x.ejectMount) != nil {
		return svc.Conflict("sync_eject", "Die Kopie wurde geprüft. Auswerfen fehlgeschlagen. Offene Zugriffe beenden und vor dem Abziehen manuell auswerfen.")
	}
	auto := false
	if x.plan.PowerSave && x.power != nil {
		_, err := x.power.WriteString("auto\n")
		auto = err == nil
	}
	x.jobs.mu.Lock()
	x.jobs.status.AutoSuspend = auto
	x.jobs.status.Ejected = true
	x.jobs.mu.Unlock()
	return nil
}
