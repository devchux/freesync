//go:build winfsp && !cgo

package drive

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

func spoolSpace(dir string) (total, available uint64, err error) {
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, err
	}
	err = windows.GetDiskFreeSpaceEx(path, &available, &total, nil)
	return total, min(available, total), err
}

func diskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) ||
		errors.Is(err, windows.ERROR_DISK_FULL) ||
		errors.Is(err, windows.ERROR_HANDLE_DISK_FULL)
}
