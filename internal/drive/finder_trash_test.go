//go:build darwin && macfuse && cgo

package drive

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/database"
)

func TestNativeFinderTrash(t *testing.T) {
	if os.Getenv("FREESYNC_TEST_NATIVE_MOUNT") != "1" {
		t.Skip("set FREESYNC_TEST_NATIVE_MOUNT=1 on a host with macFUSE")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	remote := &nativeDeferredRemote{deferredRemote: deferredRemote{folderQueueRemote: folderQueueRemote{
		testRemote: testRemote{files: map[string]testObject{"project/node_modules/fixture": {body: "fixture", revision: "base"}, "project/permanent/fixture": {body: "fixture", revision: "delete-base"}}},
	}}}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- MountWithContext(ctx, remote, &WriteConfig{SpoolDir: filepath.Join(dir, "spool"), Database: database.Config{Type: database.SQLite, Address: filepath.Join(dir, "queue.sqlite")}, Deferred: &DeferredRun{Automatic: true}}, cache.Config{MetadataTTL: time.Second}, func(path string) { ready <- path })
	}()
	var root string
	select {
	case root = <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer func() { cancel(); <-done }()
	target := filepath.Join(root, "project", "node_modules")
	for {
		if _, err := os.Stat(target); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
	permanent := filepath.Join(root, "project", "permanent")
	if _, err := os.Stat(filepath.Join(permanent, "fixture")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(permanent); err != nil {
		t.Fatalf("permanent delete through the mount: %v", err)
	}
	if _, err := os.Stat(permanent); !os.IsNotExist(err) {
		t.Fatalf("permanently deleted folder still visible: %v", err)
	}
	for {
		remote.mu.Lock()
		_, exists := remote.files["project/permanent/fixture"]
		remote.mu.Unlock()
		if !exists {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("permanent deletion did not reach storage")
		case <-time.After(25 * time.Millisecond):
		}
	}
	script := filepath.Join(dir, "trash.swift")
	if err := os.WriteFile(script, []byte(`import Foundation
var result: NSURL?
try FileManager.default.trashItem(at: URL(fileURLWithPath: CommandLine.arguments[1]), resultingItemURL: &result)
print(result?.path ?? "")
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/swift", script, target)
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			t.Fatalf("macOS Trash: %v\n%s", err, exit.Stderr)
		}
		t.Fatal(err)
	}
	destination := strings.TrimSpace(string(out))
	if !strings.Contains(destination, "/.Trashes/") {
		t.Fatalf("unexpected Trash destination %q", destination)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("source still visible after Trash: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(destination, "fixture")); err != nil || string(data) != "fixture" {
		t.Fatalf("trashed contents = %q, %v", data, err)
	}
}
