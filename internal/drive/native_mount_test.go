//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
)

func (*testRemote) WritableMount() bool { return true }

func TestNativeMountRoundTrip(t *testing.T) {
	if os.Getenv("FREESYNC_TEST_NATIVE_MOUNT") != "1" {
		t.Skip("set FREESYNC_TEST_NATIVE_MOUNT=1 on a host with the native filesystem driver")
	}
	dir := t.TempDir()
	if runtime.GOOS != "windows" {
		t.Setenv("HOME", dir)
	}
	if runtime.GOOS == "darwin" {
		location := filepath.Join(dir, "FreeSync")
		if err := os.Mkdir(location, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(location, ".DS_Store"), []byte("Finder metadata"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	remote := symlinkTestRemote{&testRemote{files: map[string]testObject{"ready.txt": {body: "ready", revision: "ready"}}}}
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- MountWithContext(ctx, remote, &WriteConfig{
			SpoolDir: filepath.Join(dir, "spool"),
			Database: database.Config{Type: database.SQLite, Address: filepath.Join(dir, "queue.sqlite")},
		}, cache.Config{DataTTL: time.Second, MetadataTTL: time.Second}, func(path string) { ready <- path })
	}()
	var root string
	select {
	case root = <-ready:
	case err := <-done:
		t.Fatalf("mount exited before becoming ready: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("native filesystem did not unmount")
		}
	}()
	// FUSE can invoke Init before the mount is visible to the caller.
	sentinel := filepath.Join(root+string(os.PathSeparator), "ready.txt")
	for {
		if data, err := os.ReadFile(sentinel); err == nil && string(data) == "ready" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("mount never became visible at %s: %v", root, ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
	name := filepath.Join(root+string(os.PathSeparator), "round-trip.txt")
	if err := os.WriteFile(name, []byte("durable content"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(name)
	if err != nil || string(data) != "durable content" {
		t.Fatalf("read through native mount = %q, %v", data, err)
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(root, "ready-link")
		if err := os.Symlink("ready.txt", link); err != nil {
			t.Fatal(err)
		}
		if target, err := os.Readlink(link); err != nil || target != "ready.txt" {
			t.Fatalf("readlink through native mount = %q, %v", target, err)
		}
		if data, err := os.ReadFile(link); err != nil || string(data) != "ready" {
			t.Fatalf("read through native symlink = %q, %v", data, err)
		}
	}
	if os.Getenv("FREESYNC_TEST_NATIVE_COPY") == "1" {
		t.Run("CopyMetadataOperations", func(t *testing.T) {
			file, err := os.Create(filepath.Join(root+string(os.PathSeparator), "copy-metadata.txt"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if err := file.Truncate(0); err != nil {
				t.Error(err)
			}
			if err := os.Chtimes(file.Name(), time.Now(), time.Now()); err != nil {
				t.Error(err)
			}
			if err := file.Chmod(0o644); err != nil {
				t.Error(err)
			}
		})
		t.Run("NodeCopyFromLocalDisk", func(t *testing.T) {
			source := filepath.Join(dir, "template.txt")
			const contents = "generated project template\n"
			if err := os.WriteFile(source, []byte(contents), 0o644); err != nil {
				t.Fatal(err)
			}
			destination := filepath.Join(root+string(os.PathSeparator), "template.txt")
			cmd := exec.CommandContext(ctx, "node", "-e", `require('node:fs').copyFileSync(process.argv[1], process.argv[2])`, source, destination)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("copy from local disk into mount: %v\n%s", err, output)
			}
			data, err := os.ReadFile(destination)
			if err != nil || string(data) != contents {
				t.Fatalf("copied file = %q, %v", data, err)
			}
		})
	}
}

// The native wrapper test uses an offline file dependency and an isolated
// package store so an install never downloads packages or modifies user caches.
func TestNativeDeferredPnpmInstall(t *testing.T) {
	if os.Getenv("FREESYNC_TEST_NATIVE_MOUNT") != "1" || runtime.GOOS == "windows" {
		t.Skip("requires an enabled native Unix mount")
	}
	pnpmName := os.Getenv("FREESYNC_TEST_PNPM")
	if pnpmName == "" {
		pnpmName = "pnpm"
	}
	pnpm, err := exec.LookPath(pnpmName)
	if err != nil {
		t.Skip("pnpm is unavailable")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	dependency := filepath.Join(dir, "dependency")
	if err := os.Mkdir(dependency, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dependency, "package.json"), []byte(`{"name":"local-fixture","version":"1.0.0","main":"index.js"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dependency, "index.js"), []byte("module.exports = 42\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(map[string]any{"name": "project", "version": "1.0.0",
		"dependencies": map[string]string{"local-fixture": "file:" + dependency}})
	if err != nil {
		t.Fatal(err)
	}
	remote := &nativeDeferredRemote{deferredRemote: deferredRemote{folderQueueRemote: folderQueueRemote{
		testRemote: testRemote{files: map[string]testObject{"project/package.json": {body: string(manifest), revision: "base"}}},
	}}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	run := &DeferredRun{Project: "project", Command: func(ctx context.Context, project string) error {
		cmd := exec.CommandContext(ctx, pnpm, "install", "--offline", "--ignore-scripts",
			"--store-dir", filepath.Join(dir, "pnpm-store"), "--cache-dir", filepath.Join(dir, "pnpm-cache"))
		cmd.Dir = project
		cmd.Env = append(os.Environ(), "CI=true", "COREPACK_ENABLE_NETWORK=0")
		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("pnpm install: %w\n%s", err, output)
		}
		info, err := os.Lstat(filepath.Join(project, "node_modules/local-fixture"))
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("local dependency symlink missing: %v", err)
		}
		data, err := os.ReadFile(filepath.Join(project, "node_modules/local-fixture/index.js"))
		if err != nil || string(data) != "module.exports = 42\n" {
			return fmt.Errorf("local dependency contents = %q, %v", data, err)
		}
		remote.mu.Lock()
		defer remote.mu.Unlock()
		if len(remote.published) != 0 {
			return fmt.Errorf("published during install: %v", remote.published)
		}
		return nil
	}}
	err = MountWithContext(ctx, remote, &WriteConfig{
		SpoolDir: filepath.Join(dir, "spool"),
		Database: database.Config{Type: database.SQLite, Address: filepath.Join(dir, "queue.sqlite")},
		Deferred: run,
	}, cache.Config{MetadataTTL: time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	link, ok := remote.files["project/node_modules/local-fixture"]
	if !ok || !strings.HasPrefix(link.commitID, storage.SymlinkPrefix) {
		t.Fatalf("cloud dependency link = %+v", link)
	}
}

type nativeDeferredRemote struct {
	mu sync.Mutex
	deferredRemote
}

func (r *nativeDeferredRemote) ReadDir(ctx context.Context, key string) ([]service.DriveEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deferredRemote.ReadDir(ctx, key)
}

func (r *nativeDeferredRemote) Stat(ctx context.Context, key string) (storage.FileInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deferredRemote.Stat(ctx, key)
}

func (r *nativeDeferredRemote) ReadRange(ctx context.Context, file storage.FileInfo, offset int64, dst []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deferredRemote.ReadRange(ctx, file, offset, dst)
}

func (r *nativeDeferredRemote) CommitWrite(ctx context.Context, key, revision, id string, replay bool, body io.ReadSeeker) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deferredRemote.CommitWrite(ctx, key, revision, id, replay, body)
}

func (r *nativeDeferredRemote) CommitDelete(ctx context.Context, key, revision string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deferredRemote.CommitDelete(ctx, key, revision)
}

func (r *nativeDeferredRemote) MakeDirectory(ctx context.Context, key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deferredRemote.MakeDirectory(ctx, key)
}

func (r *nativeDeferredRemote) CommitDirectory(ctx context.Context, key, id string, replay bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deferredRemote.CommitDirectory(ctx, key, id, replay)
}

func (r *nativeDeferredRemote) DirectoryRevision(ctx context.Context, key string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deferredRemote.DirectoryRevision(ctx, key)
}

func (r *nativeDeferredRemote) RemoveDirectoryRevision(ctx context.Context, key, revision string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deferredRemote.RemoveDirectoryRevision(ctx, key, revision)
}

type nativePausedUpload struct {
	*nativeDeferredRemote
	started, resume, removed chan struct{}
}

func (r *nativePausedUpload) CommitWrite(ctx context.Context, key, revision, id string, replay bool, body io.ReadSeeker) error {
	close(r.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.resume:
		return r.nativeDeferredRemote.CommitWrite(ctx, key, revision, id, replay, body)
	}
}

func (r *nativePausedUpload) CommitDelete(ctx context.Context, key, revision string) error {
	err := r.nativeDeferredRemote.CommitDelete(ctx, key, revision)
	if err == nil {
		close(r.removed)
	}
	return err
}

func TestNativeDeferredDeleteDuringUpload(t *testing.T) {
	if os.Getenv("FREESYNC_TEST_NATIVE_MOUNT") != "1" {
		t.Skip("set FREESYNC_TEST_NATIVE_MOUNT=1 on a host with the native filesystem driver")
	}
	dir := t.TempDir()
	if runtime.GOOS != "windows" {
		t.Setenv("HOME", dir)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	remote := &nativePausedUpload{
		nativeDeferredRemote: &nativeDeferredRemote{deferredRemote: deferredRemote{
			folderQueueRemote: folderQueueRemote{testRemote: testRemote{files: map[string]testObject{
				"ready.txt": {body: "ready", revision: "ready"},
			}}},
		}},
		started: make(chan struct{}), resume: make(chan struct{}), removed: make(chan struct{}),
	}
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- MountWithContext(ctx, remote, &WriteConfig{
			SpoolDir: filepath.Join(dir, "spool"),
			Database: database.Config{Type: database.SQLite, Address: filepath.Join(dir, "queue.sqlite")},
			Deferred: &DeferredRun{Automatic: true},
		}, cache.Config{MetadataTTL: time.Second}, func(path string) { ready <- path })
	}()
	var root string
	select {
	case root = <-ready:
	case err := <-done:
		t.Fatalf("mount exited before becoming ready: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("native filesystem did not unmount")
		}
	}()
	root += string(os.PathSeparator)
	for {
		if data, err := os.ReadFile(filepath.Join(root, "ready.txt")); err == nil && string(data) == "ready" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("temporary mount never became visible")
		case <-time.After(25 * time.Millisecond):
		}
	}
	name := filepath.Join(root, "delete-during-upload")
	if err := os.WriteFile(name, []byte("synthetic file"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-remote.started:
	case <-ctx.Done():
		t.Fatal("automatic upload did not start")
	}
	if err := os.Remove(name); err != nil {
		t.Fatalf("native delete during upload: %v", err)
	}
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatalf("file still visible after native delete: %v", err)
	}
	close(remote.resume)
	select {
	case <-remote.removed:
	case <-ctx.Done():
		t.Fatal("deletion did not follow the upload")
	}
}
