package files

import (
	"context"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

// Two concurrent transfers leave room for an interactive request during
// backup. Acquire the whole set atomically so A→B and B→A cannot deadlock.
const diskParallelism = 2

type transferGate struct {
	mu      sync.Mutex
	active  map[string]int
	changed chan struct{}
}

func (g *transferGate) acquire(ctx context.Context, keys map[string]bool) (func(), error) {
	for {
		g.mu.Lock()
		if err := ctx.Err(); err != nil {
			g.mu.Unlock()
			return nil, err
		}
		if g.active == nil {
			g.active = map[string]int{}
			g.changed = make(chan struct{})
		}
		full := false
		for k := range keys {
			if g.active[k] >= diskParallelism {
				full = true
				break
			}
		}
		if !full {
			for k := range keys {
				g.active[k]++
			}
			g.mu.Unlock()
			return func() {
				g.mu.Lock()
				defer g.mu.Unlock()
				for k := range keys {
					g.active[k]--
					if g.active[k] == 0 {
						delete(g.active, k)
					}
				}
				close(g.changed)
				g.changed = make(chan struct{})
			}, nil
		}
		wait := g.changed
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wait:
		}
	}
}

func (s *Service) transferKeys(ctx context.Context, f *os.File) map[string]bool {
	dev := devOf(f)
	keys := backingDisks(dev)
	var st unix.Statfs_t
	if unix.Fstatfs(int(f.Fd()), &st) == nil && st.Type == 0x2fc12fc1 {
		for _, member := range s.poolDevices(ctx)[devPair(dev)] {
			for k := range backingDisks(member) {
				keys[k] = true
			}
		}
	}
	return keys
}

// Transfer reserves slots for an upload, download or archive operation.
func (s *Service) Transfer(ctx context.Context, files ...*os.File) (func(), error) {
	keys := map[string]bool{}
	for _, f := range files {
		for k := range s.transferKeys(ctx, f) {
			keys[k] = true
		}
	}
	return s.transfers.acquire(ctx, keys)
}

func (x *syncRun) reserve(roots ...*syncRoot) (func(), error) {
	svc := x.jobs.Folders.Files
	keys := map[string]bool{}
	for _, r := range roots {
		if r.transferKeys == nil {
			r.transferKeys = svc.transferKeys(x.ctx, r.dir)
			for mount := range r.nested {
				var st unix.Stat_t
				if unix.Stat(mount, &st) == nil {
					for k := range backingDisks(st.Dev) {
						r.transferKeys[k] = true
					}
				}
			}
		}
		for k := range r.transferKeys {
			keys[k] = true
		}
	}
	release, err := svc.transfers.acquire(x.ctx, keys)
	if err != nil {
		return nil, err
	}
	x.release = release
	x.slots = keys
	return func() {
		if x.release != nil {
			x.release()
		}
		x.release = nil
		x.slots = nil
	}, nil
}
