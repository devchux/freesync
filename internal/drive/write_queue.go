package drive

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	mathrand "math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/devchux/freesync/internal/managed"
	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
)

var (
	errEditDirectory      = errors.New("cannot open a directory for writing")
	errQueueIdle          = errors.New("no ready write jobs")
	errWritePending       = errors.New("a write is already pending for this file")
	errJournalUnavailable = errors.New("write queue database is unavailable. Remount to recover pending writes")
)

type writeRemote interface {
	CommitWrite(context.Context, string, string, string, bool, io.ReadSeeker) error
	CommitDelete(context.Context, string, string) error
}

type writeJob struct {
	ID              string
	Order           uint64 `json:",omitempty"`
	After           string `json:",omitempty"`
	SourceAfter     string `json:",omitempty"`
	UploadID        string `json:",omitempty"`
	Checksum        string `json:",omitempty"`
	Key             string
	Revision        string
	Source          string
	SourceRevision  string
	Body            string
	Size            int64
	Symlink         bool                 `json:",omitempty"`
	CopyMove        bool                 `json:",omitempty"`
	Tree            []storage.MoveObject `json:",omitempty"`
	TreeProgress    int                  `json:",omitempty"`
	Copied          bool                 `json:",omitempty"`
	RemoveDirectory bool                 `json:",omitempty"`
	Directory       bool                 `json:",omitempty"`
	Delta           *writeDelta          `json:",omitempty"`
	Modified        time.Time
	Attempted       bool
	Blocked         bool
	Conflict        bool `json:",omitempty"`
	Failures        int
	RetryAt         time.Time
}

type writeQueue struct {
	invalidate           func(writeJob)
	committed            func(writeJob, bool)
	dir                  string
	budget               *spoolBudget
	deferred             *deferredState
	deferredJobs         *deferredJobIndex
	settleAfter          map[string]time.Time
	journal              *service.WriteJournal
	checkpointJournal    *service.WriteJournal
	checkpointMu         sync.Mutex
	checkpoints          map[string]checkpoint
	recoveredCheckpoints map[string]bool
	journalErr           error
	lock                 *os.File
	remote               writeRemote
	mu                   sync.Mutex
	jobs                 map[string]writeJob
	sequence             uint64
	held                 map[string]bool
	running              map[string]bool
	pins                 map[string]int
	blockedBy            map[string]string
}

func (j writeJob) fileInfo() storage.FileInfo {
	return storage.FileInfo{
		Object:   storage.Object{Symlink: j.Symlink, Key: j.Key, Size: j.Size, LastModified: j.Modified},
		Revision: j.Revision,
	}
}

func (job writeJob) entry() service.DriveEntry {
	return service.DriveEntry{Name: path.Base(job.Key), File: job.fileInfo().Object, Directory: job.Directory}
}

func (j writeJob) reserves(key string) bool {
	return j.Key == key || (j.Source != "" && j.Source == key) ||
		len(j.Tree) > 0 && (strings.HasPrefix(key, j.Key+"/") || strings.HasPrefix(key, j.Source+"/"))
}

// active returns a job that reserves key. The caller holds q.mu.
func (q *writeQueue) active(key string) (writeJob, bool) {
	if q.deferredJobs != nil {
		job, ok := q.jobs[q.deferredJobs.paths[key]]
		return job, ok
	}
	for _, job := range q.jobs {
		if (!job.Blocked || job.Directory) && job.reserves(key) {
			return job, true
		}
	}
	return writeJob{}, false
}

func (q *writeQueue) pending(key string) (writeJob, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.active(key)
}

// beginEdit reserves the key and opens an earlier unsent snapshot, if present.
func (q *writeQueue) beginEdit(key string) (*os.File, writeJob, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.journalErr != nil {
		return nil, writeJob{}, q.journalErr
	}
	if q.held[key] {
		return nil, writeJob{}, errWritePending
	}
	job, ok := q.active(key)
	if !ok {
		q.held[key] = true
		return nil, writeJob{}, nil
	}
	if job.Directory {
		return nil, writeJob{}, errEditDirectory
	}
	if q.deferred != nil && !job.CopyMove && (job.Source == key || job.Key == key && job.Body == "" && !job.RemoveDirectory) {
		q.held[key] = true
		return nil, job, nil
	}
	if job.Key != key || job.Body == "" || (job.Source != "" && q.deferred == nil) || job.Attempted && q.deferred == nil {
		return nil, writeJob{}, errWritePending
	}
	file, err := os.Open(filepath.Join(q.dir, job.Body))
	if err == nil {
		q.held[key] = true
	}
	return file, job, err
}

