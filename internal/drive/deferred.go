package drive

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
)

// DeferredRun selects a mount-wide staging session or an internal command-scoped run.
// The zero value stages changes across the mount until explicitly published.
type DeferredRun struct {
	Project   string
	Automatic bool
	Command   func(context.Context, string) error
}

func (q *writeQueue) deferredPublishing() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.deferred.Publishing
}

const deferredMarker = "deferred-session.json"

type deferredState struct {
	Project    string
	Automatic  bool `json:",omitempty"`
	Publishing bool
	Batch      map[string]bool      `json:",omitempty"`
	Operations map[string]Operation `json:",omitempty"`
}

func ValidDeferredProject(project string) bool {
	return project != "." && fs.ValidPath(project) && !strings.ContainsAny(project, "\\:\x00")
}

func (q *writeQueue) configureDeferred(run *DeferredRun) error {
	name := filepath.Join(q.dir, deferredMarker)
	data, err := os.ReadFile(name)
	if err == nil {
		var state deferredState
		if err := json.Unmarshal(data, &state); err != nil {
			return err
		}
		if state.Project != "" && !ValidDeferredProject(state.Project) {
			return errors.New("the deferred journal contains an invalid project path")
		}
		if run == nil || run.Project != state.Project {
			return fmt.Errorf("resume the deferred session for %q before mounting this writable drive", state.Project)
		}
		if state.Automatic != run.Automatic {
			return errors.New("resume the deferred mount in its original upload mode")
		}
		if state.Publishing && run.Command != nil {
			return errors.New("finish publishing this session before running another command")
		}
		recovered := false
		for id, operation := range state.Operations {
			if operation.State == "running" {
				operation.State = "stopped"
				operation.Jobs = q.operationJobIDs(operation)
				operation.Message = "FreeSync stopped before the operation finished. Local changes remain staged."
				operation.Updated = time.Now()
				state.Operations[id] = operation
				recovered = true
			}
		}
		if recovered {
			if err := q.saveDeferred(state); err != nil {
				return err
			}
		}
		if err := q.validateSuccessors(); err != nil {
			return err
		}
		q.deferred = &state
		if state.Automatic {
			q.settleAfter = make(map[string]time.Time)
			deadline := time.Now().Add(uploadSettleDelay)
			for id := range q.jobs {
				q.settleAfter[id] = deadline
			}
		}
		q.indexDeferredJobs()
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if run == nil {
		return nil
	}
	if run.Project != "" && run.Command == nil {
		return errors.New("there is no deferred session to publish")
	}
	if run.Project != "" && !ValidDeferredProject(run.Project) || run.Project == "" && run.Command != nil {
		return errors.New("deferred sessions require a valid mount-relative project path")
	}
	if len(q.jobs) != 0 {
		return errors.New("finish existing queued writes with freesync drive mount --immediate before starting a deferred session")
	}
	state := deferredState{Project: run.Project, Automatic: run.Automatic}
	if err := q.saveDeferred(state); err != nil {
		return err
	}
	q.deferred = &state
	if state.Automatic {
		q.settleAfter = make(map[string]time.Time)
	}
	q.indexDeferredJobs()
	return nil
}

func (q *writeQueue) saveDeferred(state deferredState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return q.writeMarker(filepath.Join(q.dir, deferredMarker), string(data))
}

func (q *writeQueue) publishDeferred() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.deferred == nil || q.deferred.Publishing {
		return nil
	}
	if len(q.held) != 0 {
		return errWritePending
	}
	state := *q.deferred
	state.Publishing = true
	if err := q.saveDeferred(state); err != nil {
		return err
	}
	q.deferred = &state
	return nil
}

// publishBatch persists the exact set of jobs authorized for upload. Jobs
// staged after this point stay held, including after a restart.
func (q *writeQueue) publishBatch() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.journalErr != nil {
		return q.journalErr
	}
	if len(q.held) != 0 {
		return errWritePending
	}
	for id := range q.deferred.Batch {
		if _, pending := q.jobs[id]; pending {
			return errWritePending
		}
	}
	state := *q.deferred
	state.Batch = make(map[string]bool, len(q.jobs))
	for id := range q.jobs {
		state.Batch[id] = true
	}
	if err := q.saveDeferred(state); err != nil {
		return err
	}
	q.deferred = &state
	return nil
}

