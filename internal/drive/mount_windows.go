//go:build winfsp && !cgo

package drive

import (
	"context"
	"errors"
	"fmt"

	"github.com/devchux/freesync/internal/cache"
	"golang.org/x/sys/windows"
)

func Mount(store MountStorage, writes *WriteConfig, cacheConfig cache.Config) error {
	return MountWithContext(context.Background(), store, writes, cacheConfig, nil)
}

const MountSupported = true

// MountWithContext reports the mount location when the filesystem initializes.
func MountWithContext(ctx context.Context, store MountStorage, writes *WriteConfig, cacheConfig cache.Config, ready func(string)) error {
	drives, err := windows.GetLogicalDrives()
	if err != nil {
		return fmt.Errorf("find an available drive letter: %w", err)
	}
	for letter := 'F'; letter <= 'Z'; letter++ {
		if drives&(1<<(letter-'A')) == 0 {
			return mount(ctx, store, string(letter)+":", "volname=FreeSync,uid=-1,gid=-1", "WinFsp", writes, cacheConfig, ready)
		}
	}
	return errors.New("no available drive letter from F: through Z:")
}
