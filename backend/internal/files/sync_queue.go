package files

import (
	"context"
	"crypto/rand"
	"oraos/internal/plans"
	"slices"
)

// Queue entries are intentionally volatile. Approval covers exactly one
// preview, including its plan revision and all hashes, in this daemon.
type QueueEntry struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Name     string `json:"name"`
	Bytes    int64  `json:"bytes"`
	Deletes  int    `json:"deletes"`
	digest   string
	actor    plans.Actor
}

func (j *SyncJobs) queued(revision string) bool {
	return slices.ContainsFunc(j.queue, func(q QueueEntry) bool { return q.Revision == revision })
}
func (j *SyncJobs) order(ctx context.Context, a plans.Actor, action, token string) error {
	i := slices.IndexFunc(j.queue, func(q QueueEntry) bool { return q.ID == token })
	switch action {
	case "enqueue":
		if j.cancel != nil {
			return syncBusy()
		}
		p := j.cfg.Plan
		if j.queued(p.Revision) || p.Held || p.Replaces != "" || j.status.Phase != "ready" || token == "" || j.status.Token != token || j.digest == "" || j.status.Conflicts > 0 {
			return syncStale()
		}
		j.queue = append(j.queue, QueueEntry{ID: rand.Text(), Revision: p.Revision, Name: p.label(), Bytes: j.status.Bytes, Deletes: j.status.Deletes, digest: j.digest, actor: a})
		j.digest = ""
		j.status = j.cfg.Last
	case "dispatch":
		if j.cancel != nil {
			return syncBusy()
		}
		if i != 0 {
			return syncStale()
		}
		return j.dispatch(ctx)
	case "hold":
		if !j.dispatching {
			return syncStale()
		}
		j.dispatching = false
	case "promote", "demote":
		next := i + 1
		if action == "promote" {
			next = i - 1
		}
		if i < 0 || next < 0 || next >= len(j.queue) {
			return syncStale()
		}
		j.queue[i], j.queue[next] = j.queue[next], j.queue[i]
	case "dequeue":
		if i < 0 {
			return syncStale()
		}
		j.queue = slices.Delete(j.queue, i, i+1)
	default:
		return syncStale()
	}
	return nil
}

// Called with mu held. Stop on any failure. A new scan must match the
// approved preview before any file is written, even after reordering.
func (j *SyncJobs) dispatch(ctx context.Context) error {
	j.dispatching = false
	if len(j.queue) == 0 {
		return nil
	}
	q := j.queue[0]
	if q.Revision != j.cfg.Plan.Revision {
		if err := j.change(ctx, "select", q.Revision); err != nil {
			return err
		}
	}
	if j.cfg.Plan.Held || j.cfg.Plan.Replaces != "" {
		return syncStale()
	}
	j.digest = q.digest
	if err := j.start(ctx, q.actor, "run", ""); err != nil {
		j.digest = ""
		return err
	}
	j.queue = slices.Delete(j.queue, 0, 1)
	j.dispatching = true
	return nil
}
