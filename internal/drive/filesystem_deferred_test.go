//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
)

type deferredRemote struct {
	folderQueueRemote
}

func (r *deferredRemote) RemoveDirectory(context.Context, string) error {
	return errors.New("unexpected remote removal")
}

func (r *deferredRemote) ReadDir(_ context.Context, dir string) ([]service.DriveEntry, error) {
	prefix := dir
	if prefix != "" {
		prefix += "/"
	}
	objects := []storage.Object{{Key: "project/"}}
	for key, file := range r.files {
		if strings.HasPrefix(key, prefix) {
			objects = append(objects, storage.Object{Key: key, Size: int64(len(file.body)),
				Symlink: strings.HasPrefix(file.commitID, storage.SymlinkPrefix)})
		}
	}
	return service.DriveEntries(prefix, objects), nil
}

func TestDeferredInstallRetainsRenamedTreeAcrossRestart(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	remote := &deferredRemote{folderQueueRemote: folderQueueRemote{
		testRemote: testRemote{files: make(map[string]testObject)},
	}}
	run := &DeferredRun{Project: "project", Command: func(context.Context, string) error {
		return errors.New("install failed")
	}}
	open := func() (*writeQueue, *filesystem) {
		t.Helper()
		q, err := openTestQueue(dir, remote)
		if err != nil {
			t.Fatal(err)
		}
		if err := q.configureDeferred(run); err != nil {
			q.close()
			t.Fatal(err)
		}
		m := &filesystem{store: remote, queue: q, deferProject: run.Project,
			directories: cache.New[string, *directoryIndex](time.Minute, 64),
			open:        make(map[uint64]*openFile), writers: make(map[string]*openFile)}
		return q, m
	}

	q, mount := open()
	func() {
		defer q.close()
		if code := mount.Mkdir("/project/staging", 0); code != 0 {
			t.Fatalf("mkdir = %d", code)
		}
		code, handle := mount.Create("/project/staging/file", fuse.O_WRONLY|fuse.O_EXCL, 0)
		if code != 0 {
			t.Fatalf("create = %d", code)
		}
		if got := mount.Write("/project/staging/file", []byte("local"), 0, handle); got != 5 {
			t.Fatalf("write = %d", got)
		}
		if code := mount.Release("/project/staging/file", handle); code != 0 {
			t.Fatalf("release = %d", code)
		}
		if code := mount.Symlink("file", "/project/staging/link"); code != 0 {
			t.Fatalf("symlink = %d", code)
		}
		if code := mount.Rename("/project/staging", "/project/node_modules"); code != 0 {
			t.Fatalf("rename = %d", code)
		}
		q.drain(ctx)
		if len(remote.published) != 0 {
			t.Fatalf("published during installation: %v", remote.published)
		}
	}()

	q, mount = open()
	defer q.close()
	q.drain(ctx)
	if len(remote.published) != 0 {
		t.Fatalf("published after restart without release: %v", remote.published)
	}
	if _, err := mount.lookup(ctx, "/project/staging"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("old name = %v", err)
	}
	entry, err := mount.lookup(ctx, "/project/node_modules/link")
	if err != nil || !entry.File.Symlink {
		t.Fatalf("staged symlink = %+v, %v", entry, err)
	}
	body, _, err := q.localFile("project/node_modules/file")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(body)
	body.Close()
	if err != nil || string(data) != "local" {
		t.Fatalf("local body = %q, %v", data, err)
	}
	if err := q.publishDeferred(); err != nil {
		t.Fatal(err)
	}
	q.drain(ctx)
	if len(remote.published) != 3 || remote.published[0] != "project/node_modules" {
		t.Fatalf("publish order = %v", remote.published)
	}
	if err := q.finishDeferred(); err != nil {
		t.Fatal(err)
	}
	if held, err := HasDeferredSession(dir); err != nil || held {
		t.Fatalf("session marker remains: %t, %v", held, err)
	}
}

func (r *deferredRemote) DirectoryRevision(_ context.Context, key string) (string, error) {
	return r.files[key+"/"].revision, nil
}

func (r *deferredRemote) RemoveDirectoryRevision(ctx context.Context, key, revision string) error {
	for child := range r.files {
		if child != key+"/" && strings.HasPrefix(child, key+"/") {
			return storage.ErrDirectoryNotEmpty
		}
	}
	r.published = append(r.published, "remove "+key)
	if _, exists := r.files[key+"/"]; !exists {
		return nil
	}
	return r.CommitDelete(ctx, key+"/", revision)
}

