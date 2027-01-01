package files

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path"
	"time"

	"golang.org/x/sys/unix"
	"oraos/internal/svc"
)

type syncProof struct {
	stamp int64
	count int
	hash  string
}

// Reservoir sampling keeps memory independent of the number of files.
type drillSample struct {
	all   bool
	names []string
	seen  int
}

func (d *drillSample) consider(name string) {
	d.seen++
	if d.all || len(d.names) < 3 {
		d.names = append(d.names, name)
	} else if n := rand.IntN(d.seen); n < 3 {
		d.names[n] = name
	}
}
func (x *syncRun) runSample(r *syncRoot, t syncTree, d drillSample) (syncProof, error) {
	for _, name := range d.names {
		x.current(name)
		if err := x.trial(r, name, t[name]); err != nil {
			if x.ctx.Err() != nil {
				return syncProof{}, x.ctx.Err()
			}
			return syncProof{}, svc.Conflict("sync_trial", "Probewiederherstellung fehlgeschlagen. Sicherungsplatte, freien temporären Speicher und Dateiinhalte prüfen.")
		}
	}
	return syncProof{stamp: time.Now().Unix(), count: len(d.names)}, nil
}

func (x *syncRun) prove(c syncSettings) (*manifest, error) {
	proofs := map[string]syncProof{}
	if c.Plan.Drill {
		for i, target := range c.Plan.Targets {
			d := drillSample{all: c.Plan.FullDrill}
			// Only test copies of the source, not unrelated old target files.
			for name, e := range x.trees[i+1] {
				if e.kind == "file" && x.trees[0][name].hash == e.hash {
					d.consider(name)
				}
			}
			proof, err := x.runSample(x.roots[i+1], x.trees[0], d)
			if err != nil {
				return nil, err
			}
			proofs[target] = proof
		}
	}
	m, err := x.snapshot()
	if err != nil {
		return nil, err
	}
	if c.Plan.FullDrill && c.Plan.Permissions {
		if err = x.trialPermissions(m); err != nil {
			return nil, err
		}
	}
	if c.Plan.Portable {
		for i, t := range c.Plan.Targets {
			r := x.roots[i+1]
			if !r.external || r.network {
				return nil, syncChanged()
			}
			if err = x.check(); err != nil {
				return nil, err
			}
			if err = m.publish(x.ctx, r); err != nil {
				return nil, err
			}
			p := proofs[t]
			p.hash = m.digest
			proofs[t] = p
		}
	}
	if err = x.revalidate(c.Plan); err != nil {
		return nil, err
	}
	x.jobs.mu.Lock()
	x.jobs.status.proofs = proofs
	x.jobs.mu.Unlock()
	return m, nil
}

// Reopen the destination, never the source fileRef inherited during apply.
// Unlink immediately and reuse 16 MiB of private scratch space for large files.
func (x *syncRun) trial(r *syncRoot, name string, want syncEntry) error {
	release, err := x.reserve(r)
	if err != nil {
		return err
	}
	defer release()
	dir, err := syncDir(r.dir, path.Dir(name), false)
	if err != nil {
		return err
	}
	defer dir.Close()
	base := path.Base(name)
	var st unix.Stat_t
	if realDir(dir, "") != path.Join(r.host, path.Dir(name)) || unix.Fstatat(int(dir.Fd()), base, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size != want.size || st.Dev != devOf(dir) {
		return syncChanged()
	}
	f, err := os.CreateTemp("", "oraos-trial-*")
	if err != nil {
		return err
	}
	defer f.Close()
	if err = os.Remove(f.Name()); err != nil {
		return err
	}
	h := sha256.New()
	if x.trialBuf == nil {
		x.trialBuf = make([]byte, syncBufferSize)
	}
	w := &trialWriter{ctx: x.ctx, tmp: f, digest: h, buf: x.trialBuf}
	if err = ref(base, st).copyBuffered(x.ctx, dir, syncWriter{x, w, false}, x.buffer()); err != nil {
		return err
	}
	if err = w.verify(); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != want.hash {
		return syncChanged()
	}
	return nil
}

type trialWriter struct {
	buf    []byte
	ctx    context.Context
	tmp    *os.File
	digest io.Writer
	used   int64
}

func (w *trialWriter) Write(b []byte) (int, error) {
	if w.used+int64(len(b)) > 16<<20 {
		if err := w.verify(); err != nil {
			return 0, err
		}
	}
	n, err := w.tmp.WriteAt(b, w.used)
	w.used += int64(n)
	return n, err
}
func (w *trialWriter) verify() error {
	if err := w.tmp.Sync(); err != nil {
		return err
	}
	err := copyExact(w.digest, svc.ContextReader(w.ctx, io.NewSectionReader(w.tmp, 0, w.used)), w.used, w.buf)
	w.used = 0
	return err
}

// Exercise the same ownership and ACL operations used by recovery. Keep
// both empty test objects behind a private parent, never use catalog paths.
// Stream the manifest so large ACL sets need no second in-memory index.
func (x *syncRun) trialPermissions(m *manifest) error {
	parent, err := os.MkdirTemp("", "oraos-rights-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(parent)
	f, err := os.CreateTemp(parent, "file-")
	if err != nil {
		return err
	}
	defer f.Close()
	dir, err := os.MkdirTemp(parent, "dir-")
	if err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	accounts := accountCache{}
	last := ""
	return m.scanRows(x.ctx, func(file inventoryFile) error {
		if last != file.name {
			return permissionsMissing()
		}
		return nil
	}, func(name string, p *filePermissions) error {
		if err := x.check(); err != nil {
			return err
		}
		last = name
		x.current(name)
		if accounts.check(p, false) != "" {
			return svc.Conflict("sync_trial_accounts", "Probewiederherstellung fehlgeschlagen. Gesicherte Benutzer- und Gruppenzuordnungen prüfen.")
		}
		fd := int(f.Fd())
		if p.Directory {
			fd = int(d.Fd())
		}
		if err := p.apply(fd); err != nil || !p.matchesFD(fd) {
			return svc.Conflict("sync_trial_permissions", "Die Probe konnte die gesicherten Rechte im temporären Ordner nicht wiederherstellen. Besitzer, Gruppen und ACL-Unterstützung prüfen.")
		}
		return nil
	})
}
