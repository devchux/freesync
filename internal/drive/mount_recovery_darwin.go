//go:build darwin && macfuse && cgo

package drive

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// detachDisconnectedMount only detaches a FreeSync mount owned by the caller.
// A second probe avoids unmounting a volume that reconnected in the meantime.
func detachDisconnectedMount(location string) bool {
	parent, err := filepath.EvalSymlinks(filepath.Dir(location))
	if err != nil {
		return false
	}
	location = filepath.Join(parent, filepath.Base(location))
	count, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil || count == 0 {
		return false
	}
	mounts := make([]unix.Statfs_t, count+1)
	count, err = unix.Getfsstat(mounts, unix.MNT_NOWAIT)
	if err != nil {
		return false
	}
	for _, mount := range mounts[:min(count, len(mounts))] {
		if unix.ByteSliceToString(mount.Mntonname[:]) != location ||
			unix.ByteSliceToString(mount.Fstypename[:]) != "macfuse" ||
			mount.Owner != uint32(os.Getuid()) {
			continue
		}
		source, _, _ := strings.Cut(unix.ByteSliceToString(mount.Mntfromname[:]), "@")
		if source != "freesync" && source != "freesync-macos" {
			continue
		}
		return disconnectedMount(prepareMountDirectory(location)) && unix.Unmount(location, 0) == nil
	}
	return false
}
