//go:build macfuse && cgo

package drive

import "golang.org/x/sys/unix"

func spoolBlockSize(stats unix.Statfs_t) uint64 {
	return uint64(stats.Bsize)
}
