package drive

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/devchux/freesync/internal/storage"
)

// An authorized snapshot stays immutable even while it waits for a worker.
func (q *writeQueue) sealedJob(job writeJob) bool {
	return job.Attempted || q.deferred != nil && q.canPublish(job.ID)
}

func (q *writeQueue) orderSuccessor(job *writeJob) {
	q.sequence++
	job.Order = q.sequence
}

func successorReferences(next, old writeJob, key string) bool {
	return next.After == old.ID && next.Key == key || next.SourceAfter == old.ID && next.Source == key
}

func (q *writeQueue) needsSuccessorRevision(job writeJob) bool {
	if job.Body == "" && !job.Directory {
		return false
	}
	for id := range q.deferredJobs.dependents[job.ID] {
		next := q.jobs[id]
		if successorReferences(next, job, job.Key) {
			return true
		}
	}
	return false
}

func (q *writeQueue) confirmSuccessorRevision(ctx context.Context, job writeJob) (string, error) {
	if remote, ok := q.remote.(interface {
		CommitRevision(context.Context, string, string, bool) (string, error)
	}); ok {
		return remote.CommitRevision(ctx, job.Key, job.ID, job.Directory)
	}
	remote, ok := q.remote.(interface {
		Stat(context.Context, string) (storage.FileInfo, error)
	})
	if !ok {
		return "", errors.ErrUnsupported
	}
	key := job.Key
	if job.Directory {
		key += "/"
	}
	info, err := remote.Stat(ctx, key)
	if errors.Is(err, fs.ErrNotExist) || err == nil && (info.CommitID != job.ID || info.Revision == "" || info.Revision == "*") {
		return "", storage.ErrFileChanged
	}
	return info.Revision, err
}

// Advance dependent revisions and remove the predecessor in one journal commit.
// A crash before this transaction replays the predecessor using its commit ID.
func (q *writeQueue) completeWithSuccessors(job writeJob, revision string) error {
	var updates []writeJob
	for id := range q.deferredJobs.dependents[job.ID] {
		next := q.jobs[id]
		changed := false
		if next.After == job.ID {
			next.After, next.Revision = "", ""
			if next.Key == job.Key {
				next.Revision = revision
			}
			changed = true
		}
		if next.SourceAfter == job.ID {
			next.SourceAfter, next.SourceRevision = "", ""
			if next.Source == job.Key {
				next.SourceRevision = revision
			}
			changed = true
		}
		if changed {
			updates = append(updates, next)
		}
	}
	if len(updates) == 0 {
		return q.complete(job)
	}
	return q.recordDeferredBatch(updates, job)
}

// Pin the source snapshots of a namespace mutation until its journal
// transaction either attaches successors or abandons the change.
func (q *writeQueue) pinPaths(keys ...string) func() {
	q.mu.Lock()
	if q.pins == nil {
		q.pins = make(map[string]int)
	}
	for _, key := range keys {
		q.pins[key]++
	}
	q.mu.Unlock()
	return func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		for _, key := range keys {
			q.pins[key]--
			if q.pins[key] == 0 {
				delete(q.pins, key)
			}
		}
	}
}

func (q *writeQueue) isPinned(job writeJob) bool {
	for key := range q.pins {
		if pathWithin(job.Key, key) || pathWithin(job.Source, key) {
			return true
		}
	}
	return false
}

func (q *writeQueue) validateSuccessors() error {
	for _, job := range q.jobs {
		for _, link := range []struct{ id, key string }{{job.After, job.Key}, {job.SourceAfter, job.Source}} {
			if link.id == "" {
				continue
			}
			previous, exists := q.jobs[link.id]
			if !exists || previous.Order >= job.Order || link.key == "" ||
				(previous.Key != link.key && previous.Source != link.key) {
				return fmt.Errorf("write journal contains an invalid predecessor for %q", job.Key)
			}
		}
	}
	return nil
}
