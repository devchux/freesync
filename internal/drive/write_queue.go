package drive

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	mathrand "math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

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
	ID             string
	UploadID       string `json:",omitempty"`
	Checksum       string `json:",omitempty"`
	Key            string
	Revision       string
	Source         string
	SourceRevision string
	Body           string
	Size           int64
	Symlink        bool                 `json:",omitempty"`
	CopyMove       bool                 `json:",omitempty"`
	Tree           []storage.MoveObject `json:",omitempty"`
	TreeProgress   int                  `json:",omitempty"`
	Copied         bool                 `json:",omitempty"`
	Directory      bool                 `json:",omitempty"`
	Delta          *writeDelta          `json:",omitempty"`
	Modified       time.Time
	Attempted      bool
	Blocked        bool
	Failures       int
	RetryAt        time.Time
}

type writeQueue struct {
	invalidate func(writeJob)
	dir        string
	journal    *service.WriteJournal
	journalErr error
	lock       *os.File
	remote     writeRemote
	mu         sync.Mutex
	jobs       map[string]writeJob
	held       map[string]bool
	running    map[string]bool
	blockedBy  map[string]string
}

func (j writeJob) reserves(key string) bool {
	return j.Key == key || (j.Source != "" && j.Source == key) ||
		len(j.Tree) > 0 && (strings.HasPrefix(key, j.Key+"/") || strings.HasPrefix(key, j.Source+"/"))
}

