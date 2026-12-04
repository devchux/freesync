package drive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/service"
)

type checkpoint struct {
	ID       string    `json:"id"`
	Key      string    `json:"key"`
	Revision string    `json:"revision"`
	Body     string    `json:"body"`
	Size     int64     `json:"size"`
	Saved    time.Time `json:"saved"`
}

// RecoveredDraft describes a local-only snapshot from an interrupted edit.
type RecoveredDraft struct {
	ID    string    `json:"id"`
	Key   string    `json:"key"`
	Size  int64     `json:"size"`
	Saved time.Time `json:"saved"`
}

func (q *writeQueue) loadCheckpoints(ctx context.Context) error {
	records, err := q.checkpointJournal.List(ctx)
	if err != nil {
		return err
	}
	for _, record := range records {
		var saved checkpoint
		if err := json.Unmarshal([]byte(record.Payload), &saved); err != nil {
			return err
		}
		if saved.ID == "" || saved.ID != record.ID || !fs.ValidPath(saved.Key) ||
			saved.Key == "." || filepath.Base(saved.Body) != saved.Body ||
			!strings.HasPrefix(saved.Body, "checkpoint-") || saved.Size < 0 {
			return errors.New("the checkpoint journal contains an invalid draft")
		}
		q.checkpoints[saved.ID] = saved
		q.recoveredCheckpoints[saved.ID] = true
		name := filepath.Join(q.dir, saved.Body)
		if info, err := os.Lstat(name); err == nil && info.Mode().IsRegular() && info.Size() > saved.Size {
			if err := os.Truncate(name, saved.Size); err != nil {
				return fmt.Errorf("trim unfinished checkpoint: %w", err)
			}
		}
		fmt.Fprintf(os.Stderr, "FreeSync recovered a draft for %q at %s. It will stay local.\n", saved.Key, name)
	}
	// Bodies become recoverable only once the journal points to them.
	entries, err := os.ReadDir(q.dir)
	if err != nil {
		return err
	}
	referenced := make(map[string]bool, len(q.checkpoints))
	for _, saved := range q.checkpoints {
		referenced[saved.Body] = true
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "checkpoint-") && entry.Type().IsRegular() && !referenced[entry.Name()] {
			if err := os.Remove(filepath.Join(q.dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func (q *writeQueue) saveCheckpoint(saved checkpoint) error {
	raw, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	q.checkpointMu.Lock()
	defer q.checkpointMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), journalTimeout)
	defer cancel()
	if err := q.checkpointJournal.Save(ctx, service.WriteRecord{ID: saved.ID, Payload: string(raw)}); err != nil {
		// The database might have accepted the record. Retain both bodies.
		return err
	}
	old := q.checkpoints[saved.ID]
	q.checkpoints[saved.ID] = saved
	if old.Body == saved.Body {
		return nil
	}
	return q.removeCheckpointBody(old)
}

func (q *writeQueue) findCheckpoint(id string) checkpoint {
	q.checkpointMu.Lock()
	defer q.checkpointMu.Unlock()
	return q.checkpoints[id]
}

func (q *writeQueue) deleteCheckpoint(id string) error {
	if id == "" {
		return nil
	}
	q.checkpointMu.Lock()
	defer q.checkpointMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), journalTimeout)
	defer cancel()
	if err := q.checkpointJournal.Delete(ctx, id); err != nil {
		return err
	}
	saved := q.checkpoints[id]
	delete(q.checkpoints, id)
	return q.removeCheckpointBody(saved)
}

func (q *writeQueue) removeCheckpointBody(saved checkpoint) error {
	if saved.Body == "" {
		return nil
	}
	err := q.removeSpoolFile(filepath.Join(q.dir, saved.Body))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Only drafts found at mount startup are exposed as crash recovery artifacts.
func (q *writeQueue) recoveredDrafts() []RecoveredDraft {
	q.checkpointMu.Lock()
	defer q.checkpointMu.Unlock()
	drafts := make([]RecoveredDraft, 0, len(q.recoveredCheckpoints))
	for id := range q.recoveredCheckpoints {
		saved := q.checkpoints[id]
		drafts = append(drafts, RecoveredDraft{ID: id, Key: saved.Key, Size: saved.Size, Saved: saved.Saved})
	}
	slices.SortFunc(drafts, func(a, b RecoveredDraft) int {
		return b.Saved.Compare(a.Saved)
	})
	return drafts
}

func (q *writeQueue) openRecoveredDraft(id string) (*os.File, RecoveredDraft, error) {
	q.checkpointMu.Lock()
	defer q.checkpointMu.Unlock()
	if !q.recoveredCheckpoints[id] {
		return nil, RecoveredDraft{}, fs.ErrNotExist
	}
	saved := q.checkpoints[id]
	file, err := os.Open(filepath.Join(q.dir, saved.Body))
	if err != nil {
		return nil, RecoveredDraft{}, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != saved.Size {
		file.Close()
		return nil, RecoveredDraft{}, errors.New("recovered draft file is missing data")
	}
	return file, RecoveredDraft{ID: id, Key: saved.Key, Size: saved.Size, Saved: saved.Saved}, nil
}
