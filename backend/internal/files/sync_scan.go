package files

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"oraos/internal/svc"
)

type syncRun struct {
	transferBuf         []byte
	trialBuf            []byte
	checkpoint          *rescueCheckpoint
	inspectedBytes      int64
	power               *os.File
	fullKey             string
	release             func()
	slots               map[string]bool
	sample              loadSample
	devices             map[string]bool
	autoLimit           int
	ctx                 context.Context
	jobs                *SyncJobs
	roots               syncRoots
	trees               []syncTree
	count               int
	written             map[int]bool
	weight, budget      int64
	plan                SyncPlan
	restarting, preview bool
	hits                int
	runID               string
	log                 []SyncRecord
	sequence            int
	pacing              time.Time
	conflicts           bool
	ejectMount          uint64
	streamUntil         time.Time
	streaming           bool
}

const syncBufferSize = 128 << 10

// Transfers within a run are sequential. Keep scratch space per job, never
// across jobs. A trial may read back while the source block is still in use.
func (x *syncRun) buffer() []byte {
	if x.transferBuf == nil {
		x.transferBuf = make([]byte, syncBufferSize)
	}
	return x.transferBuf
}

func syncChanged() error {
	return svc.Conflict("sync_changed", "Quelle oder Ziel wurde geändert. Bitte neu prüfen.")
}
func (x *syncRun) current(name string) {
	j := x.jobs
	j.mu.Lock()
	j.status.Current = name
	j.mu.Unlock()
}

type syncWriter struct {
	run      *syncRun
	out      io.Writer
	progress bool
}

func (w syncWriter) Write(p []byte) (int, error) {
	if e := w.run.check(); e != nil {
		return 0, e
	}
	if !w.run.plan.FixedSpeed || w.progress || w.run.plan.StreamMiB > 0 || w.run.preview && w.run.plan.LimitMiB > 0 {
		if err := w.run.throttleChunk(len(p), w.progress || w.run.preview || w.run.plan.StreamMiB > 0); err != nil {
			return 0, err
		}
	}
	n, e := w.out.Write(p)
	if w.progress {
		w.run.jobs.advance(int64(n))
	} else if w.run.checkpoint != nil {
		w.run.inspectedBytes += int64(n)
	}
	return n, e
}

// Reserve room for the trees, sorted paths, operations and GC. On a
// smaller Pi, stop before a large plan exhausts all available memory.
func scanBudget(raw string, targets int) int64 {
	const ceiling = 640 << 20
	for line := range strings.SplitSeq(raw, "\n") {
		if strings.HasPrefix(line, "MemAvailable:") {
			fields := strings.Fields(line)
			if len(fields) != 3 || fields[2] != "kB" {
				break
			}
			kb, err := strconv.ParseInt(fields[1], 10, 48)
			if err == nil && kb > 0 {
				return min(ceiling, max(1, kb*1024/(4+int64(max(0, targets-1)))))
			}
		}
	}
	return ceiling
}

func (x *syncRun) scan(i int) (syncTree, error) {
	if x.budget == 0 {
		data, _ := os.ReadFile("/proc/meminfo")
		x.budget = scanBudget(string(data), len(x.plan.Targets))
	}
	t := syncTree{}
	r := x.roots[i]
	if r.missing {
		return t, nil
	}
	release, err := x.reserve(r)
	if err != nil {
		return nil, err
	}
	defer release()
	d, err := syncDir(r.dir, ".", false)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	err = x.walk(r, d, "", t)
	return t, err
}

func (x *syncRun) walk(root *syncRoot, d *os.File, rel string, t syncTree) error {
	if strings.Count(rel, "/") > 128 {
		return svc.Bad("too_deep", "Der Ordner ist zu tief verschachtelt.")
	}
	var before, after unix.Stat_t
	fd := int(d.Fd())
	if err := unix.Fstat(fd, &before); err != nil {
		return err
	}
	for {
		if err := x.check(); err != nil {
			return err
		}
		names, err := d.Readdirnames(256)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		for _, name := range names {
			if reserved(name) || name == ".zfs" || temporaryEntry(name) {
				continue
			}
			sub := path.Join(rel, name)
			x.count++
			x.weight += int64(len(sub)) + 256
			if x.weight > x.budget && x.budget < 640<<20 {
				return svc.Conflict("sync_memory", "Für diesen Abgleich ist zu wenig Arbeitsspeicher verfügbar. Andere Apps schließen oder kleinere Teilordner auswählen.")
			}
			if x.count > 2000000 || x.weight > x.budget || len(sub) >= 4096 || !utf8.ValidString(sub) {
				return svc.Bad("sync_size", "Bitte kleinere Teilordner auswählen und Dateinamen prüfen (maximal 2 Millionen Einträge und begrenzte Pfadlänge je Abgleich).")
			}
			if err = x.check(); err != nil {
				return err
			}
			if x.excluded(name, sub) {
				t[sub] = syncEntry{kind: "excluded"}
				continue
			}
			var st unix.Stat_t
			if err = unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return err
			}
			e := syncEntry{fileRef: ref(sub, st), ctime: st.Ctim}
			switch st.Mode & unix.S_IFMT {
			case unix.S_IFDIR:
				e.kind = "dir"
				child, err := syncDir(d, name, root.nested[path.Join(root.host, sub)])
				if err != nil {
					return err
				}
				err = x.walk(root, child, sub, t)
				child.Close()
				if err != nil {
					return err
				}
			case unix.S_IFREG:
				if st.Dev != before.Dev {
					return syncChanged()
				}
				x.current(sub)
				e.kind = "file"
				if hash, ok := x.cached(root, e); ok {
					e.hash, e.profile = hash.hash, hash.profile
					t[sub] = e
					continue
				}
				h := sha256.New()
				sample := &syncSample{Writer: h}
				if err = ref(name, st).copyBuffered(x.ctx, d, syncWriter{x, sample, false}, x.buffer()); err != nil {
					return err
				}
				e.hash = fmt.Sprintf("%x", h.Sum(nil))
				e.profile = contentProfile(sample.data)
				x.remember(root, e)
			default:
				// Keep an explicit blocker, so a link replacing a source file can
				// never turn into a request to delete its counterpart.
				e.kind = "blocked"
			}
			t[sub] = e
		}
	}
	if err := unix.Fstat(fd, &after); err != nil {
		return err
	}
	if before.Mtim != after.Mtim || before.Ctim != after.Ctim {
		return syncChanged()
	}
	return nil
}
