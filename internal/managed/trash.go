package managed

import (
	"database/sql"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/storage"
)

func (s *Server) mutateTrash(r *http.Request, drive, key string) error {
	restore := r.Method == http.MethodPost
	destination := path.Base(key)
	if !storage.TrashRootItem(key) || restore && destination == ".Trashes" {
		return fs.ErrInvalid
	}
	ctx := r.Context()
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := database.NewManagedQueries(tx, s.DatabaseType)
	directory := r.URL.Query().Get("directory") == "true"
	var entries []database.ManagedFile
	if directory {
		prefix := key + "/"
		entries, err = q.ManagedFilesByPrefix(ctx, drive, prefix, prefix)
	} else {
		var file database.ManagedFile
		file, err = q.ManagedFileByPath(ctx, drive, key)
		entries = append(entries, file)
	}
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return sql.ErrNoRows
	}
	if restore {
		if _, err := q.ManagedFileByPath(ctx, drive, destination); err == nil {
			return fs.ErrExist
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err := q.ManagedPathCollision(ctx, drive, destination+"/", destination); err == nil {
			return fs.ErrExist
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	for _, entry := range entries {
		if err := q.DeleteManagedFile(ctx, drive, entry.Path); err != nil {
			return err
		}
		if restore {
			moved := destination + strings.TrimPrefix(entry.Path, key)
			err = q.InsertManagedFile(ctx, drive, moved, entry.Revision, entry.Size, entry.Modified, entry.Created)
		} else if !strings.HasSuffix(entry.Path, "/") {
			err = q.InsertManagedReclaim(ctx, entry.Revision)
		}
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if !restore {
		s.reclaim(ctx)
	}
	return nil
}
