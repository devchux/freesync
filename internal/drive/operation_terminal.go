package drive

import (
	"crypto/rand"
	"errors"
)

// BeginTerminal pauses cloud uploads before the terminal starts its command.
func (m *Operations) BeginTerminal(folder, program string) (string, error) {
	release := m.reserve("/")
	defer release()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx.Err() != nil {
		return "", errors.New("the mount is closing")
	}
	operation := Operation{ID: rand.Text(), Folder: folder, Program: program, Terminal: true}
	return operation.ID, m.queue.beginOperation(operation, false)
}

func (m *Operations) FinishTerminal(id string, success bool) error {
	release := m.reserve("/")
	defer release()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx.Err() != nil {
		return errors.New("the mount is closing")
	}
	m.queue.mu.Lock()
	operation, exists := m.queue.deferred.Operations[id]
	m.queue.mu.Unlock()
	if !exists || !operation.Terminal {
		return errors.New("terminal operation could not be found")
	}
	if operation.State != "running" {
		return nil
	}
	operation.State = "ready"
	if !success {
		operation.State = "failed"
		operation.Message = "Related changes are held locally. Rerun the command to resume syncing them."
	}
	return m.queue.updateOperation(operation)
}
