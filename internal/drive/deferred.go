package drive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"crypto/rand"
	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
)

type DeferredRun struct {
	Project string
	Command func(context.Context, string) error
}

func (q *writeQueue) deferredPublishing() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.deferred.Publishing
}

const deferredMarker = "deferred-session.json"

type deferredState struct {
	Project    string
	Publishing bool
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
		if !ValidDeferredProject(state.Project) {
			return errors.New("the deferred journal contains an invalid project path")
		}
		if run == nil || run.Project != state.Project {
			return fmt.Errorf("resume the deferred session for %q before mounting this writable drive", state.Project)
		}
		if state.Publishing && run.Command != nil {
			return errors.New("finish publishing this session before running another command")
		}
		q.deferred = &state
		q.indexDeferredJobs()
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if run == nil {
		return nil
	}
	if run.Command == nil {
		return errors.New("there is no deferred session to publish")
	}
	if !ValidDeferredProject(run.Project) {
		return errors.New("deferred sessions require a valid mount-relative project path")
	}
	if len(q.jobs) != 0 {
		return errors.New("finish existing queued writes before starting a deferred session")
	}
	state := deferredState{Project: run.Project}
	if err := q.saveDeferred(state); err != nil {
		return err
	}
	q.deferred = &state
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
	if !ok || !root.Directory || root.Key != from || root.Attempted {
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
			return errWritePending
		}
		if !pathWithin(job.Key, from) {
			continue
		}
		if job.Attempted || job.Blocked || job.Revision != "" || job.CopyMove {
			return errWritePending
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
	if !ok || !job.Directory || job.Attempted {
		return errors.ErrUnsupported
	}
	for _, child := range q.jobs {
		if child.Key != key && pathWithin(child.Key, key) || pathWithin(child.Source, key) {
			return errWritePending
		}
	}
	for held := range q.held {
		if pathWithin(held, key) {
			return errWritePending
		}
	}
	return q.complete(job)
}

func (q *writeQueue) discardDeferredFile(key string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	job, ok := q.active(key)
	if !ok || job.Key != key || job.Directory || job.Attempted {
		return errWritePending
	}
	if job.Body == "" {
		return fs.ErrNotExist
	}
	if job.Source == "" && job.Revision == "" {
		return q.complete(job)
	}
	old := job
	if job.Source != "" {
		if job.Revision != "" {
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

func (q *writeQueue) moveDeferredFile(from, to, revision string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	job, ok := q.active(from)
	if !ok || job.Key != from || job.Directory || job.Body == "" || job.Attempted {
		return errWritePending
	}
	target, targetStaged := q.active(to)
	if q.held[to] || targetStaged && (target.Key != to || target.Directory || target.RemoveDirectory ||
		target.Source != "" || target.Attempted) {
		return errWritePending
	}
	if job.Revision != "" {
		if job.Source != "" {
			return errWritePending
		}
		job.Source, job.SourceRevision = from, job.Revision
	}
	if targetStaged {
		revision = target.Revision
	}
	job.Key, job.Revision = to, revision
	if targetStaged {
		return q.recordDeferredBatch([]writeJob{job}, target)
	}
	return q.record(job)
}

// The deferred queue can hold an entire install. Index its overlay so a
// sibling lookup does not scan every staged file in the project.
type deferredJobIndex struct {
	paths map[string]string
	dirs  map[string]map[string]struct{}
}

func (q *writeQueue) indexDeferredJobs() {
	q.deferredJobs = &deferredJobIndex{
		paths: make(map[string]string, len(q.jobs)),
		dirs:  make(map[string]map[string]struct{}),
	}
	for _, job := range q.jobs {
		q.deferredJobs.add(job)
	}
}

func (idx *deferredJobIndex) add(job writeJob) {
	for _, key := range []string{job.Key, job.Source} {
		if key == "" {
			continue
		}
		idx.paths[key] = job.ID
		dir := parentKey(key)
		if idx.dirs[dir] == nil {
			idx.dirs[dir] = make(map[string]struct{})
		}
		idx.dirs[dir][job.ID] = struct{}{}
	}
}

func (idx *deferredJobIndex) remove(job writeJob) {
	for _, key := range []string{job.Key, job.Source} {
		if key == "" {
			continue
		}
		if idx.paths[key] == job.ID {
			delete(idx.paths, key)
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
		if pathWithin(job.Key, to) || pathWithin(job.Source, to) ||
			((pathWithin(job.Key, from) || pathWithin(job.Source, from)) && (job.Attempted || job.Blocked)) {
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
	return q.recordDeferredBatch(jobs)
}

// recordDeferredBatch is called with the queue lock held.
func (q *writeQueue) recordDeferredBatch(jobs []writeJob, remove ...writeJob) error {
	records := make([]service.WriteRecord, 0, len(jobs))
	for _, job := range jobs {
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