const uploadSettleDelay = time.Second

// authorizeSettled runs with mount path reservations frozen while it selects
// closed snapshots. Existing approvals survive retries and provider failures.
func (q *writeQueue) authorizeSettled(now time.Time, writeErrors map[string]error) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.journalErr != nil {
		return q.journalErr
	}
	if q.uploadsPaused() {
		return nil
	}
	state := q.copyOperations()
	state.Batch = make(map[string]bool)
	for id := range q.jobs {
		if q.deferred.Batch[id] {
			state.Batch[id] = true
		}
	}
	changed := q.advanceOperations(&state, now, writeErrors)
	for id, job := range q.jobs {
		if state.Batch[id] || job.Blocked || q.held[job.Key] || q.held[job.Source] ||
			now.Before(q.settleAfter[id]) || heldByFailedOperation(state.Operations, job) {
			continue
		}
		state.Batch[id] = true
		changed = true
	}
	if !changed {
		return nil
	}
	if err := q.saveOperationState(state); err != nil {
		return err
	}
	return nil
}

// A clean unmount can drop the mode marker. Pending jobs keep it so a
// subsequent ordinary writable mount cannot accidentally publish held edits.
func (q *writeQueue) closeMountSession() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.journalErr != nil || len(q.jobs) != 0 || len(q.held) != 0 || len(q.deferred.Operations) != 0 {
		return nil
	}
	if err := os.Remove(filepath.Join(q.dir, deferredMarker)); err != nil {
		return err
	}
	return q.syncDirectory()
}

func (q *writeQueue) mountBatch() map[string]bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.deferred.Batch
}

func (q *writeQueue) batchStatus(batch map[string]bool) (pending, failed bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	failed = q.journalErr != nil
	for id, job := range q.jobs {
		if batch[id] {
			pending = true
			failed = failed || job.Blocked
		}
	}
	return
}

func (q *writeQueue) canPublish(id string) bool {
	return q.deferred == nil || q.deferred.Publishing || q.deferred.Batch[id]
}

func (q *writeQueue) finishDeferred() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.deferred == nil || !q.deferred.Publishing || len(q.jobs) != 0 || q.journalErr != nil {
		return errWritePending
	}
	if err := os.Remove(filepath.Join(q.dir, deferredMarker)); err != nil {
		return err
	}
	return q.syncDirectory()
}