// active returns a job that reserves key. The caller holds q.mu.
func (q *writeQueue) active(key string) (writeJob, bool) {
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
	if job.Key != key || job.Body == "" || job.Source != "" || job.Attempted {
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
	if job, ok := q.active(key); ok && job.Key == key && job.Source == "" && job.Revision == "" && !job.Directory && !job.Attempted {
		// Give editors time to replace the destination with a newly closed temporary file.
		job.RetryAt = time.Now().Add(time.Second)
		q.jobs[job.ID] = job
	}
}

func (q *writeQueue) changes(dir string) (pendingDirectory bool, jobs []writeJob) {
	q.mu.Lock()
	defer q.mu.Unlock()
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

func parentKey(key string) string {
	index := strings.LastIndexByte(key, '/')
	if index < 0 {
		return ""
	}
	return key[:index]
}

// reserveRename keeps competing mutations away from both paths while the
// source is staged outside the filesystem mutation lock.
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
	if _, exists := q.active(job.Key); exists || q.held[job.Key] || q.held[job.Source] {
		return errWritePending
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
func (q *writeQueue) save(key, revision, previous string, file *os.File) (string, error) {
	return q.saveSnapshot(key, previous, func() (writeJob, error) {
		return q.snapshot(key, revision, file)
	})
}

func (q *writeQueue) saveSnapshot(key, previous string, snapshot func() (writeJob, error)) (string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.journalErr != nil {
		return "", q.journalErr
	}
	job, exists := q.active(key)
	if exists && (job.ID != previous || job.Attempted || job.Source != "") {
		return "", errWritePending
	}
	if !exists && previous != "" {
		// An earlier snapshot may already be remote. Reopening the file gets
		// a new remote revision before any further write.
		return "", errWritePending
	}
	newJob, err := snapshot()
	if err != nil {
		return "", err
	}
	if exists {
		newJob.ID = job.ID
	}
	if err := q.record(newJob); err != nil {
		return "", fmt.Errorf("local upload retained at %s: %w", filepath.Join(q.dir, newJob.Body), err)
	}
	if exists {
		q.removeBody(job)
	}
	return newJob.ID, nil
}

func (q *writeQueue) snapshot(key, revision string, file *os.File) (writeJob, error) {
	info, err := file.Stat()
	if err != nil {
		return writeJob{}, err
	}
	return q.stage(key, revision, info, nil, func(body *os.File) error {
		_, err := io.Copy(body, io.NewSectionReader(file, 0, info.Size()))
		return err
	})
}

func (q *writeQueue) stage(key, revision string, info fs.FileInfo, delta *writeDelta, write func(*os.File) error) (writeJob, error) {
	body, err := os.CreateTemp(q.dir, "upload-*")
	if err != nil {
		return writeJob{}, err
	}
	err = write(body)
	var checksum string
	if err == nil {
		checksum, err = stagedChecksum(body, info.Size())
	}
	if err := q.seal(body, err); err != nil {
		return writeJob{}, err
	}
	return writeJob{ID: rand.Text(), Key: key, Revision: revision, Body: filepath.Base(body.Name()),
		Size: info.Size(), Modified: info.ModTime(), Delta: delta, Checksum: checksum}, nil
}

func stagedChecksum(body *os.File, size int64) (string, error) {
	hash := sha256.New()
	n, err := io.Copy(hash, io.NewSectionReader(body, 0, size))
	if err != nil {
		return "", err
	}
	if n != size {
		return "", io.ErrUnexpectedEOF
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// seal makes a staged file durable before its name goes into the journal.
func (q *writeQueue) seal(body *os.File, err error) error {
	if err == nil {
		err = body.Sync()
	}
	err = errors.Join(err, body.Close())
	if err == nil {
		err = q.syncDirectory()
	}
	if err != nil {
		os.Remove(body.Name())
	}
	return err
}

func (q *writeQueue) syncDirectory() error {
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := os.Open(q.dir)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// movePending handles an editor's temporary file before its first upload.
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

func (q *writeQueue) complete(job writeJob) error {
	if err := q.updateJournal(func(ctx context.Context) error {
		return q.journal.Delete(ctx, job.ID)
	}); err != nil {
		return err
	}
	delete(q.jobs, job.ID)
	delete(q.blockedBy, job.ID)
	q.removeBody(job)
	return nil
}

func (q *writeQueue) removeBody(job writeJob) {
	if job.Body != "" {
		if err := os.Remove(filepath.Join(q.dir, job.Body)); err != nil && !errors.Is(err, fs.ErrNotExist) {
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
	directories := make(map[string]writeJob)
	for _, job := range q.jobs {
		if job.Directory {
			directories[job.Key] = job
		}
	}
	for id, job := range q.jobs {
		if job.Blocked || q.running[id] || now.Before(job.RetryAt) ||
			q.held[job.Key] || q.held[job.Source] {
			continue
		}
		waiting := false
		blocker := ""
		for _, key := range []string{job.Key, job.Source} {
			for parent := parentKey(key); parent != ""; parent = parentKey(parent) {
				if folder, ok := directories[parent]; ok {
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

func (q *writeQueue) process(ctx context.Context, id string) error {
	q.mu.Lock()
	if q.journalErr != nil {
		q.mu.Unlock()
		return q.journalErr
	}
	if id == "" {
		id = q.readyJob(time.Now())
		if id == "" {
			q.mu.Unlock()
			return errQueueIdle
		}
	}
	job, ok := q.jobs[id]
	if !ok || job.Blocked || q.running[id] || q.held[job.Key] || q.held[job.Source] {
		q.mu.Unlock()
		return nil
	}
	return q.processLocked(ctx, job)
}

// moveByCopy records the move before making either provider mutation.
func (q *writeQueue) moveByCopy(ctx context.Context, job writeJob, recorded func()) error {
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
	if recorded != nil {
		recorded()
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
	delete(q.running, id)
	job = q.jobs[id]
	if q.invalidate != nil {
		q.invalidate(job)
	}
	switch {
	case errors.Is(err, storage.ErrNativeMoveUnsupported) && len(job.Tree) == 0:
		return errors.Join(err, q.complete(job))
	case err == nil:
		if err := q.complete(job); err != nil {
			return err
		}
		q.report(job, "committed")
		return nil
	case errors.Is(err, storage.ErrFileChanged), errors.Is(err, storage.ErrUploadTooLarge), storage.PermanentFailure(err), errors.Is(err, storage.ErrNativeMoveUnsupported), job.Directory && errors.Is(err, fs.ErrExist):
		job.Blocked = true
		if persistErr := q.record(job); persistErr != nil {
			return errors.Join(err, persistErr)
		}
		state := "blocked"
		if errors.Is(err, storage.ErrFileChanged) || errors.Is(err, fs.ErrExist) {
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
	defer os.Remove(body.Name())
	defer body.Close()
	return stager.StageCopyMove(ctx, item, id, replay, body)
}

func (q *writeQueue) apply(ctx context.Context, job writeJob, replay bool) error {
	if job.CopyMove {
		return q.applyCopyMove(ctx, job, replay)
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
	if remote, ok := q.remote.(interface {
		CommitReplacement(context.Context, string, string, string, io.ReadSeeker, func(int64, int64)) error
	}); ok {
		err = remote.CommitReplacement(ctx, job.Key, job.Revision, job.ID, body, q.uploadProgress(job))
	} else {

		err = q.remote.CommitWrite(ctx, job.Key, job.Revision, job.ID, replay, body)
	}
	if err != nil {
		return err
	}
	if job.Source != "" {
		return q.remote.CommitDelete(ctx, job.Source, job.SourceRevision)
	}
	return nil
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
