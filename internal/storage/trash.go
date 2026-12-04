package storage

import (
	"io/fs"
	"strings"
)

// TrashRootItem identifies an item immediately inside a Finder user Trash.
func TrashRootItem(key string) bool {
	parts := strings.Split(key, "/")
	return fs.ValidPath(key) && len(parts) == 3 && parts[0] == ".Trashes" &&
		strings.Trim(parts[1], "0123456789") == "" && !strings.ContainsAny(key, "\\\x00")
}