// HasDeferredSession lets managed mounts detect a local held journal before
// selecting their regular write-through path.
func HasDeferredSession(spool string) (bool, error) {
	_, err := os.Stat(filepath.Join(spool, deferredMarker))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (q *writeQueue) renameStagedDirectory(from, to string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	root, ok := q.active(from)
	if !ok || !root.Directory || root.Key != from || q.sealedJob(root) || root.After != "" || len(q.deferredJobs.dependents[root.ID]) != 0 {
		return errors.ErrUnsupported
	}
	if _, ok := q.active(to); ok {
		return fs.ErrExist
	}
	for key := range q.held {
		if pathWithin(key, from) || pathWithin(key, to) {
			return errWritePending
		}
	}
	var moves []writeJob
	for _, job := range q.jobs {
		if pathWithin(job.Key, to) || pathWithin(job.Source, to) || pathWithin(job.Source, from) {
			return errors.ErrUnsupported
		}
		if !pathWithin(job.Key, from) {
			continue
		}
		if q.sealedJob(job) || job.Blocked || job.Revision != "" || job.CopyMove || job.After != "" || job.SourceAfter != "" || len(q.deferredJobs.dependents[job.ID]) != 0 {
			return errors.ErrUnsupported
		}
		job.Key = to + strings.TrimPrefix(job.Key, from)
		moves = append(moves, job)
	}
	return q.recordDeferredBatch(moves)
}

func (q *writeQueue) removeStagedDirectory(key string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	job, ok := q.active(key)
	if !ok || !job.Directory {
		return errors.ErrUnsupported
	}
	// Retain a mkdir if it is immutable or other queued changes depend on
	// this directory. Queue the removal behind the mkdir and its children.
	keep := q.sealedJob(job) || job.After != ""
	for _, child := range q.jobs {
		if child.Key != key && pathWithin(child.Key, key) || pathWithin(child.Source, key) {
			keep = true
			break
		}
	}
	for held := range q.held {
		if pathWithin(held, key) {
			return errWritePending
		}
	}
	if keep {
		return q.record(writeJob{ID: rand.Text(), Key: key, RemoveDirectory: true, After: job.ID})
	}
	return q.complete(job)
}

func (q *writeQueue) discardDeferredFile(key string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	job, ok := q.active(key)
	if !ok || job.Key != key {
		return fs.ErrNotExist
	}
	if job.Directory {
		return errEditDirectory
	}
	if job.Body == "" {
		return fs.ErrNotExist
	}
	if q.sealedJob(job) || job.Source != "" && (job.Revision != "" || job.After != "" || job.SourceAfter != "") {
		return q.record(writeJob{ID: rand.Text(), Key: key, After: job.ID})
	}
	if job.Source == "" && job.Revision == "" && job.After == "" {
		return q.complete(job)
	}
	old := job
	if job.Source != "" {
		if job.Revision != "" || job.After != "" || job.SourceAfter != "" {
			return errWritePending
		}
		job.Key, job.Revision = job.Source, job.SourceRevision
	}
	job.Body, job.Source, job.SourceRevision, job.Checksum = "", "", "", ""
	job.Size, job.Symlink, job.Delta = 0, false, nil
	if strings.HasPrefix(job.ID, storage.SymlinkPrefix) {
		job.ID = rand.Text()
		return q.recordDeferredBatch([]writeJob{job}, old)
	}
	if err := q.record(job); err != nil {
		return err
	}
	q.removeBody(old)
	return nil
}

// rewriteUnsentMove can reuse a staged upload that has never been authorized.
func (q *writeQueue) rewriteUnsentMove(from, to, revision string) (writeJob, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	job, ok := q.active(from)
	_, target := q.active(to)
	if !ok || job.Key != from || job.Body == "" || job.After != "" || job.SourceAfter != "" ||
		q.sealedJob(job) || target || len(q.deferredJobs.dependents[job.ID]) != 0 || job.Source != "" && job.Revision != "" {
		return writeJob{}, false
	}
	if job.Revision != "" {
		job.Source, job.SourceRevision = from, job.Revision
	}
	job.Key, job.Revision = to, revision
	return job, true
}

func (q *writeQueue) recordDeferredMoves(jobs []writeJob) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.recordDeferredBatch(jobs)
}

// The deferred queue can hold an entire install. Index its overlay so a
// sibling lookup does not scan every staged file in the project.
type deferredJobIndex struct {
	paths      map[string]string
	versions   map[string]map[string]uint64
	dependents map[string]map[string]struct{}
	dirs       map[string]map[string]struct{}
}

func (q *writeQueue) indexDeferredJobs() {
	q.deferredJobs = &deferredJobIndex{
		paths:      make(map[string]string, len(q.jobs)),
		versions:   make(map[string]map[string]uint64),
		dependents: make(map[string]map[string]struct{}),
		dirs:       make(map[string]map[string]struct{}),
	}
	for _, job := range q.jobs {
		q.deferredJobs.add(job)
	}
}

