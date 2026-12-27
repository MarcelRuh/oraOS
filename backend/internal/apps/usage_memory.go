package apps

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// containerMemory ersetzt fehlende Docker-Messungen auf Systemen ohne
// Speichercontroller. Die Prozesszuordnung von cgroup v2 funktioniert auch
// dann. Nur die beiden Standardpfade und bereits von ContainerStats geprüfte
// IDs verwenden. Keine Abfrage sämtlicher Prozesse oder weiterer Docker-Aufruf.
func (s *Service) containerMemory(ctx context.Context, id string) *int64 {
	root := os.DirFS(s.hostPath("/sys/fs/cgroup"))
	for _, group := range []string{"system.slice/docker-" + id + ".scope", "docker/" + id} {
		// Beim App-Start verschwinden kurzlebige Prozesse zwischen den
		// beiden Lesezugriffen. Einmal mit der aktuellen PID-Liste neu beginnen.
		for attempt := 0; attempt < 2; attempt++ {
			seen := make(map[int]bool)
			var total int64
			started := false
			err := fs.WalkDir(root, group, func(dir string, entry fs.DirEntry, err error) error {
				if err != nil || !entry.IsDir() {
					return err
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				// Untergruppen können eigene Prozesse enthalten. cgroup.procs
				// liefert Prozess- statt Thread-IDs, gelegentlich mehrfach.
				started = true
				raw, err := fs.ReadFile(root, dir+"/cgroup.procs")
				if err != nil {
					return err
				}
				for pid := range strings.FieldsSeq(string(raw)) {
					if err := ctx.Err(); err != nil {
						return err
					}
					n, err := strconv.Atoi(pid)
					if err != nil || n <= 0 {
						return fs.ErrInvalid
					}
					if seen[n] {
						continue
					}
					seen[n] = true
					pss, err := s.processMemory(n, dir)
					if err != nil {
						return err
					}
					if pss > math.MaxInt64-total {
						return fs.ErrInvalid
					}
					total += pss
				}
				return nil
			})
			if err == nil && len(seen) > 0 {
				return &total
			}
			if !started && errors.Is(err, fs.ErrNotExist) {
				break
			}
			if attempt > 0 || ctx.Err() != nil || !(errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH)) {
				return nil
			}
		}
	}
	return nil
}

// processMemory liest den anteiligen residenten Speicher (PSS). Dadurch
// zählen gemeinsam genutzte Seiten nicht für jeden Prozess in voller Höhe.
// Das geöffnete Prozessverzeichnis und der Gruppenabgleich schützen vor
// wiederverwendeten PIDs. Bei unvollständiger Messung keine Teilsumme melden.
func (s *Service) processMemory(pid int, group string) (int64, error) {
	proc, err := os.OpenRoot(s.hostPath(filepath.Join("/proc", strconv.Itoa(pid))))
	if err != nil {
		return 0, err
	}
	defer proc.Close()
	cg, err := proc.ReadFile("cgroup")
	if err != nil {
		return 0, err
	}
	if string(cg) != "0::/"+group+"\n" {
		return 0, fs.ErrInvalid
	}
	rollup, err := proc.ReadFile("smaps_rollup")
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(string(rollup)) {
		if rest, ok := strings.CutPrefix(line, "Pss:"); ok {
			fields := strings.Fields(rest)
			if len(fields) == 2 && fields[1] == "kB" {
				kb, err := strconv.ParseUint(fields[0], 10, 53)
				if err == nil {
					return int64(kb) * 1024, nil
				}
			}
			break
		}
	}
	return 0, fs.ErrInvalid
}
