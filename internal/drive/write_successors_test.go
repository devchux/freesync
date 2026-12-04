//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/database"
	"github.com/winfsp/cgofuse/fuse"
)

type pausedPublishRemote struct {
	*deferredRemote
	started, resume chan struct{}
	loseReceipt     bool
}

func (r *pausedPublishRemote) CommitWrite(ctx context.Context, key, revision, id string, replay bool, body io.ReadSeeker) error {
	if r.started != nil {
		close(r.started)
		<-r.resume
		r.started = nil
	}
	err := r.deferredRemote.CommitWrite(ctx, key, revision, id, replay, body)
	if err == nil && r.loseReceipt {
		r.loseReceipt = false
		return context.DeadlineExceeded
	}
	return err
}

func TestMutationsDuringUpload(t *testing.T) {
	for _, engine := range []struct{ name, env string }{
		{database.SQLite, ""},
		{database.PostgreSQL, "FREESYNC_TEST_POSTGRES"},
		{database.MySQL, "FREESYNC_TEST_MYSQL"},
	} {
		t.Run(engine.name, func(t *testing.T) {
			cfg := database.Config{Type: engine.name}
			if engine.env != "" {
				cfg.Address = os.Getenv(engine.env)
				if cfg.Address == "" {
					t.Skip("set " + engine.env + " to run against a test database")
				}
			}
			testMutationsDuringUpload(t, cfg)
		})
	}
}

func testMutationsDuringUpload(t *testing.T, cfg database.Config) {
	t.Helper()
	for _, action := range []string{"edit", "delete", "rename", "conflict", "replay"} {
		t.Run(action, func(t *testing.T) {
			started, resume := make(chan struct{}), make(chan struct{})
			remote := &pausedPublishRemote{started: started, resume: resume, loseReceipt: action == "replay", deferredRemote: &deferredRemote{
				folderQueueRemote: folderQueueRemote{testRemote: testRemote{files: make(map[string]testObject)}},
			}}
			dir := t.TempDir()
			config := cfg
			if config.Type == database.SQLite {
				config.Address = filepath.Join(dir, "queue.sqlite")
			}
			open := func() (*writeQueue, *filesystem) {
				t.Helper()
				q, err := openWriteQueue(dir, remote, config)
				if err != nil {
					t.Fatal(err)
				}
				if err := q.configureDeferred(&DeferredRun{Automatic: true}); err != nil {
					q.close()
					t.Fatal(err)
				}
				return q, &filesystem{queue: q, store: remote, deferProject: ".",
					directories: cache.New[string, *directoryIndex](time.Minute, 64),
					open:        make(map[uint64]*openFile), writers: make(map[string]*openFile)}
			}
			q, mount := open()
			code, handle := mount.Create("/file", fuse.O_WRONLY|fuse.O_EXCL, 0)
			save := func(code int, handle uint64, body string) {
				t.Helper()
				if code != 0 {
					t.Fatalf("open = %d", code)
				}
				if wrote := mount.Write("/file", []byte(body), 0, handle); wrote != len(body) {
					t.Fatalf("write = %d", wrote)
				}
				if released := mount.Release("/file", handle); released != 0 {
					t.Fatalf("release = %d", released)
				}
			}
			save(code, handle, "first")
			if err := q.authorizeSettled(time.Now().Add(uploadSettleDelay), nil); err != nil {
				t.Fatal(err)
			}
			original, _ := q.pending("file")

			func() {
				defer q.close()
				done := make(chan error, 1)
				go func() { done <- q.process(t.Context(), original.ID) }()
				defer func() {
					close(resume)
					err := <-done
					if action == "replay" && !errors.Is(err, context.DeadlineExceeded) || action != "replay" && err != nil {
						t.Errorf("publish result = %v", err)
					}
				}()
				select {
				case <-started:
				case <-time.After(5 * time.Second):
					t.Fatal("upload did not start")
				}
				switch action {
				case "delete":
					if code := mount.Unlink("/file"); code != 0 {
						t.Fatalf("unlink during upload = %d", code)
					}
				case "rename":
					if code := mount.Rename("/file", "/moved"); code != 0 {
						t.Fatalf("rename during upload = %d", code)
					}
					if _, err := mount.lookup(t.Context(), "/moved"); err != nil {
						t.Fatalf("moved destination not visible: %v", err)
					}
				default:
					code, handle := mount.Open("/file", fuse.O_WRONLY|fuse.O_TRUNC)
					save(code, handle, "second")
				}
				if successor, pending := q.pending("file"); !pending || successor.ID == original.ID ||
					successor.After != original.ID && successor.SourceAfter != original.ID {
					t.Fatalf("successor missing predecessor: %+v", successor)
				}
				if action == "delete" || action == "rename" {
					if _, err := mount.lookup(t.Context(), "/file"); !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("old path still exists locally: %v", err)
					}
				}
			}()

			if action == "conflict" {
				remote.files["file"] = testObject{body: "another client", revision: "another-revision"}
			}
			q, _ = open()
			defer q.close()
			if action == "replay" {
				pending, exists := q.pending("file")
				if !exists || pending.After != original.ID {
					t.Fatalf("lost predecessor dependency across restart: %+v", pending)
				}
				if err := q.process(t.Context(), original.ID); err != nil {
					t.Fatal(err)
				}
			}
			if err := q.authorizeSettled(time.Now().Add(uploadSettleDelay), nil); err != nil {
				t.Fatal(err)
			}
			q.drain(t.Context())
			switch action {
			case "delete":
				if _, exists := remote.files["file"]; exists {
					t.Fatal("queued delete did not remove its predecessor")
				}
			case "rename":
				if _, exists := remote.files["file"]; exists || remote.files["moved"].body != "first" {
					t.Fatalf("remote rename = %v", remote.files)
				}
			case "edit", "replay":
				if remote.commits != 2 {
					t.Fatalf("applied %d writes, expected one commit per snapshot", remote.commits)
				}
				if got := remote.files["file"].body; got != "second" {
					t.Fatalf("successor body = %q", got)
				}
			case "conflict":
				job, pending := q.pending("file")
				if !pending || !job.Blocked || remote.files["file"].body != "another client" {
					t.Fatalf("conflicting edit was not retained: %+v, %v", job, remote.files)
				}
			}
		})
	}
}