func (q *writeQueue) endEdit(key string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.held, key)
	if q.settleAfter != nil {
		if job, ok := q.active(key); ok && !q.canPublish(job.ID) {
			q.settleAfter[job.ID] = time.Now().Add(uploadSettleDelay)
		}
	}
	if q.deferred != nil {
		return
	}
	if job, ok := q.active(key); ok && job.Key == key && job.Source == "" && job.Revision == "" && !job.Directory && !job.Attempted {
		// Give editors time to replace the destination with a newly closed temporary file.
		job.RetryAt = time.Now().Add(time.Second)
		q.setJob(job)
	}
}

func (q *writeQueue) changes(dir string) (pendingDirectory bool, jobs []writeJob) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if idx := q.deferredJobs; idx != nil {
		job := q.jobs[idx.paths[dir]]
		for id := range idx.dirs[dir] {
			visible := q.jobs[id]
			if idx.paths[visible.Key] != id {
				visible.Key = ""
			}
			if idx.paths[visible.Source] != id {
				visible.Source = ""
			}
			if visible.Key != "" || visible.Source != "" {
				jobs = append(jobs, visible)
			}
		}
		return job.Directory && job.Key == dir, jobs
	}
	for _, job := range q.jobs {
		if job.Directory && job.Key == dir {
			pendingDirectory = true
		}
		if !job.CopyMove && (!job.Blocked || job.Directory) && (parentKey(job.Key) == dir || (job.Source != "" && parentKey(job.Source) == dir)) {
			jobs = append(jobs, job)
		}
	}
	return pendingDirectory, jobs
}

// pathWithin reports whether key is the root itself or one of its descendants.
func pathWithin(key, root string) bool {
	return key == root || strings.HasPrefix(key, root+"/")
}

// pathsNested reports whether one path is strictly below the other.
func pathsNested(first, second string) bool {
	return first != second && (pathWithin(first, second) || pathWithin(second, first))
}

func parentKey(key string) string {
	index := strings.LastIndexByte(key, '/')
	if index < 0 {
		return ""
	}
	return key[:index]
}

// reserveRename protects both paths in the queue during a direct move or staging.
func (q *writeQueue) reserveRename(from, to string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, key := range []string{from, to} {
		if _, pending := q.active(key); pending || q.held[key] {
			return errWritePending
		}
	}
	q.held[from], q.held[to] = true, true
	return nil
}

func (q *writeQueue) releaseRename(from, to string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.held, from)
	delete(q.held, to)
}

func (q *writeQueue) enqueue(job writeJob) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.held[job.Key] || q.held[job.Source] {
		return errWritePending
	}
	if prior, exists := q.active(job.Key); exists {
		deleted := prior.Source == job.Key || prior.Body == "" && !prior.Directory && !prior.CopyMove
		if q.deferred == nil || !deleted || job.Source != "" || !job.Directory && !job.Symlink {
			return errWritePending
		}
		job.After = prior.ID
	}
	if job.Source != "" {
		if _, exists := q.active(job.Source); exists {
			return errWritePending
		}
	}
	job.ID = rand.Text()
	if job.Symlink {
		job.ID = storage.SymlinkPrefix + job.ID
	}
	return q.record(job)
}

// save queues an immutable snapshot. An edit can replace its own queued
// snapshot while that snapshot has yet to be sent to the provider.
func (q *writeQueue) movePending(from, to, revision string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	job, err := q.unsentCreate(from)
	if err != nil {
		return err
	}
	if _, exists := q.active(to); exists || q.held[to] {
		return errWritePending
	}
	job.Key, job.Revision = to, revision
	job.RetryAt = time.Time{}
	return q.record(job)
}

func (q *writeQueue) discardPending(key string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	job, err := q.unsentCreate(key)
	if err != nil {
		return err
	}
	return q.complete(job)
}

func (q *writeQueue) unsentCreate(key string) (writeJob, error) {
	job, ok := q.active(key)
	if !ok || job.Key != key || job.Body == "" || job.Source != "" || job.Revision != "" || job.Attempted {
		return writeJob{}, errWritePending
	}
	return job, nil
}

