//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo)

package drive

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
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

func TestSelectMountDirectoryRecoversDisconnectedMount(t *testing.T) {
	for _, cause := range []error{syscall.ENXIO, syscall.ENOTCONN} {
		t.Run(cause.Error(), func(t *testing.T) {
			home := t.TempDir()
			primary := filepath.Join(home, "FreeSync")
			alternate := filepath.Join(home, "FreeSync Drive")
			prepare := func(location string) error {
				if location == primary {
					return &os.PathError{Op: "readdir", Path: location, Err: cause}
				}
				return prepareMountDirectory(location)
			}
			location, err := selectMountDirectory(home, prepare, func(string) bool { return false })
			if err != nil || location != alternate {
				t.Fatalf("mount location = %q, error = %v", location, err)
			}
			if err := os.WriteFile(filepath.Join(alternate, "keep.txt"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := selectMountDirectory(home, prepare, func(string) bool { return false }); err == nil {
				t.Fatal("accepted a nonempty fallback directory")
			}
		})
	}

	_, err := selectMountDirectory(t.TempDir(), func(location string) error {
		if filepath.Base(location) != "FreeSync" {
			t.Fatal("unexpected fallback for a permission error")
		}
		return os.ErrPermission
	}, func(string) bool {
		t.Fatal("attempted to detach after a permission error")
		return false
	})
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("permission error = %v", err)
	}
}

func TestSelectMountDirectoryReusesDetachedMount(t *testing.T) {
	home := t.TempDir()
	for _, stalePrimary := range []bool{true, false} {
		stale := map[string]bool{"FreeSync": true, "FreeSync Drive": true}
		want := "FreeSync"
		if !stalePrimary {
			want = "FreeSync Drive"
		}
		location, err := selectMountDirectory(home, func(location string) error {
			if stale[filepath.Base(location)] {
				return syscall.ENXIO
			}
			return prepareMountDirectory(location)
		}, func(location string) bool {
			name := filepath.Base(location)
			if name != want {
				return false
			}
			delete(stale, name)
			return true
		})
		if err != nil || filepath.Base(location) != want {
			t.Fatalf("mount location = %q, error = %v", location, err)
		}
	}
}
