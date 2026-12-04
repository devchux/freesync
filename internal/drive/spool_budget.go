package drive

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

var errSpoolFull = fmt.Errorf("write spool budget exhausted: %w", syscall.ENOSPC)

// spoolBudget counts logical payload bytes, including retained drafts. Sparse
// files are charged by logical size so admission does not depend on allocation.
type spoolBudget struct {
	mu    sync.Mutex
	limit int64
	used  int64
	peak  int64
	sizes map[string]int64
}

func (q *writeQueue) setSpoolLimit(limit int64) error {
	if limit <= 0 {
		return nil
	}
	entries, err := os.ReadDir(q.dir)
	if err != nil {
		return err
	}
	b := &spoolBudget{limit: limit, sizes: make(map[string]int64)}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !(strings.HasPrefix(name, "edit-") ||
			strings.HasPrefix(name, "upload-") || strings.HasPrefix(name, "checkpoint-") || strings.HasPrefix(name, moveScratchPrefix)) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		b.set(name, info.Size())
	}
	q.budget = b
	return nil
}

func (b *spoolBudget) set(name string, size int64) {
	b.used += size - b.sizes[name]
	b.peak = max(b.peak, b.used)
	if size == 0 {
		delete(b.sizes, name)
	} else {
		b.sizes[name] = size
	}
}

// withSpoolSize reserves growth before I/O and reconciles partial writes and
// truncation afterward. Callers serialize operations on the same file.
func (q *writeQueue) withSpoolSize(file *os.File, size int64, apply func() error) error {
	b := q.budget
	if b == nil {
		return apply()
	}
	name := filepath.Base(file.Name())
	b.mu.Lock()
	previous := b.sizes[name]
	if size > previous {
		if size-previous > b.limit-b.used {
			b.mu.Unlock()
			return errSpoolFull
		}
		b.set(name, size)
	}
	b.mu.Unlock()

	err := apply()
	if info, statErr := file.Stat(); statErr == nil {
		b.mu.Lock()
		b.set(name, info.Size())
		b.mu.Unlock()
	}
	return err
}

func (q *writeQueue) removeSpoolFile(path string) error {
	err := os.Remove(path)
	if b := q.budget; b != nil && (err == nil || errors.Is(err, fs.ErrNotExist)) {
		b.mu.Lock()
		b.set(filepath.Base(path), 0)
		b.mu.Unlock()
	}
	return err
}

func (q *writeQueue) renameSpoolFile(from, to string) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	if b := q.budget; b != nil {
		b.mu.Lock()
		size := b.sizes[filepath.Base(from)]
		b.set(filepath.Base(from), 0)
		b.set(filepath.Base(to), size)
		b.mu.Unlock()
	}
	return nil
}

type spoolScratch struct {
	io.ReadSeeker
	file  *os.File
	queue *writeQueue
}

func (s spoolScratch) Write(data []byte) (int, error) {
	offset, err := s.file.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	var n int
	err = s.queue.withSpoolSize(s.file, offset+int64(len(data)), func() error {
		var err error
		n, err = s.file.Write(data)
		return err
	})
	return n, err
}