func (q *writeQueue) localFile(key string) (*os.File, writeJob, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	job, ok := q.active(key)
	if !ok || job.Key != key || job.Body == "" {
		return nil, writeJob{}, fs.ErrNotExist
	}
	file, err := os.Open(filepath.Join(q.dir, job.Body))
	return file, job, err
}

// setJob and complete update the overlay index under q.mu.
func (q *writeQueue) setJob(job writeJob) {
	q.sequence = max(q.sequence, job.Order)
	if idx := q.deferredJobs; idx != nil {
		if old, ok := q.jobs[job.ID]; ok {
			idx.remove(old)
		}
		idx.add(job)
	}
	q.jobs[job.ID] = job
	if q.settleAfter != nil && !q.canPublish(job.ID) {
		q.settleAfter[job.ID] = time.Now().Add(uploadSettleDelay)
	}
}

func (q *writeQueue) complete(job writeJob) error {
	if err := q.updateJournal(func(ctx context.Context) error {
		return q.journal.Delete(ctx, job.ID)
	}); err != nil {
		return err
	}
	if q.deferredJobs != nil {
		q.deferredJobs.remove(job)
	}
	delete(q.jobs, job.ID)
	delete(q.settleAfter, job.ID)
	delete(q.blockedBy, job.ID)
	q.removeBody(job)
	return nil
}

func (q *writeQueue) removeBody(job writeJob) {
	if job.Body != "" {
		if err := q.removeSpoolFile(filepath.Join(q.dir, job.Body)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("FreeSync could not remove staged upload %s: %v", job.Body, err)
		}
	}
}

