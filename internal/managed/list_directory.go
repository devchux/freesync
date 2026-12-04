package managed

import (
	"context"
	"io/fs"
	"strings"

	"github.com/devchux/freesync/internal/storage"
)

type directoryPage struct {
	Objects []storage.Object
	Next    string
}

// afterChild skips all descendants of a directory. For files it skips the
// exact path. Managed paths exclude zero bytes, so U+0001 is the first suffix.
func afterChild(key string) string {
	if directory, ok := strings.CutSuffix(key, "/"); ok {
		return directory + "0"
	}
	return key + "\x01"
}

// The root bound exceeds every valid UTF-8 path of at most 2048 bytes.
func (s *Server) directoryPage(ctx context.Context, drive, prefix, after string) (directoryPage, error) {
	lower, upper := prefix, strings.Repeat("\U0010ffff", 513)
	if prefix != "" {
		directory, ok := strings.CutSuffix(prefix, "/")
		if !ok || !validPath(directory) {
			return directoryPage{}, fs.ErrInvalid
		}
		upper = afterChild(prefix)
	}
	if after != "" {
		child, ok := strings.CutPrefix(after, prefix)
		if !ok || !validPath(strings.TrimSuffix(after, "/")) || strings.Contains(strings.TrimSuffix(child, "/"), "/") || child == "" {
			return directoryPage{}, fs.ErrInvalid
		}
		lower = afterChild(after)
	}
	const pageSize = 256
	page := directoryPage{Objects: make([]storage.Object, 0, pageSize)}
	for lower < upper {
		rows, err := s.queries().ManagedFilePage(ctx, drive, lower, upper)
		if err != nil {
			return directoryPage{}, err
		}
		if len(rows) == 0 {
			break
		}
		for _, row := range rows {
			if row.Path < lower {
				continue
			}
			if row.Path == prefix {
				lower = row.Path + "\x01"
				continue
			}
			object := managedObject(row)
			if name, _, isDir := strings.Cut(strings.TrimPrefix(row.Path, prefix), "/"); isDir {
				key := prefix + name + "/"
				if row.Path != key {
					object = storage.Object{Key: key, LastModified: object.LastModified}
				}
			}
			page.Objects = append(page.Objects, object)
			lower = afterChild(object.Key)
			if len(page.Objects) == pageSize {
				page.Next = object.Key
				return page, nil
			}
		}
	}
	return page, nil
}
