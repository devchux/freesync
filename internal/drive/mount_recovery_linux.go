//go:build linux && fuse3 && cgo

package drive

func detachDisconnectedMount(string) bool { return false }
