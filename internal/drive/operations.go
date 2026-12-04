package drive

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Operation is a local command and the publication state of its staged writes.
type Operation struct {
	ID        string    `json:"id"`
	Folder    string    `json:"folder"`
	Program   string    `json:"program"`
	Arguments []string  `json:"arguments,omitempty"`
	State     string    `json:"state"`
	Message   string    `json:"message,omitempty"`
	Updated   time.Time `json:"updated"`
	Jobs      []string  `json:"jobs,omitempty"`
	Terminal  bool      `json:"terminal,omitempty"`
	CanDelete bool      `json:"-"`
}

func (o Operation) includes(key string) bool {
	return key != "" && (o.Folder == "." || pathWithin(key, o.Folder))
}

func (o Operation) includesJob(job writeJob) bool {
	return o.includes(job.Key) || o.includes(job.Source)
}

// Operations controls commands on one mounted drive. The queue owns their
// durable state and remains open until all launched commands have exited.
type Operations struct {
	ctx      context.Context
	queue    *writeQueue
	location string
	reserve  func(...string) func()
	validate func(context.Context, string, string) error

	mu      sync.Mutex
	workers sync.WaitGroup
	running map[string]context.CancelFunc
	closed  bool
}

func (m *Operations) List() []Operation {
	m.queue.mu.Lock()
	defer m.queue.mu.Unlock()
	result := make([]Operation, 0, len(m.queue.deferred.Operations))
	for _, operation := range m.queue.deferred.Operations {
		operation.CanDelete = m.queue.canDeleteOperation(operation)
		if m.queue.journalErr != nil && (operation.State == "ready" || operation.State == "publishing") {
			operation.State = "needs attention"
			operation.Message = "FreeSync could not update the local write journal."
		}
		result = append(result, operation)
	}
	slices.SortFunc(result, func(a, b Operation) int {
		if a.Updated.Equal(b.Updated) {
			return strings.Compare(a.ID, b.ID)
		}
		return b.Updated.Compare(a.Updated)
	})
	return result
}

func (m *Operations) Start(folder, program string, args []string) error {
	_, err := m.StartTracked(folder, program, args)
	return err
}

func (m *Operations) StartTracked(folder, program string, args []string) (string, error) {
	if folder == "" {
		folder = "."
	}
	if folder != "." && !ValidDeferredProject(folder) {
		return "", errors.New("enter a folder relative to the mounted drive")
	}
	program = strings.TrimSpace(program)
	if program == "" || strings.ContainsRune(program, 0) {
		return "", errors.New("enter a local executable")
	}
	id := rand.Text()
	if err := m.launch(Operation{ID: id, Folder: folder, Program: program, Arguments: slices.Clone(args)}, false); err != nil {
		return "", err
	}
	return id, nil
}

func (m *Operations) Restart(id string) error {
	m.queue.mu.Lock()
	operation, exists := m.queue.deferred.Operations[id]
	m.queue.mu.Unlock()
	if !exists {
		return errors.New("operation could not be found")
	}
	if operation.Terminal {
		return errors.New("rerun the command from its project folder")
	}
	return m.launch(operation, true)
}

func (m *Operations) launch(operation Operation, restart bool) error {
	location := m.location
	if filepath.VolumeName(location) == location {
		location += string(filepath.Separator)
	}
	folder := filepath.Join(location, filepath.FromSlash(operation.Folder))
	release := m.reserve("/")
	defer release()
	if err := m.validate(m.ctx, location, folder); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx.Err() != nil {
		return errors.New("the mount is closing")
	}
	if err := m.queue.beginOperation(operation, restart); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.running[operation.ID] = cancel
	m.workers.Go(func() {
		defer cancel()
		cmd := exec.CommandContext(ctx, operation.Program, operation.Arguments...)
		cmd.Dir = folder
		configureOperationCommand(cmd)
		cmd.WaitDelay = 2 * time.Second
		err := cmd.Run()

		// Check cancellation while holding the same lock as Stop so a
		// successful completion and a stop request cannot cross.
		release := m.reserve("/")
		defer release()
		m.mu.Lock()
		defer m.mu.Unlock()
		if ctx.Err() != nil {
			operation.State = "stopped"
			operation.Message = "Command stopped before completion."
		} else if err != nil {
			operation.State = "failed"
			operation.Message = err.Error()
		} else {
			operation.State = "ready"
			operation.Message = ""
		}
		if err := m.queue.updateOperation(operation); err != nil {
			// The persisted running state holds the changes on restart.
			m.queue.mu.Lock()
			m.queue.journalErr = fmt.Errorf("save operation result: %w", err)
			m.queue.mu.Unlock()
		}
		delete(m.running, operation.ID)
	})
	return nil
}

func (m *Operations) Stop(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cancel := m.running[id]
	if cancel == nil {
		return errors.New("the operation is no longer running")
	}
	cancel()
	return nil
}

func (m *Operations) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx.Err() != nil {
		return errors.New("the mount is closing")
	}
	m.queue.mu.Lock()
	defer m.queue.mu.Unlock()
	operation, exists := m.queue.deferred.Operations[id]
	if !exists {
		return errors.New("operation could not be found")
	}
	if !m.queue.canDeleteOperation(operation) {
		return errors.New("the operation still has staged changes or is in progress")
	}
	state := m.queue.copyOperations()
	delete(state.Operations, id)
	if err := m.queue.saveOperationState(state); err != nil {
		return err
	}
	return nil
}

func (m *Operations) close() {
	m.mu.Lock()
	m.closed = true
	for _, cancel := range m.running {
		cancel()
	}
	m.mu.Unlock()
	m.workers.Wait()
}

// RecoveredDrafts returns local checkpoint copies found when this drive mounted.
func (m *Operations) RecoveredDrafts() []RecoveredDraft {
	return m.queue.recoveredDrafts()
}

// OpenRecoveredDraft opens an immutable checkpoint for local download.
func (m *Operations) OpenRecoveredDraft(id string) (*os.File, RecoveredDraft, error) {
	return m.queue.openRecoveredDraft(id)
}

// SyncIssue describes a staged change that needs attention before it can publish.
type SyncIssue struct {
	ID       string `json:"id"`
	Key      string `json:"key"`
	Conflict bool   `json:"conflict"`
}

func (m *Operations) SyncIssues() []SyncIssue {
	m.queue.mu.Lock()
	defer m.queue.mu.Unlock()
	issues := make([]SyncIssue, 0)
	for _, job := range m.queue.jobs {
		if job.Blocked {
			issues = append(issues, SyncIssue{ID: job.ID, Key: job.Key, Conflict: job.Conflict})
		}
	}
	slices.SortFunc(issues, func(a, b SyncIssue) int {
		if a.Key == b.Key {
			return strings.Compare(a.ID, b.ID)
		}
		return strings.Compare(a.Key, b.Key)
	})
	return issues
}
