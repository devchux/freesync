//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestActivityCommand(t *testing.T) {
	at := slices.Index(os.Args, "--")
	if at == -1 || len(os.Args) != at+2 {
		return
	}
	if os.Args[at+1] == "wait" {
		time.Sleep(time.Minute)
		os.Exit(2)
	}
	if _, err := os.Stat(os.Args[at+1]); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestOperationRestartPublishesAfterSuccess(t *testing.T) {
	dir := t.TempDir()
	remote := &deferredRemote{folderQueueRemote: folderQueueRemote{
		testRemote: testRemote{files: make(map[string]testObject)},
	}}
	q, err := openTestQueue(filepath.Join(dir, "spool"), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { q.close() }()
	if err := q.configureDeferred(&DeferredRun{Automatic: true}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "project")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mount := &filesystem{}
	manager := &Operations{ctx: t.Context(), queue: q, location: dir,
		reserve: mount.reservePaths, validate: waitForProject, running: make(map[string]context.CancelFunc)}
	defer manager.close()
	allowSuccess := filepath.Join(path, "success")
	if err := manager.Start("project", program, []string{"-test.run=^TestActivityCommand$", "--", allowSuccess}); err != nil {
		t.Fatal(err)
	}
	operation := manager.List()[0]
	if err := q.enqueue(writeJob{Key: "project/output", Directory: true}); err != nil {
		t.Fatal(err)
	}
	if err := q.enqueue(writeJob{Key: "unrelated", Directory: true}); err != nil {
		t.Fatal(err)
	}
	manager.workers.Wait()
	if got := manager.List()[0].State; got != "failed" {
		t.Fatalf("operation state = %s", got)
	}
	if err := q.authorizeSettled(time.Now().Add(uploadSettleDelay), nil); err != nil {
		t.Fatal(err)
	}
	q.drain(t.Context())
	if !slices.Equal(remote.published, []string{"unrelated"}) {
		t.Fatalf("published after failed operation: %v", remote.published)
	}

	// Remount using the existing spool and restart the recorded operation.
	q.close()
	q, err = openTestQueue(filepath.Join(dir, "spool"), remote)
	if err != nil {
		t.Fatal(err)
	}
	manager.queue = q
	if err := q.configureDeferred(&DeferredRun{Automatic: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(allowSuccess, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := manager.Restart(operation.ID); err != nil {
		t.Fatal(err)
	}
	manager.workers.Wait()
	if got := manager.List()[0].State; got != "ready" {
		t.Fatalf("operation state after restart = %s", got)
	}
	if err := q.authorizeSettled(time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	q.drain(t.Context())
	if err := q.authorizeSettled(time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if got := manager.List()[0].State; got != "completed" {
		t.Fatalf("operation state after upload = %s", got)
	}
	if !slices.Equal(remote.published, []string{"unrelated", "project/output"}) {
		t.Fatalf("published after success: %v", remote.published)
	}
	if err := manager.Delete(operation.ID); err != nil {
		t.Fatal(err)
	}

	if err := manager.Start("project", program, []string{"-test.run=^TestActivityCommand$", "--", "wait"}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Stop(manager.List()[0].ID); err != nil {
		t.Fatal(err)
	}
	manager.workers.Wait()
	if got := manager.List()[0].State; got != "stopped" {
		t.Fatalf("operation state after stop = %s", got)
	}
}

func TestOverlappingTerminalOperationsDeferUploadsUntilBothExit(t *testing.T) {
	dir := t.TempDir()
	remote := &deferredRemote{folderQueueRemote: folderQueueRemote{
		testRemote: testRemote{files: make(map[string]testObject)},
	}}
	q, err := openTestQueue(filepath.Join(dir, "spool"), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer q.close()
	if err := q.configureDeferred(&DeferredRun{Automatic: true}); err != nil {
		t.Fatal(err)
	}
	mount := &filesystem{}
	manager := &Operations{ctx: t.Context(), queue: q, reserve: mount.reservePaths}
	defer manager.close()

	if err := q.enqueue(writeJob{Key: "already-queued", Directory: true}); err != nil {
		t.Fatal(err)
	}
	if err := q.authorizeSettled(time.Now().Add(uploadSettleDelay), nil); err != nil {
		t.Fatal(err)
	}
	id, err := manager.BeginTerminal("project", "pnpm")
	if err != nil {
		t.Fatal(err)
	}
	second, err := manager.BeginTerminal("project", "other")
	if err != nil {
		t.Fatal(err)
	}
	mount.queue, mount.deferProject = q, "."
	if err := mount.deferredMutation("/project/node_modules", "/.Trashes/node_modules"); err != nil {
		t.Fatalf("cross-folder rename rejected during commands: %v", err)
	}

	for _, key := range []string{"project/first", "project/second", "unrelated"} {
		if err := q.enqueue(writeJob{Key: key, Directory: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.authorizeSettled(time.Now().Add(uploadSettleDelay), nil); err != nil {
		t.Fatal(err)
	}
	q.drain(t.Context())
	if len(remote.published) != 0 {
		t.Fatalf("published while both commands ran: %v", remote.published)
	}
	if err := manager.FinishTerminal(id, true); err != nil {
		t.Fatal(err)
	}
	if err := q.authorizeSettled(time.Now().Add(uploadSettleDelay), nil); err != nil {
		t.Fatal(err)
	}
	q.drain(t.Context())
	if len(remote.published) != 0 {
		t.Fatalf("published while one command was still running: %v", remote.published)
	}
	if err := manager.FinishTerminal(second, false); err != nil {
		t.Fatal(err)
	}
	if err := q.authorizeSettled(time.Now().Add(uploadSettleDelay), nil); err != nil {
		t.Fatal(err)
	}
	q.drain(t.Context())
	slices.Sort(remote.published)
	if !slices.Equal(remote.published, []string{"already-queued", "unrelated"}) {
		t.Fatalf("only unrelated jobs should publish after failure: %v", remote.published)
	}
	if err := q.renameStagedDirectory("project/first", "moved"); err != nil {
		t.Fatal(err)
	}
	if err := q.authorizeSettled(time.Now().Add(uploadSettleDelay), nil); err != nil {
		t.Fatal(err)
	}
	q.drain(t.Context())
	if len(remote.published) != 2 {
		t.Fatalf("moving a failed job released it: %v", remote.published)
	}
	retry, err := manager.BeginTerminal("project", "other")
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.FinishTerminal(retry, true); err != nil {
		t.Fatal(err)
	}
	if err := q.authorizeSettled(time.Now().Add(uploadSettleDelay), nil); err != nil {
		t.Fatal(err)
	}
	q.drain(t.Context())
	slices.Sort(remote.published)
	if !slices.Equal(remote.published, []string{"already-queued", "moved", "project/second", "unrelated"}) {
		t.Fatalf("published after successful retry: %v", remote.published)
	}
}