func (idx *deferredJobIndex) add(job writeJob) {
	for _, predecessor := range []string{job.After, job.SourceAfter} {
		if predecessor != "" {
			if idx.dependents[predecessor] == nil {
				idx.dependents[predecessor] = make(map[string]struct{})
			}
			idx.dependents[predecessor][job.ID] = struct{}{}
		}
	}
	for _, key := range []string{job.Key, job.Source} {
		if key == "" {
			continue
		}
		if idx.versions[key] == nil {
			idx.versions[key] = make(map[string]uint64)
		}
		versions := idx.versions[key]
		current := idx.paths[key]
		if current == "" || job.Order > versions[current] || job.Order == versions[current] && job.ID > current {
			idx.paths[key] = job.ID
		}
		versions[job.ID] = job.Order
		dir := parentKey(key)
		if idx.dirs[dir] == nil {
			idx.dirs[dir] = make(map[string]struct{})
		}
		idx.dirs[dir][job.ID] = struct{}{}
	}
}

func (idx *deferredJobIndex) remove(job writeJob) {
	for _, predecessor := range []string{job.After, job.SourceAfter} {
		delete(idx.dependents[predecessor], job.ID)
		if len(idx.dependents[predecessor]) == 0 {
			delete(idx.dependents, predecessor)
		}
	}
	for _, key := range []string{job.Key, job.Source} {
		if key == "" {
			continue
		}
		versions := idx.versions[key]
		delete(versions, job.ID)
		if len(versions) == 0 {
			delete(idx.versions, key)
		}
		if idx.paths[key] == job.ID {
			delete(idx.paths, key)
			var latest string
			for id, order := range versions {
				if latest == "" || order > versions[latest] || order == versions[latest] && id > latest {
					latest = id
				}
			}
			if latest != "" {
				idx.paths[key] = latest
			}
		}
		dir := parentKey(key)
		delete(idx.dirs[dir], job.ID)
		if len(idx.dirs[dir]) == 0 {
			delete(idx.dirs, dir)
		}
	}
}

func (q *writeQueue) deferredSubtreeBusy(from, to string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.subtreeBusy(from, to)
}

func (q *writeQueue) subtreeBusy(from, to string) bool {
	for key := range q.held {
		if pathWithin(key, from) || pathWithin(key, to) {
			return true
		}
	}
	for _, job := range q.jobs {
		if job.CopyMove && (pathWithin(job.Key, from) || pathWithin(job.Source, from) ||
			pathWithin(job.Key, to) || pathWithin(job.Source, to)) {
			return true
		}
	}
	return false
}

func (q *writeQueue) moveDeferredTree(from, to string, jobs []writeJob) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.subtreeBusy(from, to) {
		return errWritePending
	}
	for i := range jobs {
		q.orderSuccessor(&jobs[i])
	}
	return q.recordDeferredBatch(jobs)
}

// recordDeferredBatch is called with the queue lock held.
func (q *writeQueue) recordDeferredBatch(jobs []writeJob, remove ...writeJob) error {
	records := make([]service.WriteRecord, 0, len(jobs))
	for i, job := range jobs {
		if job.Order == 0 {
			if _, existing := q.jobs[job.ID]; !existing {
				q.orderSuccessor(&job)
				jobs[i] = job
			}
		}
		data, err := json.Marshal(job)
		if err != nil {
			return err
		}
		records = append(records, service.WriteRecord{ID: job.ID, Payload: string(data)})
	}
	removeIDs := make([]string, 0, len(remove))
	for _, job := range remove {
		removeIDs = append(removeIDs, job.ID)
	}
	if err := q.updateJournal(func(ctx context.Context) error {
		return q.journal.SaveBatch(ctx, records, removeIDs)
	}); err != nil {
		return err
	}
	for _, job := range remove {
		q.deferredJobs.remove(job)
		delete(q.jobs, job.ID)
		delete(q.settleAfter, job.ID)
		delete(q.blockedBy, job.ID)
		q.removeBody(job)
	}
	for _, job := range jobs {
		q.setJob(job)
	}
	return nil
}

func (q *writeQueue) hidesDeferredDirectory(key string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for key != "" {
		job := q.jobs[q.deferredJobs.paths[key]]
		if job.RemoveDirectory {
			return true
		}
		key = parentKey(key)
	}
	return false
}
