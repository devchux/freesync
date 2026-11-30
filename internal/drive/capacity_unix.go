//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo)

package drive

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

func spoolSpace(dir string) (total, available uint64, err error) {
	var stats unix.Statfs_t
	if err := unix.Statfs(dir, &stats); err != nil {
		return 0, 0, err
	}
	blockSize := spoolBlockSize(stats)
	return stats.Blocks * blockSize, min(stats.Bavail, stats.Blocks) * blockSize, nil
}

func diskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}
