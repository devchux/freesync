//go:build fuse3 && cgo

package drive

import "golang.org/x/sys/unix"

func spoolBlockSize(stats unix.Statfs_t) uint64 {
	if stats.Frsize > 0 {
		return uint64(stats.Frsize)
	}
	return uint64(stats.Bsize)
}
