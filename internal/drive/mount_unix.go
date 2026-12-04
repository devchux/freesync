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
	"syscall"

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
	return selectMountDirectory(home, prepareMountDirectory, detachDisconnectedMount)
}

func selectMountDirectory(home string, prepare func(string) error, detach func(string) bool) (string, error) {
	location := filepath.Join(home, "FreeSync")
	err := prepare(location)
	if !disconnectedMount(err) {
		if err != nil {
			return "", err
		}
		return location, nil
	}

	if detach(location) {
		if err := prepare(location); err != nil {
			return "", err
		}
		return location, nil
	}

	location = filepath.Join(home, "FreeSync Drive")
	err = prepare(location)
	if disconnectedMount(err) && detach(location) {
		err = prepare(location)
	}
	if err != nil {
		return "", err
	}
	return location, nil
}

func disconnectedMount(err error) bool {
	return errors.Is(err, syscall.ENXIO) || errors.Is(err, syscall.ENOTCONN)
}

func prepareMountDirectory(location string) error {
	if err := os.Mkdir(location, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, err := os.Lstat(location)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("mount location %q must be a directory", location)
	}
	folder, err := os.Open(location)
	if err != nil {
		return err
	}
	defer folder.Close()
	for {
		names, err := folder.Readdirnames(1)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if runtime.GOOS == "darwin" && names[0] == ".DS_Store" {
			info, err := os.Lstat(filepath.Join(location, names[0]))
			if err != nil {
				return err
			}
			if info.Mode().IsRegular() {
				continue
			}
		}
		return fmt.Errorf("mount location %q must be empty", location)
	}

	return nil
}
