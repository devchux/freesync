package managed

import (
	"database/sql"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/storage"
)

// A trailing slash identifies a directory marker in managed_files. Each marker
// has a unique revision, has no content object, and is hidden from file APIs.
func (s *Server) mutateDirectory(r *http.Request, drive, key string) error {
	ctx := r.Context()
	q := s.queries()
	marker := key + "/"
	children, err := q.ManagedFilesByPrefix(ctx, drive, marker, marker)
	if err != nil {
		return err
	}
	switch r.Method {
	case http.MethodPut:
		revision := secret()
		if id := r.URL.Query().Get("commit"); id != "" {
			if len(id) < 26 || len(id) > 64 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
				return fs.ErrInvalid
			}
			revision = "mkdir-" + id
			for _, child := range children {
				if child.Path == marker && child.Revision == revision {
					return nil
				}
			}
		}
		if len(children) != 0 {
			return fs.ErrExist
		}
		if _, err := s.checkDirectoryDestination(r, drive, key, false); err != nil {
			return err
		}
		now := time.Now().UnixNano()
		return q.InsertManagedFile(ctx, drive, marker, revision, 0, now, now)
	case http.MethodDelete:
		revision, conditional := r.URL.Query()["revision"]
		if len(children) == 0 {
			if conditional {
				return nil
			}
			return sql.ErrNoRows
		}
		if len(children) != 1 || children[0].Path != marker {
			return storage.ErrDirectoryNotEmpty
		}
		if conditional {
			if revision[0] == "" || children[0].Revision != revision[0] {
				return storage.ErrFileChanged
			}
			err := q.ReplaceManagedRevision(ctx, drive, marker, revision[0], "", 0, 0)
			if errors.Is(err, sql.ErrNoRows) {
				return storage.ErrFileChanged
			}
			return err
		}
		return q.DeleteManagedFile(ctx, drive, marker)
	case http.MethodPost:
		if len(children) == 0 {
			return sql.ErrNoRows
		}
		dest := r.URL.Query().Get("destination")
		if !validPath(dest) || strings.HasPrefix(dest, marker) || strings.HasPrefix(key, dest+"/") {
			return fs.ErrInvalid
		}
		if dest == key {
			return nil
		}
		replace, err := s.checkDirectoryDestination(r, drive, dest, true)
		if err != nil {
			return err
		}
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		q = database.NewManagedQueries(tx, s.DatabaseType)
		if replace {
			if err := q.DeleteManagedFile(ctx, drive, dest+"/"); err != nil {
				return err
			}
		}
		for _, child := range children {
			moved := dest + strings.TrimPrefix(child.Path, key)
			if !validPath(strings.TrimSuffix(moved, "/")) {
				return fs.ErrInvalid
			}
			if err := q.DeleteManagedFile(ctx, drive, child.Path); err != nil {
				return err
			}
			if err := q.InsertManagedFile(ctx, drive, moved, child.Revision, child.Size, child.Modified, child.Created); err != nil {
				return err
			}
		}
		return tx.Commit()
	default:
		return fs.ErrInvalid
	}
}

func (s *Server) checkDirectoryDestination(r *http.Request, drive, key string, allowEmpty bool) (bool, error) {
	ctx := r.Context()
	q := s.queries()
	if _, err := q.ManagedFileByPath(ctx, drive, key); !errors.Is(err, sql.ErrNoRows) {
		if err == nil {
			return false, fs.ErrExist
		}
		return false, err
	}
	prefix := key + "/"
	if _, err := q.ManagedPathCollision(ctx, drive, prefix, key); !errors.Is(err, sql.ErrNoRows) {
		if err != nil {
			return false, err
		}
		if !allowEmpty {
			return false, fs.ErrExist
		}
		rows, err := q.ManagedFilesByPrefix(ctx, drive, prefix, prefix)
		if err != nil {
			return false, err
		}
		if len(rows) != 1 || rows[0].Path != prefix {
			return false, storage.ErrDirectoryNotEmpty
		}
		return true, nil
	}
	if parent := path.Dir(key); parent != "." {
		prefix := parent + "/"
		rows, err := q.ManagedFilesByPrefix(ctx, drive, prefix, prefix)
		if err != nil {
			return false, err
		}
		if len(rows) == 0 {
			return false, sql.ErrNoRows
		}
	}
	return false, nil
}
