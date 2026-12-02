package drive

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/devchux/freesync/internal/storage"
)

type copyMoveRemote interface {
	CanCopyMove(int64) bool
	CopyMove(context.Context, string, string, string, string, string, bool) error
	FinishCopyMove(context.Context, string, string, string, string) error
}

func (q *writeQueue) applyCopyMove(ctx context.Context, job writeJob, replay bool) error {
	remote, ok := q.remote.(copyMoveRemote)
	if !ok {
		// Retain the job if the drive was reopened with a different backend.
		return fs.ErrPermission
	}
	if len(job.Tree) > 0 {
		return q.applyTreeMove(ctx, remote, job, replay)
	}
	if !job.Copied {
		if err := remote.CopyMove(ctx, job.Source, job.SourceRevision, job.Key, job.Revision, job.ID, replay); err != nil {
			return err
		}
		job.Copied = true
		q.mu.Lock()
		err := q.record(job)
		q.mu.Unlock()
		if err != nil {
			return err
		}
	}
	return remote.FinishCopyMove(ctx, job.Source, job.SourceRevision, job.Key, job.ID)
}

func (q *writeQueue) applyTreeMove(ctx context.Context, remote copyMoveRemote, job writeJob, replay bool) error {
	checker, ok := remote.(interface {
		CheckDirectoryMoveSource(context.Context, string) error
	})
	if !ok {
		return fs.ErrPermission
	}
	count := len(job.Tree)
	// Copy everything before deleting any source object.
	for job.TreeProgress < 2*count {
		index := job.TreeProgress % count
		item := job.Tree[index]
		id := fmt.Sprintf("%s-%d", job.ID, index)
		var err error
		if job.TreeProgress < count {
			err = q.copyTreeObject(ctx, remote, item, id, replay)
		} else {
			err = remote.FinishCopyMove(ctx, item.Source, item.Revision, item.Destination, id)
		}
		if err != nil {
			return fmt.Errorf("move %q to %q: %w", item.Source, item.Destination, err)
		}
		job.TreeProgress++
		q.mu.Lock()
		err = q.record(job)
		q.mu.Unlock()
		if err != nil {
			return err
		}
		replay = false
	}
	return checker.CheckDirectoryMoveSource(ctx, job.Source)
}

// The source remains available until every destination has been copied, so a
// retry can recreate the scratch file without retaining a second local copy.
func (q *writeQueue) copyTreeObject(ctx context.Context, remote copyMoveRemote, item storage.MoveObject, id string, replay bool) error {
	err := remote.CopyMove(ctx, item.Source, item.Revision, item.Destination, item.DestinationRevision, id, replay)
	if !errors.Is(err, storage.ErrNativeMoveUnsupported) {
		return err
	}
	stager, ok := remote.(interface {
		StageCopyMove(context.Context, storage.MoveObject, string, bool, io.ReadWriteSeeker) error
	})
	if !ok {
		return err
	}
	body, err := os.CreateTemp(q.dir, moveScratchPrefix+"*")
	if err != nil {
		return err
	}
	defer q.removeSpoolFile(body.Name())
	defer body.Close()
	return stager.StageCopyMove(ctx, item, id, replay, spoolScratch{ReadSeeker: body, file: body, queue: q})
}

// moveByCopy records the move before making either provider mutation.
func (q *writeQueue) moveByCopy(ctx context.Context, job writeJob) error {
	q.mu.Lock()
	for _, key := range []string{job.Key, job.Source} {
		if _, pending := q.active(key); pending || q.held[key] {
			q.mu.Unlock()
			return errWritePending
		}
	}
	job.ID = rand.Text()
	job.CopyMove = true
	if err := q.record(job); err != nil {
		q.mu.Unlock()
		return err
	}
	return q.processLocked(ctx, job)
}
