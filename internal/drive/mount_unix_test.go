//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo)

package drive

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMountDirectoryAllowsOnlyFinderMetadata(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	location, err := mountDirectory()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(location, ".DS_Store"), []byte("metadata"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mountDirectory(); (err == nil) != (runtime.GOOS == "darwin") {
		t.Fatalf("mount directory with Finder metadata: %v", err)
	}
	if err := os.WriteFile(filepath.Join(location, "keep.txt"), []byte("user data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mountDirectory(); err == nil {
		t.Fatal("mount directory accepted a user file")
	}
}
