//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

type mountSyncStatus struct {
	open, queued, publishing, blocked, failed int
	journalError                              error
}

func (s mountSyncStatus) settled() bool {
	return s.open == 0 && (s.queued == 0 && s.publishing == 0 || s.journalError != nil)
}

func (s mountSyncStatus) state() string {
	switch {
	case s.blocked != 0 || s.failed != 0 || s.journalError != nil:
		return "needs attention"
	case !s.settled():
		return "pending"
	default:
		return "synced"
	}
}

func (f *filesystem) syncStatus() mountSyncStatus {
	for {
		f.mu.Lock()
		epoch := f.writerEpoch
		f.mu.Unlock()

		var status mountSyncStatus
		if f.queue != nil {
			f.queue.mu.Lock()
			status.journalError = f.queue.journalErr
			for id, job := range f.queue.jobs {
				switch {
				case job.Blocked:
					status.blocked++
				case f.queue.running[id]:
					status.publishing++
				default:
					status.queued++
				}
			}
			f.queue.mu.Unlock()
		}

		f.mu.Lock()
		// Retry if a writer handed off a draft while we sampled the queue.
		stable := epoch == f.writerEpoch
		status.open, status.failed = len(f.writers), len(f.writeErrors)
		f.mu.Unlock()
		if stable {
			return status
		}
	}
}

// recordWriteResult is called with f.mu held before removing the writer.
func (f *filesystem) recordWriteResult(key string, err error) {
	if err == nil {
		delete(f.writeErrors, key)
		return
	}
	if f.writeErrors == nil {
		f.writeErrors = make(map[string]error)
	}
	f.writeErrors[key] = err
	fmt.Fprintf(os.Stderr, "FreeSync could not finish writing %q: %v\n", key, err)
}

func (f *filesystem) printMountStatus(status mountSyncStatus) {
	if f.writable() {
		fmt.Fprintf(os.Stderr, "FreeSync %s (%d open writers, %d queued, %d publishing, %d blocked, %d failed writes)\n",
			status.state(), status.open, status.queued, status.publishing, status.blocked, status.failed)
		if status.journalError != nil {
			fmt.Fprintf(os.Stderr, "FreeSync write queue: %v\n", status.journalError)
		}
	}
	if f.queue != nil && f.queue.budget != nil {
		b := f.queue.budget
		b.mu.Lock()
		used, limit, peak := b.used, b.limit, b.peak
		b.mu.Unlock()
		fmt.Fprintf(os.Stderr, "FreeSync write spool: %d of %d bytes reserved, %d bytes peak\n", used, limit, peak)
	}
	fmt.Fprintf(os.Stderr, "FreeSync directory requests since mount: %d completed, %d failed, %s cumulative latency\n",
		f.listCalls.Load(), f.listErrors.Load(), time.Duration(f.listNanos.Load()).Round(time.Millisecond))
}

func (f *filesystem) waitForSync(ctx context.Context) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		status := f.syncStatus()
		if status.settled() || status.state() == "needs attention" {
			f.printMountStatus(status)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (f *filesystem) readMountCommands() {
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() && f.commandCtx.Err() == nil {
		switch strings.TrimSpace(input.Text()) {
		case "refresh":
			f.refresh()
			fmt.Fprintln(os.Stderr, "FreeSync cache cleared. Reopen the directory or refresh it in your file manager.")
		case "status":
			f.printMountStatus(f.syncStatus())
		case "wait-sync":
			f.waitForSync(f.commandCtx)
		}
	}
}