func (q *writeQueue) run(ctx context.Context) {
	q.mu.Lock()
	for _, job := range q.jobs {
		state := "pending"
		if job.Blocked {
			state = "blocked"
		}
		q.report(job, state)
	}
	q.mu.Unlock()
	const workers = 3
	var pool sync.WaitGroup
	for range workers {
		pool.Go(func() {
			ticker := time.NewTicker(250 * time.Millisecond)
			defer ticker.Stop()
			for ctx.Err() == nil {
				q.drain(ctx)
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		})
	}
	pool.Wait()
}

func (q *writeQueue) drain(ctx context.Context) {
	for ctx.Err() == nil {
		err := q.process(ctx, "")
		if errors.Is(err, errQueueIdle) || errors.Is(err, errJournalUnavailable) {
			return
		}
		if err != nil {
			log.Printf("FreeSync queued operation: %v", err)
		}
	}
}

// readyJob runs under q.mu. File mutations reserve both ends of a rename
// through active. A directory stays in the journal until publication succeeds.
func (q *writeQueue) readyJob(now time.Time) string {
	if q.uploadsPaused() {
		return ""
	}
	directories := make(map[string]writeJob)
	if q.deferredJobs == nil {
		for _, job := range q.jobs {
			if job.Directory {
				directories[job.Key] = job
			}
		}
	}
	for id, job := range q.jobs {
		if job.After != "" || job.SourceAfter != "" || !q.canPublish(id) || q.operationHoldsJob(job) || job.Blocked || q.running[id] || now.Before(job.RetryAt) ||
			q.held[job.Key] || q.held[job.Source] || q.isPinned(job) {
			continue
		}
		if job.RemoveDirectory && q.hasDirectoryDependencies(job) {
			continue
		}
		waiting := false
		blocker := ""
		for _, key := range []string{job.Key, job.Source} {
			for parent := parentKey(key); parent != ""; parent = parentKey(parent) {
				folder := directories[parent]
				if q.deferredJobs != nil {
					for version := range q.deferredJobs.versions[parent] {
						candidate := q.jobs[version]
						if candidate.Directory && (job.Order == 0 || candidate.Order < job.Order) {
							folder = candidate
							break
						}
					}
				}
				if folder.Directory && (job.Order == 0 || folder.Order < job.Order) {
					waiting = true
					if folder.Blocked || folder.Failures > 0 {
						blocker = parent
						break
					}
				}
			}
		}
		if blocker != "" && q.blockedBy[id] != blocker {
			log.Printf("FreeSync queued operation %q is waiting for folder %q", job.Key, blocker)
			q.blockedBy[id] = blocker
		}
		if !waiting {
			return id
		}
	}
	return ""
}

func (q *writeQueue) hasDirectoryDependencies(job writeJob) bool {
	for _, other := range q.jobs {
		if other.ID != job.ID && (job.Order == 0 || other.Order < job.Order) &&
			(other.Key != job.Key && pathWithin(other.Key, job.Key) || other.Source != job.Key && pathWithin(other.Source, job.Key)) {
			return true
		}
	}
	return false
}

func (q *writeQueue) process(ctx context.Context, id string) error {
	q.mu.Lock()
	if q.journalErr != nil {
		q.mu.Unlock()
		return q.journalErr
	}
	if q.uploadsPaused() || (q.deferred != nil && !q.deferred.Publishing && len(q.deferred.Batch) == 0) {
		q.mu.Unlock()
		return errQueueIdle
	}
	if id == "" {
		id = q.readyJob(time.Now())
		if id == "" {
			q.mu.Unlock()
			return errQueueIdle
		}
	}
	job, ok := q.jobs[id]
	if !ok || job.After != "" || job.SourceAfter != "" || !q.canPublish(id) || q.operationHoldsJob(job) || job.Blocked || q.running[id] || q.held[job.Key] || q.held[job.Source] || q.isPinned(job) {
		q.mu.Unlock()
		return nil
	}
	return q.processLocked(ctx, job)
}

// processLocked takes ownership of q.mu and releases it before remote I/O.
func (q *writeQueue) processLocked(ctx context.Context, job writeJob) error {
	id := job.ID
	replay := job.Attempted
	if !replay {
		job.Attempted = true
		if err := q.record(job); err != nil {
			q.mu.Unlock()
			return err
		}
	}
	q.running[id] = true
	q.report(job, "publishing")
	q.mu.Unlock()

	// Permit large transfers on slower links without extending delete timeouts.
	timeout := 2*time.Minute + time.Duration(job.Size/(64<<10))*time.Second
	if len(job.Tree) > 0 {
		timeout = max(timeout, 30*time.Minute)
	}
	request, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := q.apply(request, job, replay)
	q.mu.Lock()
	defer q.mu.Unlock()
	defer delete(q.running, id)
	job = q.jobs[id]
	var revision string
	if err == nil && q.deferred != nil {
		if q.held[job.Key] || q.held[job.Source] || q.isPinned(job) {
			// A reopened file can still be staging its successor. Replay the
			// published snapshot by its commit ID after that writer closes.
			return nil
		}
		if q.needsSuccessorRevision(job) {
			q.mu.Unlock()
			revision, err = q.confirmSuccessorRevision(request, job)
			q.mu.Lock()
			if err == nil && (q.held[job.Key] || q.held[job.Source] || q.isPinned(job)) {
				return nil
			}
		}
	}
	if err == nil && q.committed != nil {
		q.committed(job, replay)
	} else if q.invalidate != nil {
		q.invalidate(job)
	}
	switch {
	case errors.Is(err, storage.ErrNativeMoveUnsupported) && len(job.Tree) == 0:
		return errors.Join(err, q.complete(job))
	case err == nil:
		var err error
		if q.deferred != nil {
			err = q.completeWithSuccessors(job, revision)
		} else {
			err = q.complete(job)
		}
		if err != nil {
			return err
		}
		q.report(job, "committed")
		return nil
	case writeNeedsAttention(err):
		job.Blocked = true
		job.Conflict = errors.Is(err, storage.ErrFileChanged) || errors.Is(err, fs.ErrExist)
		if persistErr := q.record(job); persistErr != nil {
			return errors.Join(err, persistErr)
		}
		state := "blocked"
		if job.Conflict {
			state = "conflicted"
		}
		q.report(job, state)
		if job.Body != "" {
			return fmt.Errorf("%q could not be committed. Local copy retained at %s: %w", job.Key, filepath.Join(q.dir, job.Body), err)
		}
		return fmt.Errorf("%q could not be committed (%s): %w", job.Key, state, err)
	default:
		if ctx.Err() == nil {
			job.Failures++
			delay := min(time.Minute, (5*time.Second)<<min(job.Failures-1, 4))
			job.RetryAt = time.Now().Add(delay/2 + mathrand.N(delay/2))
			if persistErr := q.record(job); persistErr != nil {
				return errors.Join(err, persistErr)
			}
		}
		q.report(job, "pending retry")
		return fmt.Errorf("%q will be retried: %w", job.Key, err)
	}
}

func writeNeedsAttention(err error) bool {
	return errors.Is(err, storage.ErrFileChanged) || errors.Is(err, storage.ErrUploadTooLarge) ||
		errors.Is(err, storage.ErrNativeMoveUnsupported) || errors.Is(err, managed.ErrSessionExpired) ||
		errors.Is(err, fs.ErrExist) || errors.Is(err, fs.ErrInvalid) || storage.PermanentFailure(err)
}

func (q *writeQueue) apply(ctx context.Context, job writeJob, replay bool) error {
	if job.CopyMove {
		return q.applyCopyMove(ctx, job, replay)
	}
	if job.RemoveDirectory {
		remote, ok := q.remote.(interface {
			RemoveDirectoryRevision(context.Context, string, string) error
		})
		if !ok {
			return fs.ErrPermission
		}
		err := remote.RemoveDirectoryRevision(ctx, job.Key, job.Revision)
		if errors.Is(err, storage.ErrDirectoryNotEmpty) {
			return storage.ErrFileChanged
		}
		return err
	}
	if job.Directory {
		if remote, ok := q.remote.(interface {
			CommitDirectory(context.Context, string, string, bool) error
		}); ok {
			return remote.CommitDirectory(ctx, job.Key, job.ID, replay)
		}
		if remote, ok := q.remote.(interface {
			MakeDirectory(context.Context, string) error
		}); ok {
			return remote.MakeDirectory(ctx, job.Key)
		}
		return fs.ErrPermission
	}
	if job.Body == "" {
		return q.remote.CommitDelete(ctx, job.Key, job.Revision)
	}
	body, err := os.Open(filepath.Join(q.dir, job.Body))
	if err != nil {
		return err
	}
	defer body.Close()
	info, err := body.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != job.Size {
		return fmt.Errorf("staged upload %q has an unexpected type or size: %w", job.Body, storage.ErrIntegrity)
	}
	if job.Checksum != "" {
		checksum, err := stagedChecksum(body, job.Size)
		if err != nil {
			return err
		}
		if checksum != job.Checksum {
			return fmt.Errorf("staged upload %q checksum mismatch: %w", job.Body, storage.ErrIntegrity)
		}
	}
	ctx = storage.WithUploadCheckpoint(ctx, job.UploadID, func(id string) error {
		q.mu.Lock()
		defer q.mu.Unlock()
		current := q.jobs[job.ID]
		current.UploadID = id
		return q.record(current)
	})
	if job.Delta != nil {
		return q.applyDelta(ctx, job, body)
	}
	if err := q.upload(ctx, job, replay, body); err != nil {
		return err
	}
	if job.Source != "" {
		return q.remote.CommitDelete(ctx, job.Source, job.SourceRevision)
	}
	return nil
}

func (q *writeQueue) upload(ctx context.Context, job writeJob, replay bool, body io.ReadSeeker) error {
	if job.Symlink {
		if remote, ok := q.remote.(interface {
			CommitSymlink(context.Context, string, string, string, []byte) error
		}); ok {
			target, err := io.ReadAll(io.LimitReader(body, storage.MaxSymlinkSize+1))
			if err != nil {
				return err
			}
			if !storage.ValidSymlinkTarget(string(target)) {
				return fs.ErrInvalid
			}
			return remote.CommitSymlink(ctx, job.Key, job.Revision, job.ID, target)
		}
	}
	if remote, ok := q.remote.(interface {
		CommitReplacement(context.Context, string, string, string, io.ReadSeeker, func(int64, int64)) error
	}); ok {
		return remote.CommitReplacement(ctx, job.Key, job.Revision, job.ID, body, q.uploadProgress(job))
	}
	return q.remote.CommitWrite(ctx, job.Key, job.Revision, job.ID, replay, body)
}

func (q *writeQueue) report(job writeJob, state string) {
	if (job.Body != "" || job.Directory || job.CopyMove) && q.invalidate != nil {
		log.Printf("FreeSync write %s %q: %s", job.ID, job.Key, state)
	}
}

func (q *writeQueue) uploadProgress(job writeJob) func(int64, int64) {
	if q.invalidate == nil {
		return nil
	}
	last := -1
	return func(sent, total int64) {
		percent := 100
		if total > 0 {
			percent = int(float64(sent) * 100 / float64(total))
		}
		step := percent / 10
		if step > last {
			log.Printf("FreeSync upload %s %q: sent %d/%d bytes (%d%%)", job.ID, job.Key, sent, total, percent)
			last = step
		}
	}
}
