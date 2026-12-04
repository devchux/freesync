//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"bufio"
	"context"
	"fmt"
	"maps"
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
			if f.deferProject == "." && !f.autoPublish {
				f.printMountStatus(f.syncStatus())
			} else {
				f.waitForSync(f.commandCtx)
			}
		case "publish":
			if f.deferProject == "." && !f.autoPublish {
				if err := f.publishMountBatch(); err != nil {
					fmt.Fprintf(os.Stderr, "FreeSync could not start publication: %v\n", err)
				}
			}
		}
	}
}

func (f *filesystem) publishMountBatch() error {
	release := f.reservePaths("/")
	defer release()
	if err := f.commandCtx.Err(); err != nil {
		return err
	}
	status := f.syncStatus()
	if status.state() == "needs attention" || status.open != 0 {
		f.printMountStatus(status)
		return errWritePending
	}
	if err := f.queue.publishBatch(); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "FreeSync is publishing staged changes.")
	f.watchMountBatch()
	return nil
}

func (f *filesystem) watchMountBatch() {
	batch := f.queue.mountBatch()
	if len(batch) == 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			pending, failed := f.queue.batchStatus(batch)
			if failed {
				fmt.Fprintln(os.Stderr, "FreeSync deferred publication needs attention.")
				return
			}
			if !pending {
				fmt.Fprintln(os.Stderr, "FreeSync cloud sync complete for the published batch.")
				return
			}
			select {
			case <-f.commandCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (f *filesystem) monitorSync() {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	lastStatus := ""
	var lastError string
	for {
		snapshot := f.syncStatus()
		status := snapshot.state()
		if lastError != "" {
			status = "needs attention"
		} else if status == "pending" && snapshot.publishing != 0 {
			status = "uploading"
		}
		if status != lastStatus {
			if f.reportSync != nil {
				f.reportSync(status)
			} else if lastStatus != "" && (status == "synced" || status == "needs attention") {
				fmt.Fprintf(os.Stderr, "FreeSync cloud sync: %s.\n", status)
			}
			lastStatus = status
		}
		select {
		case <-f.commandCtx.Done():
			return
		case now := <-ticker.C:
			if !f.autoPublish || !f.queue.hasAutomaticWork() {
				continue
			}
			release := f.reservePaths("/")
			if f.commandCtx.Err() != nil {
				release()
				return
			}
			f.mu.Lock()
			writeErrors := maps.Clone(f.writeErrors)
			f.mu.Unlock()
			err := f.queue.authorizeSettled(now, writeErrors)
			release()
			if err == nil {
				lastError = ""
			} else if err.Error() != lastError {
				lastError = err.Error()
				fmt.Fprintf(os.Stderr, "FreeSync could not authorize background upload: %v\n", err)
			}
		}
	}
}
