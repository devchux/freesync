//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo)

package drive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/devchux/freesync/internal/cache"
)

func Mount(store MountStorage, writes *WriteConfig, cacheConfig cache.Config) error {
	return MountWithContext(context.Background(), store, writes, cacheConfig, nil)
}

const MountSupported = true

// MountWithContext reports the mount location when the filesystem initializes.
func MountWithContext(ctx context.Context, store MountStorage, writes *WriteConfig, cacheConfig cache.Config, ready func(string)) error {
	location, err := mountDirectory()
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		return mount(ctx, store, location, "volname=FreeSync", "macFUSE", writes, cacheConfig, ready)
	}
	return mount(ctx, store, location, "fsname=FreeSync", "FUSE 3", writes, cacheConfig, ready)
}

func mountDirectory() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	location := filepath.Join(home, "FreeSync")
	if err := os.Mkdir(location, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	info, err := os.Lstat(location)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("mount location %q must be a directory", location)
	}
	folder, err := os.Open(location)
	if err != nil {
		return "", err
	}
	_, readErr := folder.Readdirnames(1)
	folder.Close()
	if readErr != io.EOF {
		if readErr != nil {
			return "", readErr
		}
		return "", fmt.Errorf("mount location %q must be empty", location)
	}

	return location, nil
}
