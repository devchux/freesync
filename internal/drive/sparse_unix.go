//go:build !windows

package drive

import "os"

func enableSparse(*os.File) error { return nil }
