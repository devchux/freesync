package drive

import (
	"errors"
	"maps"
	"slices"
	"time"
)

func (q *writeQueue) copyOperations() deferredState {
	state := *q.deferred
	state.Operations = maps.Clone(state.Operations)
	if state.Operations == nil {
		state.Operations = make(map[string]Operation)
	}
	return state
}

func (q *writeQueue) saveOperationState(state deferredState) error {
	if err := q.saveDeferred(state); err != nil {
		return err
	}
	q.deferred = &state
	return nil
}

func (q *writeQueue) beginOperation(operation Operation, restart bool) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.journalErr != nil {
		return q.journalErr
	}
	state := q.copyOperations()
	if restart {
		old, exists := state.Operations[operation.ID]
		if !exists || old.State != "failed" && old.State != "stopped" {
			return errors.New("only failed or stopped operations can restart")
		}
	}
	for id, previous := range state.Operations {
		if previous.blocksJobs() && previous.Folder == operation.Folder && previous.Program == operation.Program {
			operation.Jobs = append(operation.Jobs, previous.Jobs...)
			delete(state.Operations, id)
		}
	}
	operation.State, operation.Message, operation.Updated = "running", "", time.Now()
	state.Operations[operation.ID] = operation
	return q.saveOperationState(state)
}

func (q *writeQueue) updateOperation(operation Operation) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	operation.Updated = time.Now()
	state := q.copyOperations()
	if operation.blocksJobs() {
		operation.Jobs = q.operationJobIDs(operation)
	}
	state.Operations[operation.ID] = operation
	return q.saveOperationState(state)
}

func (q *writeQueue) canDeleteOperation(operation Operation) bool {
	if operation.State == "running" || operation.State == "ready" || operation.State == "publishing" {
		return false
	}
	if operation.blocksJobs() && len(q.operationJobIDs(operation)) != 0 {
		return false
	}
	for _, id := range operation.Jobs {
		if _, exists := q.jobs[id]; exists {
			return false
		}
	}
	return true
}

func (operation Operation) blocksJobs() bool {
	return operation.State == "failed" || operation.State == "stopped"
}

func (operation Operation) ownsJob(job writeJob) bool {
	return operation.includesJob(job) || slices.Contains(operation.Jobs, job.ID)
}

func (q *writeQueue) operationJobIDs(operation Operation) []string {
	var ids []string
	for id, job := range q.jobs {
		if operation.ownsJob(job) {
			ids = append(ids, id)
		}
	}
	return ids
}

func heldByFailedOperation(operations map[string]Operation, job writeJob) bool {
	for _, operation := range operations {
		if operation.blocksJobs() && operation.ownsJob(job) {
			return true
		}
	}
	return false
}

func (q *writeQueue) operationHoldsJob(job writeJob) bool {
	return q.deferred != nil && heldByFailedOperation(q.deferred.Operations, job)
}

// uploadsPaused is called with q.mu held.
func (q *writeQueue) uploadsPaused() bool {
	if q.deferred == nil {
		return false
	}
	for _, operation := range q.deferred.Operations {
		if operation.State == "running" || (operation.State == "ready" && q.operationHasWriter(operation)) {
			return true
		}
	}
	return false
}

// advanceOperations updates operation status and the list of authorized jobs
// together. A ready operation stays held while any of its writers are open.
func (q *writeQueue) advanceOperations(state *deferredState, now time.Time, writeErrors map[string]error) bool {
	changed := false
	for id, operation := range state.Operations {
		if operation.State != "ready" || q.operationHasWriter(operation) {
			continue
		}
		for key, err := range writeErrors {
			if operation.includes(key) {
				operation.State = "failed"
				operation.Message = "FreeSync could not stage " + key + ": " + err.Error()
				operation.Jobs = q.operationJobIDs(operation)
				operation.Updated = now
				state.Operations[id] = operation
				changed = true
				break
			}
		}
	}
	for id, operation := range state.Operations {
		switch operation.State {
		case "ready":
			if q.operationHasWriter(operation) {
				continue
			}
			var authorized []string
			for id, job := range q.jobs {
				if operation.ownsJob(job) && !job.Blocked && !q.held[job.Key] && !q.held[job.Source] &&
					!heldByFailedOperation(state.Operations, job) {
					state.Batch[id] = true
					authorized = append(authorized, id)
				}
			}
			operation.Jobs = authorized
			operation.State = "publishing"
			if len(operation.Jobs) == 0 {
				operation.State = "completed"
			}
		case "publishing":
			pending := false
			for _, jobID := range operation.Jobs {
				if job, exists := q.jobs[jobID]; exists {
					pending = true
					if job.Blocked {
						operation.State = "needs attention"
						operation.Message = "A staged change conflicts with the cloud revision."
						break
					}
				}
			}
			if operation.State == "publishing" && pending {
				continue
			}
			if !pending {
				operation.State = "completed"
				operation.Jobs = nil
			}
		default:
			continue
		}
		operation.Updated = now
		state.Operations[id] = operation
		changed = true
	}
	return changed
}

func (q *writeQueue) operationHasWriter(operation Operation) bool {
	for key := range q.held {
		if operation.includes(key) {
			return true
		}
	}
	return false
}

func (q *writeQueue) hasAutomaticWork() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.jobs) != 0 {
		return true
	}
	for _, operation := range q.deferred.Operations {
		if operation.State == "ready" || operation.State == "publishing" {
			return true
		}
	}
	return false
}