func TestDeferredInstallMovesExistingDirectoryAfterRelease(t *testing.T) {
	ctx := t.Context()
	remote := &deferredRemote{folderQueueRemote: folderQueueRemote{
		testRemote: testRemote{files: map[string]testObject{
			"project/old/":     {revision: "marker"},
			"project/old/file": {revision: "base", body: "from cloud"},
		}},
	}}
	q, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer q.close()
	run := &DeferredRun{Project: "project", Command: func(context.Context, string) error { return nil }}
	if err := q.configureDeferred(run); err != nil {
		t.Fatal(err)
	}
	m := &filesystem{store: remote, queue: q, deferProject: run.Project,
		open: make(map[uint64]*openFile), writers: make(map[string]*openFile)}
	code, handle := m.Open("/project/old/file", fuse.O_WRONLY|fuse.O_TRUNC)
	if code != 0 {
		t.Fatalf("open source = %d", code)
	}
	if got := m.Write("/project/old/file", []byte("edited"), 0, handle); got != 6 {
		t.Fatalf("write source = %d", got)
	}
	if code := m.Release("/project/old/file", handle); code != 0 {
		t.Fatalf("release source = %d", code)
	}
	if code := m.Rename("/project/old", "/project/new"); code != 0 {
		t.Fatalf("rename = %d", code)
	}
	if _, err := m.lookup(ctx, "/project/old"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("rename source lookup = %v", err)
	}
	if _, err := m.lookup(ctx, "/project/new/file"); err != nil {
		t.Fatalf("rename destination lookup = %v", err)
	}
	q.drain(ctx)
	if len(remote.published) != 0 || remote.files["project/old/file"].revision != "base" {
		t.Fatal("rename mutated cloud before release")
	}
	if err := q.publishDeferred(); err != nil {
		t.Fatal(err)
	}
	q.drain(ctx)
	if got := strings.Join(remote.published, ","); got != "project/new,project/new/file,remove project/old" {
		t.Fatalf("publication order = %s", got)
	}
	if _, exists := remote.files["project/old/file"]; exists {
		t.Fatal("old file remains")
	}
	if got := remote.files["project/new/file"].body; got != "edited" {
		t.Fatalf("moved body = %q", got)
	}
}

func TestDeferredCommandPublishesOnlyOnSuccess(t *testing.T) {
	for _, success := range []bool{false, true} {
		name := "failure"
		if success {
			name = "success"
		}
		t.Run(name, func(t *testing.T) {
			remote := &deferredRemote{folderQueueRemote: folderQueueRemote{
				testRemote: testRemote{files: make(map[string]testObject)},
			}}
			q, err := openTestQueue(t.TempDir(), remote)
			if err != nil {
				t.Fatal(err)
			}
			defer q.close()
			m := &filesystem{store: remote, queue: q, deferProject: "project",
				open: make(map[uint64]*openFile), writers: make(map[string]*openFile)}
			location := t.TempDir()
			project := filepath.Join(location, "project")
			if err := os.Mkdir(project, 0o700); err != nil {
				t.Fatal(err)
			}
			installError := errors.New("command failed")
			run := &DeferredRun{Project: "project", Command: func(ctx context.Context, cwd string) error {
				if cwd != project {
					t.Fatalf("command directory = %s", cwd)
				}
				status, handle := m.Create("/project/file", fuse.O_WRONLY|fuse.O_EXCL, 0)
				if status != 0 {
					t.Fatalf("create = %d", status)
				}
				if status := m.Release("/project/file", handle); status != 0 {
					t.Fatalf("release = %d", status)
				}
				q.drain(ctx)
				if len(remote.published) != 0 {
					t.Fatalf("published before command exit: %v", remote.published)
				}
				if !success {
					return installError
				}
				return nil
			}}
			if err := q.configureDeferred(run); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			done := make(chan struct{})
			go func() {
				defer close(done)
				q.run(ctx)
			}()
			defer func() { cancel(); <-done }()
			err = m.runDeferred(ctx, location, run)
			if success {
				if err != nil || len(remote.published) != 1 {
					t.Fatalf("run = %v, published = %v", err, remote.published)
				}
			} else if !errors.Is(err, installError) || len(remote.published) != 0 {
				t.Fatalf("run = %v, published = %v", err, remote.published)
			}
		})
	}
}
