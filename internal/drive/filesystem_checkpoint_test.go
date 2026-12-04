//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/winfsp/cgofuse/fuse"
)

func TestCheckpointRecoversLastSnapshotWithoutPublishing(t *testing.T) {
	dir := t.TempDir()
	remote := &deferredRemote{folderQueueRemote: folderQueueRemote{
		testRemote: testRemote{files: map[string]testObject{"source": {body: "old", revision: "original"}}},
	}}
	q, err := openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	mount := &filesystem{queue: q, store: remote,
		directories: cache.New[string, *directoryIndex](time.Minute, 64),
		open:        make(map[uint64]*openFile), writers: make(map[string]*openFile)}
	code, handle := mount.Open("/source", fuse.O_WRONLY|fuse.O_TRUNC)
	if code != 0 {
		q.close()
		t.Fatalf("open = %d", code)
	}
	file := mount.handle(handle)
	func() {
		defer q.close()
		defer file.local.Close()
		if code := mount.Write("/source", []byte("first"), 0, handle); code != 5 {
			t.Fatalf("write = %d", code)
		}
		if err := mount.checkpointFile(t.Context(), file); err != nil {
			t.Fatal(err)
		}
		first := q.findCheckpoint(file.edit.checkpointID)
		if code := mount.Write("/source", []byte(" append"), 5, handle); code != 7 {
			t.Fatalf("append = %d", code)
		}
		if err := mount.checkpointFile(t.Context(), file); err != nil {
			t.Fatal(err)
		}
		if latest := q.findCheckpoint(file.edit.checkpointID); latest.Body != first.Body || latest.Size != 12 {
			t.Fatalf("append checkpoint = %+v", latest)
		}
		tail, err := os.OpenFile(filepath.Join(q.dir, first.Body), os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tail.WriteString("unjournaled tail")
		tail.Close()
		if err != nil {
			t.Fatal(err)
		}
		if code := mount.Write("/source", []byte("later"), 0, handle); code != 5 {
			t.Fatalf("write after checkpoint = %d", code)
		}
		if drafts := q.recoveredDrafts(); len(drafts) != 0 {
			t.Fatalf("active checkpoint exposed as recovered: %v", drafts)
		}
	}()
	// Model an interruption by reopening the spool without a FUSE release.
	q, err = openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	defer q.close()
	drafts := q.recoveredDrafts()
	if len(drafts) != 1 || drafts[0].Key != "source" {
		t.Fatalf("recovered drafts = %v", drafts)
	}
	if revision := q.checkpoints[drafts[0].ID].Revision; revision != "original" {
		t.Fatalf("checkpoint revision = %q", revision)
	}
	body, _, err := q.openRecoveredDraft(drafts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(body)
	body.Close()
	if string(raw) != "first append" || err != nil {
		t.Fatalf("checkpoint contents = %q, %v", raw, err)
	}
	q.drain(t.Context())
	if got := remote.files["source"].body; got != "old" {
		t.Fatalf("the recovered draft was published: %q", got)
	}
}

func TestSuccessfulFlushRetiresCheckpoint(t *testing.T) {
	remote := &deferredRemote{folderQueueRemote: folderQueueRemote{
		testRemote: testRemote{files: make(map[string]testObject)},
	}}
	q, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer q.close()
	mount := &filesystem{queue: q, store: remote,
		directories: cache.New[string, *directoryIndex](time.Minute, 64),
		open:        make(map[uint64]*openFile), writers: make(map[string]*openFile)}
	code, handle := mount.Create("/source", fuse.O_WRONLY|fuse.O_EXCL, 0)
	if code != 0 {
		t.Fatalf("create = %d", code)
	}
	defer mount.Release("/source", handle)
	file := mount.handle(handle)
	if err := mount.checkpointFile(t.Context(), file); err != nil {
		t.Fatal(err)
	}
	saved := q.checkpoints[file.edit.checkpointID]
	if code := mount.Flush("/source", handle); code != 0 {
		t.Fatalf("flush = %d", code)
	}
	if len(q.checkpoints) != 0 {
		t.Fatal("successful flush retained a checkpoint")
	}
	if _, err := os.Stat(filepath.Join(q.dir, saved.Body)); !os.IsNotExist(err) {
		t.Fatalf("checkpoint body exists after flush: %v", err)
	}
	if _, exists := q.pending("source"); !exists {
		t.Fatal("successful flush did not stage the upload")
	}
}
