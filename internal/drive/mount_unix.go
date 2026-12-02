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

const MountSupported = true

// MountWithContext reports the mount location when the filesystem initializes.
func MountWithContext(ctx context.Context, store MountStorage, writes *WriteConfig, cacheConfig cache.Config, ready func(string)) error {
	location, err := mountDirectory()
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		return mount(ctx, store, location, "volname=FreeSync,noappledouble", "macFUSE", writes, cacheConfig, ready)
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
	defer folder.Close()
	for {
		names, err := folder.Readdirnames(1)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		if runtime.GOOS == "darwin" && names[0] == ".DS_Store" {
			info, err := os.Lstat(filepath.Join(location, names[0]))
			if err != nil {
				return "", err
			}
			if info.Mode().IsRegular() {
				continue
			}
		}
		return "", fmt.Errorf("mount location %q must be empty", location)
	}

	return location, nil
}
