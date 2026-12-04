package storage

import "strings"

const (
	SymlinkPrefix   = "link-v1-"
	MaxSymlinkSize  = 4096
	symlinkMetadata = "freesync_symlink"
)

func ValidSymlinkTarget(target string) bool {
	return len(target) > 0 && len(target) <= MaxSymlinkSize && !strings.ContainsRune(target, 0)
}
