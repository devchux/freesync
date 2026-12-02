//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/database"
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
