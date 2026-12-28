package files

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Cache only within this daemon lifetime and only for one-way copy.
// Even a cache hit never bypasses read-back verification of a new copy.
type cachedSync struct {
	ref     fileRef
	ctime   unix.Timespec
	hash    string
	profile uint8
}

func (x *syncRun) beginScan() {
	if x.plan.Quick && x.plan.Mode == "copy" {
		j := x.jobs
		now := time.Now()
		if j.cache == nil || now.Before(j.full) || now.Sub(j.full) >= 7*24*time.Hour {
			j.cache = make(map[string]cachedSync)
			j.full = now
		}
	}
}
func (x *syncRun) cached(r *syncRoot, e syncEntry) (cachedSync, bool) {
	if !x.plan.Quick || r.external {
		return cachedSync{}, false
	}
	v, ok := x.jobs.cache[r.key+"/"+e.rel]
	if ok && v.ref == e.fileRef && v.ctime == e.ctime {
		x.hits++
		return v, true
	}
	return cachedSync{}, false
}
func (x *syncRun) remember(r *syncRoot, e syncEntry) {
	if x.plan.Quick && !r.external && len(x.jobs.cache) < 100000 && len(e.rel) <= 512 {
		x.jobs.cache[r.key+"/"+e.rel] = cachedSync{e.fileRef, e.ctime, e.hash, e.profile}
	}
}
func (x *syncRun) excluded(name, rel string) bool {
	for _, pattern := range x.plan.Exclude {
		subject := name
		if strings.Contains(pattern, "/") {
			subject = rel
		}
		if match, _ := path.Match(pattern, subject); match {
			return true
		}
	}
	return false
}
func (x *syncRun) throttle(size int) error {
	return x.throttleChunk(size, true)
}

func (x *syncRun) throttleChunk(size int, manual bool) error {
	// A transfer cap applies to payload bytes. Adaptive pacing also covers
	// checksum reads, without counting those twice against a manual limit.
	limit := 0
	if manual {
		limit = x.plan.LimitMiB
	}
	if x.plan.StreamMiB > 0 {
		if time.Now().After(x.streamUntil) {
			x.streaming = mediaConnected()
			x.streamUntil = time.Now().Add(10 * time.Second)
			x.jobs.mu.Lock()
			x.jobs.status.Throttled = x.streaming && (limit == 0 || limit > x.plan.StreamMiB)
			x.jobs.mu.Unlock()
		}
		if x.streaming && (limit == 0 || limit > x.plan.StreamMiB) {
			limit = x.plan.StreamMiB
		}
	}
	if !x.plan.FixedSpeed {
		limit = x.adaptive(limit)
	}
	if limit <= 0 {
		return nil
	}
	now := time.Now()
	if x.pacing.Before(now.Add(-50 * time.Millisecond)) {
		x.pacing = now
	}
	x.pacing = x.pacing.Add(time.Duration(size) * time.Second / time.Duration(int64(limit)<<20))
	if delay := time.Until(x.pacing); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-x.ctx.Done():
			return x.ctx.Err()
		}
	}
	return x.check()
}

// Resolve partitions, device mapper and MD members when sysfs is available.
// A missing sysfs entry does not imply that different media were found.
func backingDisks(dev uint64) map[string]bool {
	out := map[string]bool{fmt.Sprint(dev): true}
	seen := map[string]bool{}
	var add func(string)
	add = func(n string) {
		p, err := filepath.EvalSymlinks(n)
		if err != nil || seen[p] || len(seen) > 128 {
			return
		}
		seen[p] = true
		if _, err := os.Stat(filepath.Join(p, "partition")); err == nil {
			p = filepath.Dir(p)
		}
		out[p] = true
		children, _ := filepath.Glob(filepath.Join(p, "slaves", "*"))
		for _, child := range children {
			add(child)
		}
	}
	add(fmt.Sprintf("/sys/dev/block/%d:%d", unix.Major(dev), unix.Minor(dev)))
	return out
}
func (x *syncRun) sameDevice() bool {
	src := backingDisks(devOf(x.roots[0].dir))
	for i, r := range x.roots[1:] {
		for d := range backingDisks(devOf(r.dir)) {
			if src[d] {
				return true
			}
		}
		if !r.external && strings.Split(strings.TrimPrefix(x.plan.Source, "/"), "/")[0] == strings.Split(strings.TrimPrefix(x.plan.Targets[i], "/"), "/")[0] && !strings.HasPrefix(x.plan.Source, "/DATA/") {
			return true
		}
	}
	return false
}
